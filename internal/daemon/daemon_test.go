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
// convertible .txt attachment and a conversation to thread into.
func frisenbrief(uid uint32) *fetch.Message {
	return &fetch.Message{
		UID:           imap.UID(uid),
		Folder:        "INBOX",
		Subject:       fmt.Sprintf("Wattbericht %d", uid),
		Sender:        "Erika Musterfrau",
		SenderAddress: "erika@example.org",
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
	box := &fakeBox{batches: []fetch.Batch{{
		Messages: []*fetch.Message{noAttachments},
		Highest:  3,
	}}}
	sender := newFakeSender()
	d, store := newTestDaemon(t, Options{}, sender)

	if err := d.cycle(context.Background(), "INBOX", box, 0); err != nil {
		t.Fatalf("cycle: %v", err)
	}
	if len(sender.mails) != 0 {
		t.Errorf("attachment-less mail was forwarded")
	}
	if last, _ := store.LastUID("INBOX"); last != 3 {
		t.Errorf("watermark = %d, want 3 (mail was decided)", last)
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
	d, _ := newTestDaemon(t, Options{Email: "bot@avfrisia.de", Recipient: "frisenbrief@avfrisia.de"}, sender)

	if err := d.forward(context.Background(), msg); err != nil {
		t.Fatalf("forward: %v", err)
	}
	if len(sender.mails) != 1 {
		t.Fatalf("forwarded %d mails, want 1", len(sender.mails))
	}
	mail := sender.mails[0]
	if mail.From != "bot@avfrisia.de" || mail.To != "frisenbrief@avfrisia.de" {
		t.Errorf("envelope = %q -> %q, want bot -> shared inbox", mail.From, mail.To)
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
