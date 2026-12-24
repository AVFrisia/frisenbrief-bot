// Package fetch connects to an IMAP server and streams the messages that
// match the Frisenbrief search criteria.
//
// The filter is applied client-side after fetching message headers, not
// through IMAP SEARCH: server-side search behavior varies too much between
// servers, and this way the filter decisions are visible in the debug log.
package fetch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	netmail "net/mail"
	"regexp"
	"slices"
	"strings"
	"time"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	message "github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // registers non-UTF-8 charsets
	"github.com/emersion/go-message/mail"

	"github.com/AVFrisia/frisenbrief-bot/internal/ui"
)

// imapPort is the default port for implicit-TLS IMAP.
const imapPort = "993"

// fetchBatch is how many messages are downloaded per FETCH command.
const fetchBatch = 100

// noSubject is used when a message has no Subject header.
const noSubject = "[No Subject]"

var (
	// headerFields is the header subset fetched for every message to
	// decide whether it matches the filter. Everything the filter or the
	// debug log needs has to be in this list, because HEADER.FIELDS
	// fetches return nothing else.
	headerFields = append([]string{"From", "Subject", "Date"}, recipientHeaderFields...)

	// recipientHeaderFields are the header fields that can name a
	// message's recipient; the filter matches against all of them.
	recipientHeaderFields = []string{
		"To", "Cc", "Bcc", "Resent-To",
		"Delivered-To", "X-Original-To",
	}
)

// Attachment is a file attached to a message.
type Attachment struct {
	Filename string
	Content  []byte
}

// Message is a parsed email with its attachments.
type Message struct {
	UID     imap.UID
	Folder  string
	Subject string
	Sender  string
	// SenderAddress is the bare address of the first From entry, without
	// the display name.
	SenderAddress string
	Recipient     string
	// MessageID, ReplyTo, References and Date carry the header fields the
	// forward needs to thread its mail into the original conversation.
	MessageID   string
	ReplyTo     string // bare address of the first Reply-To entry
	References  string // original References header, verbatim
	Date        string // raw Date header, empty when missing
	Attachments []Attachment
}

// Options configures the IMAP connection and the search.
type Options struct {
	Host     string
	Email    string
	Password string
	SentTo   string
	Since    time.Time
	// Folder restricts the search to a single mailbox. Empty means all
	// selectable mailboxes of the account.
	Folder string
	// All disables the filter: every message in every searched mailbox
	// is processed.
	All bool
	// Debug enables verbose logging and logs the raw IMAP traffic
	// (with the password masked).
	Debug bool
}

// Stream connects to the IMAP server and processes every selectable
// mailbox: it fetches the message headers, applies the filter client-side
// and downloads every matching message that has attachments — or, with All
// set, every message without filtering. The channel is closed when the
// session ends. It returns how many messages were handed to out.
// Individual messages that cannot be read are logged and skipped; an
// error is only returned when the session itself fails.
func Stream(ctx context.Context, opts Options, out chan<- *Message) (int, error) {
	client, err := dial(opts.Host, opts.Debug, nil)
	if err != nil {
		return 0, fmt.Errorf("Verbindung zu %s fehlgeschlagen: %w", opts.Host, err)
	}
	defer func() {
		// LOGOUT is polite towards the server; the connection is closed
		// either way.
		_ = client.Logout().Wait()
		_ = client.Close()
	}()

	if err := client.Login(opts.Email, opts.Password).Wait(); err != nil {
		return 0, fmt.Errorf("Anmeldung als %s fehlgeschlagen: %w", opts.Email, err)
	}

	folders := listFolders(client, opts)
	if len(folders) == 0 {
		return 0, errors.New("keine durchsuchbaren Ordner gefunden")
	}
	ui.Setf("Durchsuche %d Ordner …", len(folders))
	if opts.All {
		slog.Debug("Filter deaktiviert: alle E-Mails werden verarbeitet")
	}

	// The filter compares lowercased strings: parseEnvelope lowercases
	// the recipient headers, so lower the filter value once here.
	sentTo := strings.ToLower(opts.SentTo)

	matched := 0   // messages that passed the filter (or all, with --all)
	delivered := 0 // of those, messages that actually had attachments
	for _, folder := range folders {
		if err := ctx.Err(); err != nil {
			return delivered, err
		}
		selected, err := client.Select(folder, nil).Wait()
		if err != nil {
			slog.Warn("Ordner konnte nicht geöffnet werden", "ordner", folder, "fehler", err)
			continue
		}
		slog.Debug("Ordner geöffnet", "ordner", folder, "nachrichten", selected.NumMessages)
		if selected.NumMessages == 0 {
			continue
		}

		var sets []imap.NumSet
		var total int
		if opts.All {
			// Without the filter, a header pass would be wasted work:
			// download every message directly by sequence range.
			slog.Info("Alle E-Mails werden verarbeitet", "ordner", folder, "anzahl", selected.NumMessages)
			matched += int(selected.NumMessages)
			total = int(selected.NumMessages)
			sets = seqBatches(selected.NumMessages)
		} else {
			ui.Setf("Prüfe E-Mails in %s …", folder)
			envelopes, err := fetchEnvelopes(ctx, client, folder, seqBatches(selected.NumMessages))
			if err != nil {
				return delivered, err
			}
			var uids []imap.UID
			for _, env := range envelopes {
				if ok, reason := env.matches(sentTo, opts.Since); ok {
					uids = append(uids, env.uid)
				} else {
					slog.Debug("E-Mail verworfen", "ordner", folder, "uid", env.uid,
						"grund", reason, "an", env.to, "betreff", env.subject,
						"datum", env.date)
				}
			}
			if len(uids) == 0 {
				continue
			}
			slog.Info("Passende E-Mails gefunden", "ordner", folder, "anzahl", len(uids))
			matched += len(uids)
			total = len(uids)
			sets = uidBatches(uids)
		}

		count, err := streamFolder(ctx, client, folder, sets, total, out)
		delivered += count
		if err != nil {
			return delivered, err
		}
	}

	if delivered == 0 {
		switch {
		case matched == 0 && opts.All:
			slog.Warn("Auch ohne Filter wurden keine E-Mails gefunden – die durchsuchten Ordner sind leer.")
		case matched == 0:
			slog.Warn("Keine E-Mails gefunden. Prüfe --sent-to und --datum; mit --debug siehst du, warum jede E-Mail verworfen wurde, und mit --all werden alle E-Mails verarbeitet.")
		default:
			slog.Warn("Gefundene E-Mails enthielten keine Anhänge.")
		}
	}
	return delivered, nil
}

// dial connects with implicit TLS and adds the default port if needed.
// With debug set, the raw IMAP traffic is logged to the console writer,
// with the LOGIN arguments masked. unilateral receives unsolicited
// server data; nil disables the callbacks.
func dial(host string, debug bool, unilateral *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, imapPort)
	}
	options := &imapclient.Options{UnilateralDataHandler: unilateral}
	if debug {
		options.DebugWriter = &maskingWriter{w: ui.Writer()}
	}
	return imapclient.DialTLS(host, options)
}

// listFolders returns the selectable mailboxes of the account: the single
// folder named in Options.Folder if set, otherwise every folder LIST
// reports as selectable.
func listFolders(client *imapclient.Client, opts Options) []string {
	if opts.Folder != "" {
		return []string{opts.Folder}
	}

	var folders []string
	list := client.List("", "*", nil)
	for data := list.Next(); data != nil; data = list.Next() {
		if slices.Contains(data.Attrs, imap.MailboxAttrNoSelect) {
			slog.Debug("Ordner übersprungen, kann nicht geöffnet werden", "ordner", data.Mailbox)
			continue
		}
		folders = append(folders, data.Mailbox)
	}
	slog.Info("Verbunden", "ordner", len(folders))
	slog.Debug("Ordnerliste", "ordner", strings.Join(folders, ", "))
	return folders
}

// envelope is the header subset fetched for every message to decide
// whether it matches the filter.
type envelope struct {
	uid     imap.UID
	subject string
	from    string
	to      string    // To, Cc and delivery headers, joined for matching
	date    time.Time // zero if missing or unparsable
}

// matches reports whether the message passes the filter, and why not.
// Both sides must already be lowercase: parseEnvelope lowercases the
// recipient headers and the caller lowercases sentTo once up front.
func (e envelope) matches(sentTo string, since time.Time) (bool, string) {
	if !strings.Contains(e.to, sentTo) {
		return false, "Empfänger passt nicht zum Filter"
	}
	switch {
	case e.date.IsZero():
		return false, "Datum fehlt oder ist unlesbar"
	case e.date.Before(since):
		return false, "Datum liegt vor dem Stichtag"
	}
	return true, ""
}

// fetchEnvelopes fetches the filter headers of the messages described by
// sets from the currently selected folder.
func fetchEnvelopes(ctx context.Context, client *imapclient.Client, folder string, sets []imap.NumSet) ([]envelope, error) {
	var envelopes []envelope
	for _, set := range sets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		fetchCmd := client.Fetch(set, &imap.FetchOptions{
			UID: true,
			BodySection: []*imap.FetchItemBodySection{{
				Specifier:    imap.PartSpecifierHeader,
				HeaderFields: headerFields,
				Peek:         true,
			}},
		})
		if err := collectEnvelopes(fetchCmd, folder, &envelopes); err != nil {
			return nil, err
		}
		if err := fetchCmd.Close(); err != nil {
			slog.Warn("Abruf im Ordner unvollständig", "ordner", folder, "fehler", err)
		}
	}
	return envelopes, nil
}

// collectEnvelopes consumes a FETCH command and appends the parsed
// envelopes. Errors on individual messages are logged and skipped.
func collectEnvelopes(fetchCmd *imapclient.FetchCommand, folder string, envelopes *[]envelope) error {
	for item := fetchCmd.Next(); item != nil; item = fetchCmd.Next() {
		buffer, err := item.Collect()
		if err != nil {
			slog.Warn("E-Mail konnte nicht heruntergeladen werden", "ordner", folder, "uid", item.SeqNum, "fehler", err)
			continue
		}
		if len(buffer.BodySection) == 0 {
			slog.Warn("Server hat keine Header geliefert", "ordner", folder, "uid", buffer.UID)
			continue
		}

		env, err := parseEnvelope(buffer.UID, buffer.BodySection[0].Bytes)
		if err != nil {
			slog.Warn("Header konnten nicht gelesen werden", "ordner", folder, "uid", buffer.UID, "fehler", err)
			continue
		}
		slog.Debug("E-Mail geprüft", "ordner", folder, "uid", env.uid,
			"absender", env.from, "an", env.to, "betreff", env.subject,
			"datum", env.date)
		*envelopes = append(*envelopes, env)
	}
	return nil
}

// parseEnvelope extracts the filter-relevant fields from raw header bytes.
func parseEnvelope(uid imap.UID, raw []byte) (envelope, error) {
	reader, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return envelope{}, fmt.Errorf("Header block konnte nicht geparst werden: %w", err)
	}

	env := envelope{uid: uid}
	if from, err := reader.Header.AddressList("From"); err == nil && len(from) > 0 {
		env.from = from[0].Name
		if env.from == "" {
			env.from = from[0].Address
		}
	}
	if subject, err := reader.Header.Text("Subject"); err == nil {
		env.subject = subject
	}
	var recipients []string
	for _, key := range recipientHeaderFields {
		recipients = append(recipients, reader.Header.Values(key)...)
	}
	env.to = strings.ToLower(strings.Join(recipients, " "))
	if date, err := netmail.ParseDate(reader.Header.Get("Date")); err == nil {
		env.date = date
	}
	return env, nil
}

// uidBatches splits uids into FETCH sets of fetchBatch messages each.
func uidBatches(uids []imap.UID) []imap.NumSet {
	var sets []imap.NumSet
	for start := 0; start < len(uids); start += fetchBatch {
		end := min(start+fetchBatch, len(uids))
		sets = append(sets, imap.UIDSetNum(uids[start:end]...))
	}
	return sets
}

// seqBatches covers the messages 1..total with FETCH sets of fetchBatch
// messages each.
func seqBatches(total uint32) []imap.NumSet {
	var sets []imap.NumSet
	for start := uint32(1); start <= total; start += fetchBatch {
		stop := min(start+fetchBatch-1, total)
		set := imap.SeqSetNum(start)
		set.AddRange(start, stop)
		sets = append(sets, set)
	}
	return sets
}

// streamFolder downloads the messages described by sets from the currently
// selected folder, parses them and sends every message with attachments to
// out. It returns how many messages were delivered.
func streamFolder(ctx context.Context, client *imapclient.Client, folder string, sets []imap.NumSet, total int, out chan<- *Message) (int, error) {
	delivered := 0
	processed := 0
	ui.Setf("Lade E-Mails aus %s (%d/%d) …", folder, processed, total)
	for _, set := range sets {
		if err := ctx.Err(); err != nil {
			return delivered, err
		}

		fetchCmd := client.Fetch(set, &imap.FetchOptions{
			UID:         true,
			BodySection: []*imap.FetchItemBodySection{{Peek: true}},
		})
		for item := fetchCmd.Next(); item != nil; item = fetchCmd.Next() {
			buffer, err := item.Collect()
			processed++
			ui.Setf("Lade E-Mails aus %s (%d/%d) …", folder, processed, total)
			if err != nil {
				slog.Warn("E-Mail konnte nicht heruntergeladen werden", "ordner", folder, "uid", item.SeqNum, "fehler", err)
				continue
			}
			if len(buffer.BodySection) == 0 {
				slog.Warn("Server hat keinen Nachrichteninhalt geliefert", "ordner", folder, "uid", buffer.UID)
				continue
			}

			msg, err := parseMessage(buffer.BodySection[0].Bytes)
			switch {
			case err == nil:
			case ctx.Err() != nil:
				return delivered, ctx.Err()
			default:
				slog.Warn("E-Mail konnte nicht gelesen werden", "ordner", folder, "uid", buffer.UID, "fehler", err)
				continue
			}
			msg.UID = buffer.UID
			msg.Folder = folder

			if len(msg.Attachments) > 0 {
				select {
				case out <- msg:
					delivered++
				case <-ctx.Done():
					return delivered, ctx.Err()
				}
			} else {
				slog.Debug("E-Mail ohne Anhänge übersprungen", "ordner", folder, "uid", msg.UID, "betreff", msg.Subject)
			}
		}
		if err := fetchCmd.Close(); err != nil {
			slog.Warn("Abruf im Ordner unvollständig", "ordner", folder, "fehler", err)
		}
	}
	return delivered, nil
}

// headerFilename extracts the attachment filename from Content-Disposition
// or, failing that, the Content-Type name parameter.
func headerFilename(h message.Header) string {
	if _, params, err := mime.ParseMediaType(h.Get("Content-Disposition")); err == nil {
		if name := params["filename"]; name != "" {
			return name
		}
	}
	if _, params, err := mime.ParseMediaType(h.Get("Content-Type")); err == nil {
		return params["name"]
	}
	return ""
}

// parseMessage extracts subject, sender and attachments from a raw
// RFC 5322 message.
func parseMessage(raw []byte) (*Message, error) {
	reader, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("Nachricht konnte nicht geparst werden: %w", err)
	}

	msg := &Message{Subject: noSubject}
	if from, err := reader.Header.AddressList("From"); err == nil && len(from) > 0 {
		msg.Sender = from[0].Name
		if msg.Sender == "" {
			msg.Sender = from[0].Address
		}
		msg.SenderAddress = from[0].Address
	}
	if to, err := reader.Header.AddressList("To"); err == nil && len(to) > 0 {
		msg.Recipient = to[0].Address
	}
	if subject, err := reader.Header.Text("Subject"); err == nil && strings.TrimSpace(subject) != "" {
		msg.Subject = subject
	}
	msg.MessageID = strings.TrimSpace(reader.Header.Get("Message-Id"))
	if replyTo, err := reader.Header.AddressList("Reply-To"); err == nil && len(replyTo) > 0 {
		msg.ReplyTo = replyTo[0].Address
	}
	msg.References = strings.TrimSpace(reader.Header.Get("References"))
	msg.Date = reader.Header.Get("Date")

	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("Nachrichtenteil konnte nicht gelesen werden: %w", err)
		}

		var filename string
		switch header := part.Header.(type) {
		case *mail.AttachmentHeader:
			filename, _ = header.Filename()
		case *mail.InlineHeader:
			// Inline parts with a filename are attachments too; this is
			// how embedded images usually travel.
			filename = headerFilename(header.Header)
		}
		if filename == "" {
			continue
		}

		content, err := io.ReadAll(part.Body)
		if err != nil {
			return nil, fmt.Errorf("Anhang %q konnte nicht gelesen werden: %w", filename, err)
		}
		msg.Attachments = append(msg.Attachments, Attachment{Filename: filename, Content: content})
	}
	return msg, nil
}

// loginMask matches the LOGIN command including its arguments.
var loginMask = regexp.MustCompile(`(?i)LOGIN [^\r\n]*`)

// maskingWriter is an io.Writer that masks the LOGIN command arguments, so
// debug logs of the raw IMAP traffic do not contain the password. Lines
// are held back until they are complete, so a LOGIN command cannot slip
// through split across two writes.
type maskingWriter struct {
	w    io.Writer
	left []byte // incomplete trailing line from the previous write
}

func (m *maskingWriter) Write(p []byte) (int, error) {
	data := make([]byte, 0, len(m.left)+len(p))
	data = append(data, m.left...)
	data = append(data, p...)
	m.left = nil
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			// Incomplete line: hold it back until a later write
			// completes it. A trailing fragment lost at EOF is no
			// loss for a debug log.
			m.left = data
			break
		}
		line := data[:i+1]
		if _, err := m.w.Write(loginMask.ReplaceAll(line, []byte("LOGIN [geheim]"))); err != nil {
			return 0, err
		}
		data = data[i+1:]
	}
	return len(p), nil
}
