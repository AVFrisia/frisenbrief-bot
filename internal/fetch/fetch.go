// Package fetch connects to an IMAP server and fetches mail messages.
//
// The filter is applied client-side after fetching message headers, not
// through IMAP SEARCH: server-side search behavior varies too much between
// servers, and this way the filter decisions are visible in the debug log.
package fetch

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	netmail "net/mail"
	"os"
	"regexp"
	"strings"
	"time"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	message "github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // registers non-UTF-8 charsets
	"github.com/emersion/go-message/mail"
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
	// Recipients holds every address the mail names as its destination,
	// in the order the forward should prefer them: the To, Cc and
	// Resent-To entries first, then the envelope traces Delivered-To and
	// X-Original-To. Duplicates are dropped case-insensitively.
	Recipients []string
	// AutoSubmitted is the raw Auto-Submitted header, empty when the
	// header is missing. Automatic mails (out-of-office replies, the
	// bot's own forwards) carry it and must not be answered again.
	AutoSubmitted string
	// MessageID, ReplyTo, References and Date carry the header fields the
	// forward needs to thread its mail into the original conversation.
	MessageID   string
	ReplyTo     string // bare address of the first Reply-To entry
	References  string // original References header, verbatim
	Date        string // raw Date header, empty when missing
	Attachments []Attachment
	// HTMLBody and TextBody hold the mail's text parts, decoded to
	// plain bytes: HTMLBody carries the first text/html part, TextBody
	// the first text/plain part. They are what a body submission — an
	// attachment-less mail whose body itself is the article — is built
	// from; both are nil when the mail has no text part.
	HTMLBody []byte
	TextBody []byte
}

// dial connects with implicit TLS and adds the default port if needed.
// With debug set, the raw IMAP traffic is logged to stderr, with the
// LOGIN arguments masked. unilateral receives unsolicited server data;
// nil disables the callbacks.
func dial(host string, debug bool, unilateral *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, imapPort)
	}
	options := &imapclient.Options{UnilateralDataHandler: unilateral}
	if debug {
		options.DebugWriter = &maskingWriter{w: os.Stderr}
	}
	return imapclient.DialTLS(host, options)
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

// startFetch begins a UID FETCH of one set and returns the command. It
// fails fast when ctx is already done, before touching the network.
func startFetch(ctx context.Context, client *imapclient.Client, set imap.NumSet, bodySection []*imap.FetchItemBodySection) (*imapclient.FetchCommand, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return client.Fetch(set, &imap.FetchOptions{
		UID:         true,
		BodySection: bodySection,
	}), nil
}

// forEachMessage walks one FETCH command item by item. Messages that
// fail to download or arrive without a body section are logged and
// skipped; fn handles the rest and aborts the walk by returning an
// error.
func forEachMessage(fetchCmd *imapclient.FetchCommand, folder, emptyBodyMsg string, fn func(buffer *imapclient.FetchMessageBuffer) error) error {
	for item := fetchCmd.Next(); item != nil; item = fetchCmd.Next() {
		buffer, err := item.Collect()
		if err != nil {
			slog.Warn("could not download mail", "folder", folder, "uid", item.SeqNum, "error", err)
			continue
		}
		if len(buffer.BodySection) == 0 {
			slog.Warn(emptyBodyMsg, "folder", folder, "uid", buffer.UID)
			continue
		}
		if err := fn(buffer); err != nil {
			return err
		}
	}
	return nil
}

// fetchEnvelopes fetches the filter headers of the messages described by
// sets from the currently selected folder.
func fetchEnvelopes(ctx context.Context, client *imapclient.Client, folder string, sets []imap.NumSet) ([]envelope, error) {
	var envelopes []envelope
	for _, set := range sets {
		fetchCmd, err := startFetch(ctx, client, set, []*imap.FetchItemBodySection{{
			Specifier:    imap.PartSpecifierHeader,
			HeaderFields: headerFields,
			Peek:         true,
		}})
		if err != nil {
			return nil, err
		}
		err = forEachMessage(fetchCmd, folder, "the server delivered no headers", func(buffer *imapclient.FetchMessageBuffer) error {
			env, err := parseEnvelope(buffer.UID, buffer.BodySection[0].Bytes)
			if err != nil {
				slog.Warn("could not read the headers", "folder", folder, "uid", buffer.UID, "error", err)
				return nil
			}
			slog.Debug("mail checked", "folder", folder, "uid", env.uid,
				"sender", env.from, "to", env.to, "subject", env.subject,
				"date", env.date)
			envelopes = append(envelopes, env)
			return nil
		})
		if err != nil {
			return nil, err
		}
		if err := fetchCmd.Close(); err != nil {
			slog.Warn("fetch incomplete in folder", "folder", folder, "error", err)
		}
	}
	return envelopes, nil
}

// parseEnvelope extracts the filter-relevant fields from raw header bytes.
func parseEnvelope(uid imap.UID, raw []byte) (envelope, error) {
	reader, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return envelope{}, fmt.Errorf("could not parse the header block: %w", err)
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
		return nil, fmt.Errorf("could not parse the message: %w", err)
	}

	msg := &Message{Subject: noSubject}
	if from, err := reader.Header.AddressList("From"); err == nil && len(from) > 0 {
		msg.Sender = from[0].Name
		if msg.Sender == "" {
			msg.Sender = from[0].Address
		}
		msg.SenderAddress = from[0].Address
	}
	msg.AutoSubmitted = strings.TrimSpace(reader.Header.Get("Auto-Submitted"))
	msg.Recipients = collectRecipients(reader.Header)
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
			return nil, fmt.Errorf("could not read the message part: %w", err)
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
			// A text part without a filename is the mail body. The
			// first HTML and the first plain part are kept: body
			// submissions prefer the HTML variant and fall back to the
			// plain one. Every other anonymous part is dropped.
			switch bodyMediaType(part.Header.Get("Content-Type")) {
			case "text/html":
				if msg.HTMLBody == nil {
					if msg.HTMLBody, err = io.ReadAll(part.Body); err != nil {
						return nil, fmt.Errorf("could not read the HTML body: %w", err)
					}
				}
			case "text/plain":
				if msg.TextBody == nil {
					if msg.TextBody, err = io.ReadAll(part.Body); err != nil {
						return nil, fmt.Errorf("could not read the plain body: %w", err)
					}
				}
			}
			continue
		}

		content, err := io.ReadAll(part.Body)
		if err != nil {
			return nil, fmt.Errorf("could not read attachment %q: %w", filename, err)
		}
		msg.Attachments = append(msg.Attachments, Attachment{Filename: filename, Content: content})
	}
	return msg, nil
}

// bodyMediaType returns the media type of a message part's
// Content-Type header. A missing or unparsable header means plain text:
// RFC 5322 defaults a body to text/plain in the us-ascii charset.
func bodyMediaType(contentType string) string {
	if contentType == "" {
		return "text/plain"
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "text/plain"
	}
	return mediaType
}

// recipientHeaderOrder lists the headers the forward target is derived
// from, most specific first: the addresses the sender explicitly chose
// (To, Cc, Resent-To) come before the envelope traces (Delivered-To,
// X-Original-To) the server adds on delivery.
var recipientHeaderOrder = []string{"To", "Cc", "Resent-To", "Delivered-To", "X-Original-To"}

// collectRecipients gathers every destination address of the message in
// recipientHeaderOrder, each header's entries in their written order,
// duplicates dropped case-insensitively. Unparsable entries are skipped.
func collectRecipients(header mail.Header) []string {
	var recipients []string
	seen := make(map[string]bool)
	consider := func(address *mail.Address) {
		if address.Address == "" || seen[strings.ToLower(address.Address)] {
			return
		}
		seen[strings.ToLower(address.Address)] = true
		recipients = append(recipients, address.Address)
	}
	for _, field := range recipientHeaderOrder {
		if field == "To" || field == "Cc" || field == "Resent-To" {
			if addresses, err := header.AddressList(field); err == nil {
				for _, address := range addresses {
					consider(address)
				}
			}
			continue
		}
		// Delivered-To and X-Original-To are plain header fields rather
		// than address lists; parse their raw value.
		if raw := strings.TrimSpace(header.Get(field)); raw != "" {
			if addresses, err := mail.ParseAddressList(raw); err == nil {
				for _, address := range addresses {
					consider(address)
				}
			}
		}
	}
	return recipients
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
