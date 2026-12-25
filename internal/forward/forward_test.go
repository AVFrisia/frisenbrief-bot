package forward

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

// testMail is the mail most tests send: original attachment plus the
// converted LaTeX file, threaded into the original conversation.
func testMail() *Mail {
	return &Mail{
		From:       "bot@avfrisia.de",
		FromName:   "Frisenbrief-Bot",
		To:         "frisenbrief@avfrisia.de",
		Subject:    "Wattbericht",
		InReplyTo:  "<original@example.org>",
		References: "<older@example.org> <original@example.org>",
		ReplyTo:    "erika@example.org",
		Body:       "The attachments were converted.\r\n",
		Attachments: []Attachment{
			{Name: "artikel.docx", Content: []byte("docx-Inhalt")},
			{Name: "artikel.tex", Content: []byte("% Von: Erika\r\n")},
		},
	}
}

// TestRenderRoundTrip renders the mail and parses it back: every header
// and every part must survive the trip.
func TestRenderRoundTrip(t *testing.T) {
	buf, err := Render(testMail())
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	reader, err := mail.CreateReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("parsing rendered mail: %v", err)
	}
	header := reader.Header
	if from, err := header.AddressList("From"); err != nil || len(from) != 1 ||
		from[0].Address != "bot@avfrisia.de" || from[0].Name != "Frisenbrief-Bot" {
		t.Errorf("From = %v (err %v), want Frisenbrief-Bot <bot@avfrisia.de>", from, err)
	}
	if to, err := header.AddressList("To"); err != nil || len(to) != 1 || to[0].Address != "frisenbrief@avfrisia.de" {
		t.Errorf("To = %v (err %v), want frisenbrief@avfrisia.de", to, err)
	}
	if replyTo, err := header.AddressList("Reply-To"); err != nil || len(replyTo) != 1 || replyTo[0].Address != "erika@example.org" {
		t.Errorf("Reply-To = %v (err %v), want erika@example.org", replyTo, err)
	}
	if subject, err := header.Text("Subject"); err != nil || subject != "Wattbericht" {
		t.Errorf("Subject = %q (err %v), want Wattbericht", subject, err)
	}
	if id := header.Get("In-Reply-To"); id != "<original@example.org>" {
		t.Errorf("In-Reply-To = %q, want the original Message-ID", id)
	}
	if refs := header.Get("References"); refs != "<older@example.org> <original@example.org>" {
		t.Errorf("References = %q, want the continued chain", refs)
	}
	if submitted := header.Get("Auto-Submitted"); submitted != "auto-generated" {
		t.Errorf("Auto-Submitted = %q, want auto-generated so answer-bots stay silent", submitted)
	}
	if id, err := header.MessageID(); err != nil || id == "" {
		t.Errorf("Message-ID = %q (err %v), want a generated one", id, err)
	}
	if _, err := header.Date(); err != nil {
		t.Errorf("Date missing or unparsable: %v", err)
	}

	// The body is a text part, then one attachment per file.
	var bodyText string
	var names []string
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("reading part: %v", err)
		}
		switch header := part.Header.(type) {
		case *mail.InlineHeader:
			content, err := io.ReadAll(part.Body)
			if err != nil {
				t.Fatalf("reading body: %v", err)
			}
			bodyText = string(content)
		case *mail.AttachmentHeader:
			name, _ := header.Filename()
			names = append(names, name)
			if contentType, _, err := header.ContentType(); err != nil || contentType == "" {
				t.Errorf("attachment %s has no content type (err %v)", name, err)
			}
			content, err := io.ReadAll(part.Body)
			if err != nil {
				t.Fatalf("reading attachment %s: %v", name, err)
			}
			if name == "artikel.tex" && string(content) != "% Von: Erika\r\n" {
				t.Errorf("tex attachment content mangled: %q", content)
			}
		default:
			t.Errorf("unexpected part header type %T", part.Header)
		}
	}
	if !strings.Contains(bodyText, "The attachments were converted.") {
		t.Errorf("body text missing or reencoded: %q", bodyText)
	}
	if strings.Join(names, ",") != "artikel.docx,artikel.tex" {
		t.Errorf("attachments = %v, want both files in order", names)
	}
}

// TestRenderFallsBackToOctetStream checks the content type of a file the
// mime table does not know.
func TestRenderFallsBackToOctetStream(t *testing.T) {
	buf, err := Render(&Mail{
		From: "bot@avfrisia.de", To: "x@example.org", Subject: "s",
		Attachments: []Attachment{{Name: "anhang.unbekannt", Content: []byte("x")}},
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(buf.String(), "application/octet-stream") {
		t.Errorf("unknown extension did not fall back to octet-stream:\n%s", buf.String())
	}
}

// capturedMail is what the test SMTP server collects.
type capturedMail struct {
	from string
	to   []string
	data []byte
}

// collectBackend is a minimal go-smtp backend that records every mail.
type collectBackend struct {
	mails chan capturedMail
}

func (b *collectBackend) NewSession(_ *smtp.Conn) (smtp.Session, error) {
	return &collectSession{mails: b.mails}, nil
}

type collectSession struct {
	mails chan capturedMail
	mail  *capturedMail
}

func (s *collectSession) Mail(from string, _ *smtp.MailOptions) error {
	s.mail = &capturedMail{from: from}
	return nil
}

func (s *collectSession) Rcpt(to string, _ *smtp.RcptOptions) error {
	s.mail.to = append(s.mail.to, to)
	return nil
}

func (s *collectSession) Data(r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.mail.data = data
	s.mails <- *s.mail
	return nil
}

func (s *collectSession) Reset()        {}
func (s *collectSession) Logout() error { return nil }
func (s *collectSession) Close() error  { return nil }

// AuthMechanisms and Auth implement smtp.AuthSession.
func (s *collectSession) AuthMechanisms() []string {
	return []string{"PLAIN"}
}

func (s *collectSession) Auth(mech string) (sasl.Server, error) {
	if mech != "PLAIN" {
		return nil, errors.New("mechanism not supported")
	}
	return sasl.NewPlainServer(func(_, username, password string) error {
		if username != "bot@avfrisia.de" || password != "geheim" {
			return errors.New("Zugangsdaten falsch")
		}
		return nil
	}), nil
}

// startServer runs a go-smtp server on a local port and returns its port
// and the certificate it presents (needed to trust it on the client).
func startServer(t *testing.T, implicitTLS bool) (port int, cert tls.Certificate, mails chan capturedMail) {
	t.Helper()
	cert, err := selfSignedCert()
	if err != nil {
		t.Fatalf("self-signed certificate: %v", err)
	}
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{cert}}

	mails = make(chan capturedMail, 1)
	server := smtp.NewServer(&collectBackend{mails: mails})
	server.TLSConfig = tlsConfig
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	if implicitTLS {
		listener = tls.NewListener(listener, tlsConfig)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		_ = server.Serve(listener)
	}()
	return listener.Addr().(*net.TCPAddr).Port, cert, mails
}

// selfSignedCert builds a throwaway certificate for the test server.
func selfSignedCert() (tls.Certificate, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return tls.Certificate{}, err
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// trustingClientConfig builds a client config that accepts the test
// server's self-signed certificate — the production path uses the system
// roots instead.
func trustingClientConfig(cert tls.Certificate) *tls.Config {
	roots := x509.NewCertPool()
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		panic(err)
	}
	roots.AddCert(leaf)
	return &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS12}
}

// sendTestMail sends testMail() through sender and waits until the
// local server has captured it.
func sendTestMail(t *testing.T, sender *SMTP, mails chan capturedMail) capturedMail {
	t.Helper()
	if err := sender.Send(context.Background(), testMail()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case got := <-mails:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("server never received the mail")
	}
	return capturedMail{} // unreachable: t.Fatal ended the test
}

// TestSendViaStartTLS sends a mail through a real local SMTP server with
// STARTTLS, the default port-587 path.
func TestSendViaStartTLS(t *testing.T) {
	port, cert, mails := startServer(t, false)
	sender := New("localhost", port, "bot@avfrisia.de", "geheim")
	sender.tlsConfig = trustingClientConfig(cert)

	got := sendTestMail(t, sender, mails)
	if got.from != "bot@avfrisia.de" {
		t.Errorf("envelope from = %q, want the bot address", got.from)
	}
	if len(got.to) != 1 || got.to[0] != "frisenbrief@avfrisia.de" {
		t.Errorf("envelope to = %v, want the shared inbox", got.to)
	}
	if !bytes.Contains(got.data, []byte("Subject: Wattbericht")) {
		t.Errorf("subject did not reach the server:\n%s", got.data)
	}
	// The body travels quoted-printable encoded, so assert on a
	// pure-ASCII fragment of it.
	if !bytes.Contains(got.data, []byte("were converted")) {
		t.Errorf("body did not reach the server:\n%s", got.data)
	}
}

// TestSendViaImplicitTLS sends a mail through a real local SMTP server
// speaking TLS from the first byte, the port-465 path. The server listens
// on a random port; forcing the flag decouples the TLS mode from the
// port under test.
func TestSendViaImplicitTLS(t *testing.T) {
	port, cert, mails := startServer(t, true)
	sender := New("localhost", 465, "bot@avfrisia.de", "geheim")
	sender.implicitTLS = true
	sender.port = port
	sender.tlsConfig = trustingClientConfig(cert)

	got := sendTestMail(t, sender, mails)
	if got.from != "bot@avfrisia.de" || len(got.to) != 1 || got.to[0] != "frisenbrief@avfrisia.de" {
		t.Errorf("envelope = %q -> %v, want bot -> shared inbox", got.from, got.to)
	}
}

// TestSendAuthFailure reports a wrong password instead of delivering.
func TestSendAuthFailure(t *testing.T) {
	port, cert, _ := startServer(t, false)
	sender := New("localhost", port, "bot@avfrisia.de", "falsch")
	sender.tlsConfig = trustingClientConfig(cert)

	if err := sender.Send(context.Background(), testMail()); err == nil {
		t.Error("Send succeeded with a wrong password")
	}
}

// TestNewStripsIMAPPort checks that a host written with its IMAP port is
// reduced to the bare host: the SMTP port is chosen separately.
func TestNewStripsIMAPPort(t *testing.T) {
	sender := New("imap.example.org:993", 587, "bot@avfrisia.de", "geheim")
	if sender.host != "imap.example.org" {
		t.Errorf("host = %q, want the bare host", sender.host)
	}
}
