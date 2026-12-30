// Package daemon runs the bot as a service: it watches the configured
// IMAP folders, converts the attachments of every new mail to LaTeX and
// replies to the mail's recipient with the result.
//
// Every folder gets its own connection and its own goroutine. Progress
// is kept per folder as a UID watermark in the state store: a mail is
// only marked processed after it was successfully forwarded, so a crash
// or a failed send costs a retry, never a lost or double-sent mail.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/AVFrisia/frisenbrief-bot/internal/fetch"
	"github.com/AVFrisia/frisenbrief-bot/internal/forward"
	"github.com/AVFrisia/frisenbrief-bot/internal/process"
	"github.com/AVFrisia/frisenbrief-bot/internal/state"
	udiff "github.com/aymanbagabas/go-udiff"
)

// Reconnect pacing. A lost connection is retried with a growing pause so
// a broken server does not turn into a busy loop.
const (
	reconnectDelay    = 30 * time.Second
	maxReconnectDelay = 10 * time.Minute
)

// errForward marks a failure while forwarding a single mail. It is not a
// connection problem: the mail stays unsent, the watermark stays behind
// and the mail is retried after the next wait.
var errForward = errors.New("forwarding failed")

// Improver polishes a converted LaTeX document with an LLM: it receives
// the document and answers with the corrected text, or an error. It is
// an interface so the daemon can be tested without an inference server;
// a nil Improver disables the pass.
type Improver interface {
	Improve(ctx context.Context, latex []byte) (string, error)
}

// Options configures the daemon.
type Options struct {
	Host     string
	Email    string
	Password string
	// Name is the display name rendered next to the sender address in
	// the outgoing mails, as "Name <address>". Empty sends only the
	// address.
	Name string
	// SentTo is the address an incoming mail must name to be processed.
	// Empty disables the check: every mail is processed.
	SentTo string
	// Recipient is the address every converted mail is forwarded to.
	// Empty derives the target from each mail's own recipient headers,
	// so the reply reaches the address the sender used.
	Recipient string
	// BodyMinWords is the smallest mail body that counts as a
	// submission when the mail has no attachments: the body itself is
	// converted to LaTeX like an attachment would be. Zero disables the
	// body pass, so attachment-less mails are always skipped.
	BodyMinWords int
	// Improver polishes every converted document with an LLM; the mail
	// body then shows a diff of what changed. Nil disables the pass.
	Improver Improver
	// LLMModel names the model in the "% Processed by" notice stamped
	// under the metadata header of changed files; empty suppresses the
	// notice.
	LLMModel string
	// Folders are the IMAP folders watched for new mail.
	Folders []string
	// Interval is how often new mail is polled at the latest; between
	// polls the IMAP IDLE extension reports new mail immediately.
	Interval time.Duration
	Debug    bool
}

// Mailbox is the daemon's view of one watched folder. It is an interface
// so the loop can be tested without an IMAP server.
type Mailbox interface {
	// NewMessages reports the mails newer than after that match the
	// filter, and the highest UID the folder has reached.
	NewMessages(ctx context.Context, after uint32) (fetch.Batch, error)
	// IdleWait blocks until new mail, the poll interval or ctx.
	IdleWait(ctx context.Context, interval time.Duration) error
	// Close logs out.
	Close()
}

// Opened is a live connection to one folder, with the mailbox state the
// watermark logic needs.
type Opened struct {
	Mailbox
	UIDValidity uint32
	// UIDNext is the UID the next new mail will get; the first-run
	// watermark is UIDNext-1, everything else predates the daemon.
	UIDNext uint32
}

// Daemon watches folders and answers every new mail with its
// attachments converted to LaTeX.
type Daemon struct {
	opts   Options
	store  *state.Store
	sender forward.Sender
	// open connects to a folder; replaceable for tests.
	open func(folder string) (Opened, error)
}

// New wires the daemon together: one SMTP sender shared by all folders,
// and one IMAP connection per folder.
func New(opts Options, store *state.Store, sender forward.Sender) *Daemon {
	return &Daemon{opts: opts, store: store, sender: sender, open: openFolder(opts)}
}

// openFolder returns the production opener: a fresh IMAP session bound
// to one folder.
func openFolder(opts Options) func(string) (Opened, error) {
	return func(folder string) (Opened, error) {
		sess, err := fetch.Connect(opts.Host, opts.Email, opts.Password, opts.Debug)
		if err != nil {
			return Opened{}, err
		}
		uidValidity, uidNext, err := sess.Status(folder)
		if err != nil {
			sess.Close()
			return Opened{}, err
		}
		return Opened{
			Mailbox:     imapMailbox{sess: sess, folder: folder, sentTo: opts.SentTo},
			UIDValidity: uidValidity,
			UIDNext:     uidNext,
		}, nil
	}
}

// imapMailbox adapts a fetch.Session to the per-folder Mailbox interface.
type imapMailbox struct {
	sess   *fetch.Session
	folder string
	sentTo string
}

func (m imapMailbox) NewMessages(ctx context.Context, after uint32) (fetch.Batch, error) {
	return m.sess.NewMessages(ctx, m.folder, after, m.sentTo)
}

func (m imapMailbox) IdleWait(ctx context.Context, interval time.Duration) error {
	return m.sess.IdleWait(ctx, interval)
}

func (m imapMailbox) Close() {
	m.sess.Close()
}

// Run watches every folder until ctx ends. Folder goroutines only stop
// on ctx: lost connections and failed forwards are retried inside.
func (d *Daemon) Run(ctx context.Context) error {
	g, ctx := errgroup.WithContext(ctx)
	for _, folder := range d.opts.Folders {
		g.Go(func() error {
			return d.watch(ctx, folder)
		})
	}
	return g.Wait()
}

// watch keeps one folder connected: every connection loss is followed by
// a reconnect with a growing pause.
func (d *Daemon) watch(ctx context.Context, folder string) error {
	delay := reconnectDelay
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		opened, err := d.open(folder)
		if err != nil {
			slog.Warn("connection failed, retrying", "folder", folder, "error", err, "wait", delay)
		} else {
			// session only ends with an error; a cancelled context
			// surfaces through ctx and ends the watcher cleanly.
			err = d.session(ctx, folder, opened)
			opened.Close()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.Warn("connection lost, retrying", "folder", folder, "error", err, "wait", delay)
		}
		if err := fetch.SleepCtx(ctx, delay); err != nil {
			return err
		}
		delay = min(delay*2, maxReconnectDelay)
	}
}

// session runs fetch cycles over one connection until it breaks or ctx
// ends. Between cycles the session idles, waking on server push or at
// the latest after the poll interval.
func (d *Daemon) session(ctx context.Context, folder string, opened Opened) error {
	d.startUID(folder, opened)
	for {
		err := d.cycle(ctx, folder, opened, opened.UIDValidity)
		if err != nil && ctx.Err() == nil && !errors.Is(err, errForward) {
			return err
		}
		// A forward failure is already logged; the mail is retried after
		// the next wait. The watermark did not move past it.
		if err := opened.IdleWait(ctx, d.opts.Interval); err != nil {
			return err
		}
	}
}

// startUID decides where fetching starts: at the stored watermark, or —
// on the very first run or after the folder was rebuilt (UIDVALIDITY
// changed) — at "now", so nothing old is forwarded. The snapshot is
// stored immediately so a restart right after does not re-forward.
func (d *Daemon) startUID(folder string, opened Opened) {
	if validity, known := d.store.UIDValidity(folder); known && validity == opened.UIDValidity {
		return
	}
	if _, known := d.store.LastUID(folder); known {
		slog.Warn("the folder's UIDVALIDITY changed – the stored state is worthless, reading from now on", "folder", folder)
	} else {
		slog.Info("first run for this folder: mails that arrived before the service started are not forwarded", "folder", folder)
	}
	if err := d.store.Advance(folder, opened.UIDValidity, opened.UIDNext-1); err != nil {
		slog.Error(err.Error())
	}
}

// cycle fetches everything newer than the folder's watermark, forwards
// it in ascending UID order and advances the watermark. A forward
// failure stops the cycle at that mail: everything from there on is
// retried in the next cycle, nothing is sent twice.
func (d *Daemon) cycle(ctx context.Context, folder string, box Mailbox, uidValidity uint32) error {
	after, _ := d.store.LastUID(folder)
	batch, err := box.NewMessages(ctx, after)
	if err != nil {
		return err
	}
	for _, msg := range batch.Messages {
		if len(msg.Attachments) == 0 && !d.bodyQualifies(msg) {
			slog.Info("mail without attachments skipped", "folder", folder, "uid", msg.UID, "subject", msg.Subject)
		} else if reason := d.skipReason(msg); reason != "" {
			slog.Info("mail skipped", "folder", folder, "uid", msg.UID, "subject", msg.Subject, "reason", reason)
		} else if to := d.target(msg); to == "" {
			slog.Warn("mail skipped: no recipient to answer to", "folder", folder, "uid", msg.UID, "subject", msg.Subject)
		} else {
			if err := d.forward(ctx, msg, to); err != nil {
				slog.Error("could not forward the mail, retrying after the next wait",
					"folder", folder, "uid", msg.UID, "subject", msg.Subject, "error", err)
				return fmt.Errorf("%w: %w", errForward, err)
			}
			slog.Info("mail forwarded", "folder", folder, "uid", msg.UID, "to", to)
		}
		if err := d.advance(folder, uidValidity, uint32(msg.UID)); err != nil {
			slog.Error(err.Error())
		}
	}
	if uint32(batch.Highest) > after {
		if err := d.advance(folder, uidValidity, uint32(batch.Highest)); err != nil {
			slog.Error(err.Error())
		}
	}
	return nil
}

// bodyQualifies reports whether an attachment-less mail is a body
// submission: the body pass is on and the mail body carries at least
// BodyMinWords words, counted like a reader would. Attachment mails
// never qualify — their attachments are the submission.
func (d *Daemon) bodyQualifies(msg *fetch.Message) bool {
	if d.opts.BodyMinWords <= 0 {
		return false
	}
	return process.BodyWords(msg) >= d.opts.BodyMinWords
}

// advance stores the watermark and persists it. A failed save is logged:
// the in-memory state is already updated, so processing continues — but
// after a restart the mails since the last successful save are sent
// again, which is why the daemon refuses to start on an unwritable state
// path in the first place.
func (d *Daemon) advance(folder string, uidValidity, uid uint32) error {
	return d.store.Advance(folder, uidValidity, uid)
}

// normalize flattens the line-ending mix of the converted files — the
// \r\n metadata header against the \n converter output — and the
// trailing newline latexindent may add or omit: line-ending noise is
// not a change.
func normalize(s string) string {
	return strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
}

// polish runs the optional LLM pass over every converted file: a changed
// text replaces the content, and one unified diff per changed file is
// collected for the mail body. A failing LLM is a warning — the
// un-improved text is forwarded, like a failing latexindent.
func (d *Daemon) polish(ctx context.Context, msg *fetch.Message, files []process.Converted) []string {
	if d.opts.Improver == nil {
		return nil
	}
	// The diff shows the files as they exist: metadata header on both
	// sides, so its hunk numbering matches the attached file even though
	// the header is attached to the real content afterwards.
	head := process.Header(msg)
	var changed []string
	for i, file := range files {
		improved, err := d.opts.Improver.Improve(ctx, file.Content)
		if err != nil {
			slog.Warn("the LLM pass failed, keeping the original text", "file", file.Name, "error", err)
			continue
		}
		after := process.Touchup(file.Name, []byte(improved))
		before := string(file.Content)
		if normalize(before) == normalize(string(after)) {
			slog.Debug("the LLM pass left the text unchanged", "file", file.Name)
			continue
		}
		// The model changed the text: mark the finished file so the
		// editors see which model corrected it — the notice is part of
		// the diff below, and the metadata header goes above it in
		// forward.
		if d.opts.LLMModel != "" {
			after = process.Stamp(after, d.opts.LLMModel)
		}
		slog.Info("the LLM pass changed the text", "file", file.Name)
		files[i].Content = after
		// udiff.Unified renders ---/+++ labels and hunk headers and
		// returns the empty string iff the texts are equal.
		changed = append(changed, udiff.Unified("a/"+file.Name, "b/"+file.Name,
			normalize(head+before), normalize(head+string(after))))
	}
	return changed
}

// forward converts msg's attachments and sends them to the given
// recipient: the original attachments plus every generated .tex file.
func (d *Daemon) forward(ctx context.Context, msg *fetch.Message, to string) error {
	slog.Info("processing mail", "folder", msg.Folder, "uid", msg.UID,
		"sender", msg.Sender, "subject", msg.Subject)
	files := process.Convert(msg)
	// A body submission has no attachments: the mail body itself is the
	// contribution and becomes the document, converted like an
	// attachment would be.
	if len(msg.Attachments) == 0 {
		if file, ok := process.ConvertBody(msg); ok {
			files = append(files, file)
		}
	}
	for i, file := range files {
		files[i].Content = process.Touchup(file.Name, file.Content)
	}
	diffs := d.polish(ctx, msg, files)
	// The editor metadata goes on last, after everything that could
	// reformat or rewrite it: neither latexindent nor the LLM ever see
	// it, and every converted file carries it — changed or not.
	head := process.Header(msg)
	for i, file := range files {
		files[i].Content = append([]byte(head), file.Content...)
	}

	attachments := make([]forward.Attachment, 0, len(msg.Attachments)+len(files)+1)
	for i, att := range msg.Attachments {
		name := att.Filename
		if name == "" {
			// An unnamed attachment still gets carried over, with a
			// neutral name instead of an empty one.
			name = fmt.Sprintf("anhang-%d", i+1)
		}
		attachments = append(attachments, forward.Attachment{Name: name, Content: att.Content})
	}
	if len(msg.Attachments) == 0 {
		// The extracted body travels with the reply like the original
		// attachments do, so the editors keep the exact source.
		if name, content, ok := process.OriginalBody(msg); ok {
			attachments = append(attachments, forward.Attachment{Name: name, Content: content})
		}
	}
	for _, file := range files {
		attachments = append(attachments, forward.Attachment{Name: file.Name, Content: file.Content})
	}

	return d.sender.Send(ctx, &forward.Mail{
		From:        d.opts.Email,
		FromName:    d.opts.Name,
		To:          to,
		Subject:     msg.Subject,
		InReplyTo:   msg.MessageID,
		References:  references(msg),
		ReplyTo:     replyTo(msg),
		Body:        body(msg, diffs),
		Attachments: attachments,
	})
}

// skipReason reports why the daemon must not answer a mail, or "" when
// it may. Answering the bot's own forwards would keep them bouncing
// between the mailbox and itself forever, and automatic mails such as
// out-of-office replies must not be answered either — the
// Auto-Submitted header marks them (RFC 3834).
func (d *Daemon) skipReason(msg *fetch.Message) string {
	if msg.SenderAddress != "" && strings.EqualFold(msg.SenderAddress, d.opts.Email) {
		return "the mail comes from the bot itself"
	}
	if msg.AutoSubmitted != "" && !strings.EqualFold(msg.AutoSubmitted, "no") {
		return "the mail was generated automatically (Auto-Submitted)"
	}
	return ""
}

// target decides which address a mail is answered on: an explicit
// --recipient wins. Otherwise the mail's own recipient headers are used,
// so the reply reaches the address the sender actually used — when
// --sent-to narrows what the bot processes, only that address counts.
func (d *Daemon) target(msg *fetch.Message) string {
	if d.opts.Recipient != "" {
		return d.opts.Recipient
	}
	for _, recipient := range msg.Recipients {
		if d.opts.SentTo == "" || strings.EqualFold(recipient, d.opts.SentTo) {
			return recipient
		}
	}
	if d.opts.SentTo != "" {
		// The filter accepted the mail because it names sentTo in one
		// of its recipient headers; answer that address even when the
		// parsed recipients list did not carry it.
		return d.opts.SentTo
	}
	return ""
}

// references continues the original References chain so mail clients
// thread the forwarded mail into the original conversation.
func references(msg *fetch.Message) string {
	refs := msg.References
	if msg.MessageID == "" {
		return refs
	}
	if refs != "" {
		refs += " "
	}
	return refs + msg.MessageID
}

// replyTo prefers the original Reply-To address, falling back to the
// original sender, so answers reach the right person.
func replyTo(msg *fetch.Message) string {
	if msg.ReplyTo != "" {
		return msg.ReplyTo
	}
	return msg.SenderAddress
}

// body renders the note that accompanies the converted mail, plus the
// LLM diff section when the pass changed at least one file: the diff is
// included iff changes were made.
func body(msg *fetch.Message, diffs []string) string {
	date := msg.Date
	if date == "" {
		date = "unknown"
	}
	// Body submissions have no attachments: the note names the mail
	// text as what was converted.
	what := "The attachments of this mail were automatically converted to LaTeX and are attached in addition.\r\n"
	if len(msg.Attachments) == 0 {
		what = "The text of this mail was automatically converted to LaTeX and is attached in addition.\r\n"
	}
	text := fmt.Sprintf(
		what+"\r\n"+
			"Original sender: %s\r\n"+
			"Original date of receipt: %s\r\n",
		msg.Sender, date)
	if len(diffs) > 0 {
		text += llmSection(diffs)
	}
	return text + "\r\nAutomatically created by frisenbrief-bot.\r\n"
}

// llmSection renders the diff part of the mail body: a short note and
// one unified diff per changed file. The diffs are \n-separated and are
// converted to the mail body's \r\n.
func llmSection(diffs []string) string {
	var b strings.Builder
	b.WriteString("\r\nGrammar and spelling were improved with the help of an LLM. The changes are shown below.\r\n")
	for _, diff := range diffs {
		b.WriteString("\r\n")
		b.WriteString(strings.ReplaceAll(diff, "\n", "\r\n"))
	}
	return b.String()
}
