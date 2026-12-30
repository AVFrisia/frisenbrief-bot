package daemon

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	imap "github.com/emersion/go-imap/v2"

	"github.com/AVFrisia/frisenbrief-bot/internal/fetch"
	"github.com/AVFrisia/frisenbrief-bot/internal/forward"
	"github.com/AVFrisia/frisenbrief-bot/internal/state"
)

// frisenbrief builds a message that looks like a real submission: a
// convertible .txt attachment, a conversation to thread into and the
// recipient address the answer goes to.
func frisenbrief(uid uint32) *fetch.Message {
	return &fetch.Message{
		UID:           imap.UID(uid),
		Folder:        "INBOX",
		Subject:       fmt.Sprintf("Wattbericht %d", uid),
		Sender:        "Erika Musterfrau",
		SenderAddress: "erika@example.org",
		Recipients:    []string{"frisenbrief@avfrisia.de"},
		MessageID:     fmt.Sprintf("<mail-%d@example.org>", uid),
		Date:          "Wed, 23 Dec 2026 10:00:00 +0100",
		Attachments: []fetch.Attachment{
			{Filename: "notizen.txt", Content: []byte("Hällö")},
		},
	}
}

// fakeBox replays canned batches and records the watermarks it was asked
// about.
type fakeBox struct {
	batches   []fetch.Batch
	errs      []error // one per NewMessages call, nil entries allowed
	calls     int
	asked     []uint32
	idleErrs  []error // one per IdleWait call, nil entries allowed
	idleCalls int
}

func (b *fakeBox) NewMessages(ctx context.Context, after uint32) (fetch.Batch, error) {
	b.asked = append(b.asked, after)
	i := b.calls
	b.calls++
	if i < len(b.errs) && b.errs[i] != nil {
		return fetch.Batch{}, b.errs[i]
	}
	if i < len(b.batches) {
		return b.batches[i], nil
	}
	return fetch.Batch{}, nil
}

// IdleWait ends the daemon on the last wait and otherwise returns the
// canned error (usually nil: wake up, run another cycle).
func (b *fakeBox) IdleWait(ctx context.Context, _ time.Duration) error {
	i := b.idleCalls
	b.idleCalls++
	if i < len(b.idleErrs) {
		return b.idleErrs[i]
	}
	<-ctx.Done()
	return ctx.Err()
}

func (b *fakeBox) Close() {}

// fakeOpened builds the Opened the fake box is delivered in.
func fakeOpened(box *fakeBox, uidValidity, uidNext uint32) Opened {
	return Opened{Mailbox: box, UIDValidity: uidValidity, UIDNext: uidNext}
}

// fakeSender records forwarded mails and can fail on demand.
type fakeSender struct {
	// sent is signalled on every successful send; reads of mails after
	// receiving from it are properly synchronized.
	sent    chan struct{}
	mails   []*forward.Mail
	failOn  map[string]error // subject -> error
	failAll error
}

func newFakeSender() *fakeSender {
	return &fakeSender{sent: make(chan struct{}, 16)}
}

func (s *fakeSender) Send(ctx context.Context, m *forward.Mail) error {
	if s.failAll != nil {
		return s.failAll
	}
	if err, ok := s.failOn[m.Subject]; ok {
		return err
	}
	s.mails = append(s.mails, m)
	select {
	case s.sent <- struct{}{}:
	default:
	}
	return nil
}

// newTestDaemon wires a daemon against fakes, with its own state file.
func newTestDaemon(t *testing.T, opts Options, sender forward.Sender) (*Daemon, *state.Store) {
	t.Helper()
	store, err := state.Load(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("state.Load: %v", err)
	}
	return &Daemon{opts: opts, store: store, sender: sender}, store
}

// cycleOne runs one cycle over a single message in INBOX and returns the
// sender and store the cycle ran against: the arrange/act part the skip
// and target tests share. The watermark starts at 0, the batch ends at
// the message's UID.
func cycleOne(t *testing.T, opts Options, msg *fetch.Message) (*fakeSender, *state.Store) {
	t.Helper()
	box := &fakeBox{batches: []fetch.Batch{{
		Messages: []*fetch.Message{msg},
		Highest:  msg.UID,
	}}}
	sender := newFakeSender()
	d, store := newTestDaemon(t, opts, sender)
	if err := d.cycle(context.Background(), "INBOX", box, 0); err != nil {
		t.Fatalf("cycle: %v", err)
	}
	return sender, store
}

// TestCycleForwardsAndAdvances checks the happy path: every mail is
// forwarded in order and the watermark ends at the highest examined UID,
// even beyond the last forwarded one.
func TestCycleForwardsAndAdvances(t *testing.T) {
	box := &fakeBox{batches: []fetch.Batch{{
		Messages: []*fetch.Message{frisenbrief(3), frisenbrief(5)},
		Highest:  7, // 4 and 6 were rejected by the filter
	}}}
	sender := newFakeSender()
	d, store := newTestDaemon(t, Options{Recipient: "frisenbrief@avfrisia.de"}, sender)

	err := d.cycle(context.Background(), "INBOX", box, 1)
	if err != nil {
		t.Fatalf("cycle: %v", err)
	}
	if len(sender.mails) != 2 {
		t.Fatalf("forwarded %d mails, want 2", len(sender.mails))
	}
	if sender.mails[0].Subject != "Wattbericht 3" || sender.mails[1].Subject != "Wattbericht 5" {
		t.Errorf("forwarded in the wrong order: %q, %q", sender.mails[0].Subject, sender.mails[1].Subject)
	}
	if last, _ := store.LastUID("INBOX"); last != 7 {
		t.Errorf("watermark = %d, want 7 (rejected mails count as decided)", last)
	}
	if box.asked[0] != 0 {
		t.Errorf("first cycle asked for mails after %d, want 0", box.asked[0])
	}
}

// TestCycleAdvancesPastAttachmentless checks that a mail without
// attachments is decided, not retried forever.
func TestCycleAdvancesPastAttachmentless(t *testing.T) {
	noAttachments := frisenbrief(3)
	noAttachments.Attachments = nil
	sender, store := cycleOne(t, Options{}, noAttachments)

	if len(sender.mails) != 0 {
		t.Errorf("attachment-less mail was forwarded")
	}
	if last, _ := store.LastUID("INBOX"); last != 3 {
		t.Errorf("watermark = %d, want 3 (mail was decided)", last)
	}
}

// bodySubmission builds an attachment-less mail whose body itself is the
// contribution: words words of plain text, ready for the body pass.
func bodySubmission(uid uint32, words int) *fetch.Message {
	msg := frisenbrief(uid)
	msg.Attachments = nil
	text := make([]string, words)
	for i := range text {
		text[i] = "Wattwort"
	}
	msg.TextBody = []byte(strings.Join(text, " "))
	return msg
}

// TestCycleForwardsBodySubmission checks the body pass end to end: an
// attachment-less mail whose body reaches the word threshold is
// converted like an attachment submission — the converted .tex and the
// extracted original body travel with the reply, and the note names the
// mail text instead of attachments.
func TestCycleForwardsBodySubmission(t *testing.T) {
	sender, store := cycleOne(t, Options{BodyMinWords: 100}, bodySubmission(3, 100))

	if len(sender.mails) != 1 {
		t.Fatalf("forwarded %d mails, want 1", len(sender.mails))
	}
	mail := sender.mails[0]
	if !strings.Contains(mail.Body, "The text of this mail was automatically converted to LaTeX") {
		t.Errorf("body note does not name the mail text: %q", mail.Body)
	}
	// The extracted original first, then the converted .tex.
	var names []string
	for _, att := range mail.Attachments {
		names = append(names, att.Name)
	}
	if strings.Join(names, ",") != "Wattbericht 3.txt,Wattbericht 3.tex" {
		t.Errorf("attachments = %v, want original body + converted", names)
	}
	original := attachmentOf(mail, "Wattbericht 3.txt")
	if string(original.Content) != strings.Repeat("Wattwort ", 99)+"Wattwort" {
		t.Errorf("original body = %q, want the mail text", original.Content)
	}
	tex := attachmentOf(mail, "Wattbericht 3.tex")
	if !strings.Contains(string(tex.Content), "Wattwort") {
		t.Errorf("converted body = %q, want the text", tex.Content)
	}
	if !strings.HasPrefix(string(tex.Content), "% Von: Erika Musterfrau\r\n") {
		t.Errorf("converted body does not start with the metadata header: %q", tex.Content)
	}
	if last, _ := store.LastUID("INBOX"); last != 3 {
		t.Errorf("watermark = %d, want 3", last)
	}
}

// TestCycleSkipsShortBodies checks the threshold: a body with fewer
// words than --body-min-words is skipped and decided, like any other
// attachment-less mail.
func TestCycleSkipsShortBodies(t *testing.T) {
	sender, store := cycleOne(t, Options{BodyMinWords: 100}, bodySubmission(3, 99))

	if len(sender.mails) != 0 {
		t.Errorf("short body was forwarded")
	}
	if last, _ := store.LastUID("INBOX"); last != 3 {
		t.Errorf("watermark = %d, want 3 (mail was decided)", last)
	}
}

// TestCycleBodyPassOff checks the off switch: BodyMinWords 0 skips even
// long bodies — the pass only ever runs when configured.
func TestCycleBodyPassOff(t *testing.T) {
	sender, store := cycleOne(t, Options{}, bodySubmission(3, 500))

	if len(sender.mails) != 0 {
		t.Errorf("body was forwarded with the pass off")
	}
	if last, _ := store.LastUID("INBOX"); last != 3 {
		t.Errorf("watermark = %d, want 3 (mail was decided)", last)
	}
}

// TestCycleSkipsOwnBodyMails checks that the loop guards survive the
// body pass: the bot's own long-bodied reply is not answered again.
func TestCycleSkipsOwnBodyMails(t *testing.T) {
	msg := bodySubmission(3, 100)
	msg.SenderAddress = "bot@avfrisia.de"
	sender, _ := cycleOne(t, Options{Email: "bot@avfrisia.de", BodyMinWords: 100}, msg)

	if len(sender.mails) != 0 {
		t.Errorf("the bot's own body mail was answered")
	}
}

// TestCycleStopsAtFailedForward checks the no-loss guarantee: a mail that
// cannot be sent holds the watermark back, and later mails of the same
// batch are not attempted (they would be re-fetched and forwarded in the
// next cycle — sending them now would orphan them on a crash).
func TestCycleStopsAtFailedForward(t *testing.T) {
	box := &fakeBox{batches: []fetch.Batch{{
		Messages: []*fetch.Message{frisenbrief(3), frisenbrief(5), frisenbrief(7)},
		Highest:  9,
	}}}
	sender := newFakeSender()
	sender.failOn = map[string]error{"Wattbericht 5": errors.New("SMTP down")}
	d, store := newTestDaemon(t, Options{}, sender)

	err := d.cycle(context.Background(), "INBOX", box, 1)
	if !errors.Is(err, errForward) {
		t.Fatalf("err = %v, want an errForward-wrapped failure", err)
	}
	if len(sender.mails) != 1 || sender.mails[0].Subject != "Wattbericht 3" {
		t.Errorf("forwarded %v, want only the mail before the failure", subjects(sender.mails))
	}
	if last, _ := store.LastUID("INBOX"); last != 3 {
		t.Errorf("watermark = %d, want 3 (mail 5 stays pending)", last)
	}

	// The retry forwards the pending mail and moves on in one go.
	sender.failOn = nil
	box.calls = 0 // the swapped-in batches start counting anew
	box.batches = []fetch.Batch{{
		Messages: []*fetch.Message{frisenbrief(5), frisenbrief(7)},
		Highest:  9,
	}}
	if err := d.cycle(context.Background(), "INBOX", box, 1); err != nil {
		t.Fatalf("retry cycle: %v", err)
	}
	if last, _ := store.LastUID("INBOX"); last != 9 {
		t.Errorf("watermark after retry = %d, want 9", last)
	}
	if subjects(sender.mails) != "Wattbericht 3,Wattbericht 5,Wattbericht 7" {
		t.Errorf("mails 5 and 7 were not (re)forwarded: %q", subjects(sender.mails))
	}
}

// TestCycleIsIdempotentAfterEverythingSent checks the quiet cycle: once
// everything is processed, an empty batch leaves the watermark alone.
func TestCycleIsIdempotentAfterEverythingSent(t *testing.T) {
	box := &fakeBox{batches: []fetch.Batch{
		{Messages: []*fetch.Message{frisenbrief(3)}, Highest: 3},
		{}, // the poll after the wake finds nothing
	}}
	sender := newFakeSender()
	d, store := newTestDaemon(t, Options{}, sender)

	if err := d.cycle(context.Background(), "INBOX", box, 0); err != nil {
		t.Fatalf("first cycle: %v", err)
	}
	if err := d.cycle(context.Background(), "INBOX", box, 3); err != nil {
		t.Fatalf("second cycle: %v", err)
	}
	if len(sender.mails) != 1 {
		t.Errorf("forwarded %d mails, want 1", len(sender.mails))
	}
	if last, _ := store.LastUID("INBOX"); last != 3 {
		t.Errorf("watermark = %d, want 3", last)
	}
}

// subjects renders the forwarded subjects as one comparable string.
func subjects(mails []*forward.Mail) string {
	var names []string
	for _, m := range mails {
		names = append(names, m.Subject)
	}
	return strings.Join(names, ",")
}

// TestForwardCarriesOriginalAndConverted checks what goes into the mail:
// the original attachments plus the generated .tex files, with the
// conversation headers intact.
func TestForwardCarriesOriginalAndConverted(t *testing.T) {
	msg := frisenbrief(3)
	msg.Attachments = append(msg.Attachments,
		fetch.Attachment{Filename: "foto.jpg", Content: []byte("jpeg")},
		fetch.Attachment{Filename: "", Content: []byte("namenlos")},
	)
	sender := newFakeSender()
	d, _ := newTestDaemon(t, Options{Email: "bot@avfrisia.de", Name: "Frisenbrief-Bot", Recipient: "frisenbrief@avfrisia.de"}, sender)

	if err := d.forward(context.Background(), msg, "frisenbrief@avfrisia.de"); err != nil {
		t.Fatalf("forward: %v", err)
	}
	if len(sender.mails) != 1 {
		t.Fatalf("forwarded %d mails, want 1", len(sender.mails))
	}
	mail := sender.mails[0]
	if mail.From != "bot@avfrisia.de" || mail.To != "frisenbrief@avfrisia.de" {
		t.Errorf("envelope = %q -> %q, want bot -> shared inbox", mail.From, mail.To)
	}
	if mail.FromName != "Frisenbrief-Bot" {
		t.Errorf("FromName = %q, want the configured display name", mail.FromName)
	}
	if mail.Subject != "Wattbericht 3" {
		t.Errorf("Subject = %q, want the original subject", mail.Subject)
	}
	if mail.InReplyTo != "<mail-3@example.org>" {
		t.Errorf("InReplyTo = %q, want the original Message-ID", mail.InReplyTo)
	}
	if !strings.HasSuffix(mail.References, "<mail-3@example.org>") {
		t.Errorf("References = %q, want the chain continued with the Message-ID", mail.References)
	}
	if mail.ReplyTo != "erika@example.org" {
		t.Errorf("ReplyTo = %q, want the original sender", mail.ReplyTo)
	}
	// Originals first (including the image), then the converted .tex
	// files; the unnamed original gets a neutral name.
	var names []string
	for _, att := range mail.Attachments {
		names = append(names, att.Name)
	}
	if strings.Join(names, ",") != "notizen.txt,foto.jpg,anhang-3,notizen.tex" {
		t.Errorf("attachments = %v, want originals + converted", names)
	}
	if !strings.Contains(mail.Body, "Erika Musterfrau") {
		t.Errorf("body does not name the original sender: %q", mail.Body)
	}
}

// fakeImprover stands in for the LLM: it can change the text, fail, or
// leave it alone, and records what it was asked about.
type fakeImprover struct {
	// edit transforms the document it receives; nil keeps it unchanged.
	edit  func(string) string
	err   error
	calls int
	last  string
}

func (f *fakeImprover) Improve(_ context.Context, latex []byte) (string, error) {
	f.calls++
	f.last = string(latex)
	if f.err != nil {
		return "", f.err
	}
	if f.edit == nil {
		return string(latex), nil
	}
	return f.edit(string(latex)), nil
}

// attachmentOf returns the attachment named name from the mail.
func attachmentOf(mail *forward.Mail, name string) forward.Attachment {
	for _, att := range mail.Attachments {
		if att.Name == name {
			return att
		}
	}
	return forward.Attachment{}
}

// TestForwardShowsDiffWhenImproved checks the LLM pass end to end: the
// improved text replaces the converted one, the mail body carries a
// unified diff of the change, and the metadata header stays at the top
// of the attached file.
func TestForwardShowsDiffWhenImproved(t *testing.T) {
	msg := frisenbrief(3)
	sender := newFakeSender()
	improver := &fakeImprover{edit: func(s string) string { return s + "\nKorrigiert." }}
	d, _ := newTestDaemon(t, Options{
		Recipient: "frisenbrief@avfrisia.de",
		Improver:  improver,
		LLMModel:  "test-model",
	}, sender)

	if err := d.forward(context.Background(), msg, "frisenbrief@avfrisia.de"); err != nil {
		t.Fatalf("forward: %v", err)
	}
	if len(sender.mails) != 1 {
		t.Fatalf("forwarded %d mails, want 1", len(sender.mails))
	}
	// The model must never see the editor metadata.
	if strings.Contains(improver.last, "% Von:") || strings.Contains(improver.last, "% Betreff:") {
		t.Errorf("the LLM saw the editor metadata: %q", improver.last)
	}
	mail := sender.mails[0]
	if !strings.Contains(mail.Body, "Grammar and spelling were improved") {
		t.Errorf("body does not announce the LLM changes: %q", mail.Body)
	}
	if !strings.Contains(mail.Body, "--- a/notizen.tex") || !strings.Contains(mail.Body, "+++ b/notizen.tex") {
		t.Errorf("body does not carry the diff file labels: %q", mail.Body)
	}
	if !strings.Contains(mail.Body, "+Korrigiert.") {
		t.Errorf("body does not show the change: %q", mail.Body)
	}
	if !strings.Contains(mail.Body, "@@ ") {
		t.Errorf("body does not carry a unified diff header: %q", mail.Body)
	}
	if !strings.Contains(mail.Body, "+% Processed by test-model") {
		t.Errorf("body does not show the processed-by notice: %q", mail.Body)
	}
	// The attached .tex file is the improved text, metadata and the
	// processed-by notice first.
	tex := attachmentOf(mail, "notizen.tex")
	if !strings.Contains(string(tex.Content), "Korrigiert.") {
		t.Errorf("the attached file does not carry the improved text: %q", tex.Content)
	}
	if !strings.HasPrefix(string(tex.Content),
		"% Von: Erika Musterfrau\r\n% Betreff: Wattbericht 3\r\n% Processed by test-model\r\n") {
		t.Errorf("the metadata header and notice did not survive the LLM pass: %q", string(tex.Content[:96]))
	}
}

// TestForwardOmitsDiffWithoutLLMChanges checks the iff rule: when the
// LLM changes nothing, the body stays exactly as it was before and the
// file is not stamped either.
func TestForwardOmitsDiffWithoutLLMChanges(t *testing.T) {
	msg := frisenbrief(3)
	sender := newFakeSender()
	d, _ := newTestDaemon(t, Options{
		Recipient: "frisenbrief@avfrisia.de",
		Improver:  &fakeImprover{},
		LLMModel:  "test-model",
	}, sender)

	if err := d.forward(context.Background(), msg, "frisenbrief@avfrisia.de"); err != nil {
		t.Fatalf("forward: %v", err)
	}
	mail := sender.mails[0]
	if strings.Contains(mail.Body, "Grammar and spelling") || strings.Contains(mail.Body, "--- ") {
		t.Errorf("an unchanged text produced a diff section: %q", mail.Body)
	}
	if strings.Contains(string(attachmentOf(mail, "notizen.tex").Content), "Processed by") {
		t.Errorf("an unchanged text was stamped anyway")
	}
	// The metadata header is important: every converted file carries it,
	// changed or not.
	if !strings.HasPrefix(string(attachmentOf(mail, "notizen.tex").Content),
		"% Von: Erika Musterfrau\r\n% Betreff: Wattbericht 3\r\n") {
		t.Errorf("the unchanged file lost its metadata header: %q", attachmentOf(mail, "notizen.tex").Content[:60])
	}
}

// TestForwardKeepsOriginalTextOnLLMFailure checks the fail-open rule: a
// failing LLM is a warning, the un-improved text is forwarded and the
// mail goes out as if the pass were off.
func TestForwardKeepsOriginalTextOnLLMFailure(t *testing.T) {
	msg := frisenbrief(3)
	sender := newFakeSender()
	d, _ := newTestDaemon(t, Options{
		Recipient: "frisenbrief@avfrisia.de",
		Improver:  &fakeImprover{err: errors.New("endpoint down")},
		LLMModel:  "test-model",
	}, sender)

	if err := d.forward(context.Background(), msg, "frisenbrief@avfrisia.de"); err != nil {
		t.Fatalf("forward: %v", err)
	}
	if len(sender.mails) != 1 {
		t.Fatalf("forwarded %d mails, want 1 (the failure must not stop the mail)", len(sender.mails))
	}
	mail := sender.mails[0]
	if strings.Contains(mail.Body, "Grammar and spelling") {
		t.Errorf("a failed LLM pass still announced changes: %q", mail.Body)
	}
	if strings.Contains(string(attachmentOf(mail, "notizen.tex").Content), "Korrigiert.") {
		t.Errorf("the failed pass changed the attachment anyway")
	}
	if strings.Contains(string(attachmentOf(mail, "notizen.tex").Content), "Processed by") {
		t.Errorf("the failed pass stamped the attachment anyway")
	}
	// A failing LLM must not cost the file its metadata header either.
	if !strings.HasPrefix(string(attachmentOf(mail, "notizen.tex").Content),
		"% Von: Erika Musterfrau\r\n% Betreff: Wattbericht 3\r\n") {
		t.Errorf("the file lost its metadata header on LLM failure: %q", attachmentOf(mail, "notizen.tex").Content[:60])
	}
}

// TestForwardReplyToPrefersReplyToHeader checks the address the answers
// go to: Reply-To wins over From.
func TestForwardReplyToPrefersReplyToHeader(t *testing.T) {
	msg := frisenbrief(3)
	msg.ReplyTo = "andere@example.org"
	if got := replyTo(msg); got != "andere@example.org" {
		t.Errorf("replyTo = %q, want the Reply-To header", got)
	}
	msg.ReplyTo = ""
	if got := replyTo(msg); got != "erika@example.org" {
		t.Errorf("replyTo = %q, want the From address as fallback", got)
	}
}

// TestTargetFromMailRecipients checks where the converted mail goes: an
// explicit --recipient wins; otherwise the mail's own recipient headers
// decide, and a configured --sent-to narrows the pick to the address the
// bot watches.
func TestTargetFromMailRecipients(t *testing.T) {
	msg := frisenbrief(3)
	msg.Recipients = []string{"zwei@example.org", "eine@example.org"}

	tests := []struct {
		name string
		opts Options
		want string
	}{
		{
			name: "explicit recipient wins",
			opts: Options{Recipient: "redaktion@avfrisia.de"},
			want: "redaktion@avfrisia.de",
		},
		{
			name: "first recipient without a filter",
			opts: Options{},
			want: "zwei@example.org",
		},
		{
			name: "the watched address wins over its position",
			opts: Options{SentTo: "eine@example.org"},
			want: "eine@example.org",
		},
		{
			name: "the watched address matches case-insensitively",
			opts: Options{SentTo: "EINE@EXAMPLE.ORG"},
			want: "eine@example.org",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, _ := newTestDaemon(t, tt.opts, newFakeSender())
			if got := d.target(msg); got != tt.want {
				t.Errorf("target = %q, want %q", got, tt.want)
			}
		})
	}

	// The fallback case: the recipients list carries none of the watched
	// addresses.
	msg.Recipients = []string{"zwei@example.org"}
	d, _ := newTestDaemon(t, Options{SentTo: "eine@example.org"}, newFakeSender())
	if got := d.target(msg); got != "eine@example.org" {
		t.Errorf("target = %q, want the filter address as fallback", got)
	}

	// Nothing to answer to.
	msg.Recipients = nil
	d, _ = newTestDaemon(t, Options{}, newFakeSender())
	if got := d.target(msg); got != "" {
		t.Errorf("target = %q, want empty without any recipient", got)
	}
}

// TestCycleSkipsOwnMails checks the loop guard: a mail the bot itself
// sent is never answered, or its forward would arrive in the watched
// folder again and be answered forever.
func TestCycleSkipsOwnMails(t *testing.T) {
	own := frisenbrief(3)
	own.SenderAddress = "bot@avfrisia.de"
	sender, store := cycleOne(t, Options{Email: "bot@avfrisia.de"}, own)

	if len(sender.mails) != 0 {
		t.Errorf("the bot answered its own mail")
	}
	if last, _ := store.LastUID("INBOX"); last != 3 {
		t.Errorf("watermark = %d, want 3 (own mail counts as decided)", last)
	}
}

// TestCycleSkipsAutomaticMails checks the Auto-Submitted guard: mails
// generated by other automatic responders are not answered, mails that
// explicitly say "no" are.
func TestCycleSkipsAutomaticMails(t *testing.T) {
	for _, tt := range []struct {
		name    string
		header  string
		forward bool
	}{
		{name: "auto-generated", header: "auto-generated", forward: false},
		{name: "auto-replied", header: "auto-replied", forward: false},
		{name: "explicitly not automatic", header: "no", forward: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			msg := frisenbrief(3)
			msg.AutoSubmitted = tt.header
			sender, store := cycleOne(t, Options{}, msg)

			want := 0
			if tt.forward {
				want = 1
			}
			if got := len(sender.mails); got != want {
				t.Errorf("forwarded %d mails, want %d", got, want)
			}
			if last, _ := store.LastUID("INBOX"); last != 3 {
				t.Errorf("watermark = %d, want 3 (the mail counts as decided)", last)
			}
		})
	}
}

// TestCycleSkipsWithoutRecipient checks that a mail without any usable
// recipient address is decided instead of retried forever.
func TestCycleSkipsWithoutRecipient(t *testing.T) {
	msg := frisenbrief(3)
	msg.Recipients = nil
	sender, store := cycleOne(t, Options{}, msg)

	if len(sender.mails) != 0 {
		t.Errorf("mail without recipient was forwarded")
	}
	if last, _ := store.LastUID("INBOX"); last != 3 {
		t.Errorf("watermark = %d, want 3 (mail was decided)", last)
	}
}

// TestCycleAnswersTheAddressTheSenderUsed checks the generic follow-up:
// without any configuration the reply goes to the first address of the
// mail's recipient headers.
func TestCycleAnswersTheAddressTheSenderUsed(t *testing.T) {
	msg := frisenbrief(3)
	msg.Recipients = []string{"gruppe@example.org"}
	sender, _ := cycleOne(t, Options{Email: "bot@example.org"}, msg)

	if len(sender.mails) != 1 {
		t.Fatalf("forwarded %d mails, want 1", len(sender.mails))
	}
	if to := sender.mails[0].To; to != "gruppe@example.org" {
		t.Errorf("forwarded to %q, want the mail's own recipient gruppe@example.org", to)
	}
}

// seedWatermark writes a watermark into the store, the way a previous
// daemon run would have left it.
func seedWatermark(t *testing.T, store *state.Store, uidValidity, uid uint32) {
	t.Helper()
	if err := store.Advance("INBOX", uidValidity, uid); err != nil {
		t.Fatalf("Advance: %v", err)
	}
}

// TestStartUIDSnapshotsNow checks the first-run rule: an unknown folder
// starts at UIDNext-1 and stores the snapshot immediately.
func TestStartUIDSnapshotsNow(t *testing.T) {
	d, store := newTestDaemon(t, Options{}, newFakeSender())
	opened := fakeOpened(&fakeBox{}, 11, 41)

	d.startUID("INBOX", opened)
	last, known := store.LastUID("INBOX")
	if !known || last != 40 {
		t.Errorf("watermark = %d (known %v), want 40 (UIDNext-1, start from now)", last, known)
	}
	validity, _ := store.UIDValidity("INBOX")
	if validity != 11 {
		t.Errorf("UIDValidity = %d, want 11", validity)
	}
}

// TestStartUIDKeepsStoredWatermark checks the normal restart: the stored
// watermark survives and the snapshot is not rewritten.
func TestStartUIDKeepsStoredWatermark(t *testing.T) {
	d, store := newTestDaemon(t, Options{}, newFakeSender())
	seedWatermark(t, store, 11, 55)
	d.startUID("INBOX", fakeOpened(&fakeBox{}, 11, 41))
	if last, _ := store.LastUID("INBOX"); last != 55 {
		t.Errorf("watermark = %d, want 55 (stored state wins)", last)
	}
}

// TestStartUIDResetsOnUIDValidityChange checks the folder-rebuild rule:
// a changed UIDVALIDITY discards the old watermark and starts from now.
func TestStartUIDResetsOnUIDValidityChange(t *testing.T) {
	d, store := newTestDaemon(t, Options{}, newFakeSender())
	seedWatermark(t, store, 11, 55)
	d.startUID("INBOX", fakeOpened(&fakeBox{}, 12, 41))
	last, _ := store.LastUID("INBOX")
	if last != 40 {
		t.Errorf("watermark = %d, want 40 (UIDNext-1 after the reset)", last)
	}
}

// TestSessionRetriesAfterForwardFailure runs the loop-level behavior: a
// forward failure does not end the session, the next wait happens, and a
// following cycle retries the mail.
func TestSessionRetriesAfterForwardFailure(t *testing.T) {
	box := &fakeBox{
		batches: []fetch.Batch{
			{Messages: []*fetch.Message{frisenbrief(3)}, Highest: 3},
			{Messages: []*fetch.Message{frisenbrief(3)}, Highest: 3},
		},
		idleErrs: []error{nil, context.Canceled},
	}
	sender := newFakeSender()
	sender.failAll = errors.New("SMTP down")
	d, store := newTestDaemon(t, Options{Interval: time.Millisecond}, sender)

	err := d.session(context.Background(), "INBOX", fakeOpened(box, 1, 2))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the ctx cancellation to end the session", err)
	}
	// Two cycles ran, the mail was attempted twice, the watermark never
	// moved: nothing is lost, nothing is marked done.
	if box.calls != 2 {
		t.Errorf("cycles = %d, want 2", box.calls)
	}
	if last, _ := store.LastUID("INBOX"); last != 1 {
		t.Errorf("watermark = %d, want the first-run snapshot 1", last)
	}
}

// TestRunStopsOnCancel wires the whole thing: Run returns when the
// context ends and the watcher did its last cycle.
func TestRunStopsOnCancel(t *testing.T) {
	box := &fakeBox{batches: []fetch.Batch{{Messages: []*fetch.Message{frisenbrief(3)}, Highest: 3}}}
	sender := newFakeSender()
	d, store := newTestDaemon(t, Options{Folders: []string{"INBOX"}, Interval: time.Millisecond}, sender)
	d.open = func(string) (Opened, error) { return fakeOpened(box, 1, 2), nil }

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- d.Run(ctx)
	}()
	<-sender.sent // the first mail went out
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
	if last, _ := store.LastUID("INBOX"); last != 3 {
		t.Errorf("watermark = %d, want 3", last)
	}
	if len(sender.mails) != 1 {
		t.Errorf("forwarded %d mails, want 1", len(sender.mails))
	}
}
