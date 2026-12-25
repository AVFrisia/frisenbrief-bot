// Package forward builds the converted mail and sends it back to the
// mail's recipient: the original attachments plus every generated LaTeX
// file, threaded into the original conversation.
package forward

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"mime"
	"net"
	"path/filepath"
	"strconv"
	"time"

	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

// implicitTLSPort speaks SMTP over TLS from the first byte (SMTPS);
// every other port starts in the clear and upgrades via STARTTLS.
const implicitTLSPort = 465

// dialTimeout bounds the TCP connect, commandTimeout the whole SMTP
// conversation afterwards: a hung server must not stall the daemon
// forever.
const (
	dialTimeout    = 30 * time.Second
	commandTimeout = 2 * time.Minute
)

// Attachment is one file attached to the outgoing mail.
type Attachment struct {
	Name    string
	Content []byte
}

// Mail is the outgoing mail built around the original mail.
type Mail struct {
	// From is the bot account: envelope sender and From header. The
	// original sender is not reused — the mail would fail SPF.
	From string
	// FromName is the display name rendered next to From, as
	// "Name <address>". Empty sends only the address.
	FromName string
	// To is the recipient the mail is delivered to.
	To string
	// Subject is the original subject, kept for threading and filtering.
	Subject string
	// InReplyTo is the Message-ID of the original mail.
	InReplyTo string
	// References continues the original mail's References chain.
	References string
	// ReplyTo points answers at the original sender.
	ReplyTo string
	// Body is the plain-text note above the attachments.
	Body        string
	Attachments []Attachment
}

// Sender sends built mails. It is an interface so the daemon can be
// tested without a mail server.
type Sender interface {
	Send(ctx context.Context, m *Mail) error
}

// SMTP sends mails to one server using the credentials of the IMAP
// account.
type SMTP struct {
	host     string
	port     int
	username string
	password string
	// implicitTLS selects TLS-from-the-first-byte (SMTPS) instead of
	// STARTTLS; New sets it for the implicit-TLS port, tests may force it.
	implicitTLS bool
	// tlsConfig is used for both TLS variants; tests inject a config
	// that accepts the test server's certificate.
	tlsConfig *tls.Config
}

// New returns an SMTP sender for the given server. A host that already
// carries an IMAP port ("host:993") is reduced to the bare host: the
// SMTP port is chosen separately.
func New(host string, port int, username, password string) *SMTP {
	if bare, _, err := net.SplitHostPort(host); err == nil {
		host = bare
	}
	return &SMTP{host: host, port: port, username: username, password: password, implicitTLS: port == implicitTLSPort}
}

// Send delivers m: it connects, authenticates with PLAIN and sends the
// rendered message. The connection is opened per mail — mails are rare,
// and a fresh connection cannot go stale.
func (s *SMTP) Send(ctx context.Context, m *Mail) error {
	raw, err := Render(m)
	if err != nil {
		return fmt.Errorf("could not build the message: %w", err)
	}
	conn, err := s.dial(ctx)
	if err != nil {
		return fmt.Errorf("connecting to %s failed: %w", s.host, err)
	}
	defer func() { _ = conn.Close() }()

	// STARTTLS is part of NewClientStartTLS's handshake; on the
	// implicit-TLS port the connection is already encrypted here. Both
	// paths greet again after the upgrade, RFC 3207 style.
	var client *smtp.Client
	if s.implicitTLS {
		client = smtp.NewClient(conn)
	} else {
		client, err = smtp.NewClientStartTLS(conn, s.tlsConf())
		if err != nil {
			return fmt.Errorf("STARTTLS failed: %w", err)
		}
	}
	defer func() { _ = client.Close() }()
	client.CommandTimeout = commandTimeout

	if err := client.Auth(sasl.NewPlainClient("", s.username, s.password)); err != nil {
		return fmt.Errorf("SMTP login as %s failed: %w", s.username, err)
	}
	if err := client.SendMail(m.From, []string{m.To}, raw); err != nil {
		return fmt.Errorf("the mail could not be sent: %w", err)
	}
	// QUIT is politeness: the delivery already happened, so its failure
	// is ignored and the connection closed either way.
	_ = client.Quit()
	return nil
}

// dial connects to host:port, with TLS from the first byte on the
// implicit-TLS port.
func (s *SMTP) dial(ctx context.Context) (net.Conn, error) {
	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(s.host, strconv.Itoa(s.port)))
	if err != nil {
		return nil, err
	}
	if !s.implicitTLS {
		return conn, nil
	}
	tlsConn := tls.Client(conn, s.tlsConf())
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return tlsConn, nil
}

// tlsConf returns the TLS configuration, defaulting to one that verifies
// the server certificate against the system roots.
func (s *SMTP) tlsConf() *tls.Config {
	if s.tlsConfig != nil {
		return s.tlsConfig
	}
	return &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}
}

// Render renders m as a complete RFC 5322 message: header, plain-text
// note and one part per attachment.
func Render(m *Mail) (*bytes.Buffer, error) {
	var header mail.Header
	if err := header.GenerateMessageID(); err != nil {
		return nil, fmt.Errorf("could not generate the Message-ID: %w", err)
	}
	header.SetDate(time.Now())
	header.SetAddressList("From", []*mail.Address{{Name: m.FromName, Address: m.From}})
	header.SetAddressList("To", []*mail.Address{{Address: m.To}})
	header.SetSubject(m.Subject)
	// The mail is generated automatically; the header marks it for other
	// automatic responders (RFC 3834) and keeps answer-bots from
	// answering the answer.
	header.SetText("Auto-Submitted", "auto-generated")
	if m.ReplyTo != "" {
		header.SetAddressList("Reply-To", []*mail.Address{{Address: m.ReplyTo}})
	}
	if m.InReplyTo != "" {
		header.SetText("In-Reply-To", m.InReplyTo)
	}
	if m.References != "" {
		header.SetText("References", m.References)
	}

	buf := &bytes.Buffer{}
	writer, err := mail.CreateWriter(buf, header)
	if err != nil {
		return nil, err
	}

	text := mail.InlineHeader{}
	text.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
	body, err := writer.CreateSingleInline(text)
	if err != nil {
		return nil, err
	}
	if _, err := body.Write([]byte(m.Body)); err != nil {
		return nil, err
	}
	if err := body.Close(); err != nil {
		return nil, err
	}

	for _, att := range m.Attachments {
		attHeader := mail.AttachmentHeader{}
		contentType := mime.TypeByExtension(filepath.Ext(att.Name))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		attHeader.SetContentType(contentType, nil)
		attHeader.SetFilename(att.Name)
		part, err := writer.CreateAttachment(attHeader)
		if err != nil {
			return nil, err
		}
		if _, err := part.Write(att.Content); err != nil {
			return nil, err
		}
		if err := part.Close(); err != nil {
			return nil, err
		}
	}

	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf, nil
}
