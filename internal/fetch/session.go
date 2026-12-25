// This file holds the daemon's long-lived counterpart to the one-off
// Stream: one authenticated connection that fetches incrementally by UID
// and waits for new mail with IMAP IDLE.

package fetch

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Batch is the result of one incremental fetch.
type Batch struct {
	// Messages are the mails that name sentTo in their recipient headers,
	// in ascending UID order — with and without attachments.
	Messages []*Message
	// Highest is the highest UID the batch examined, matched or not:
	// everything up to it has been looked at.
	Highest imap.UID
}

// Session is a logged-in IMAP connection that fetches new messages from
// the folder it selected last.
type Session struct {
	client *imapclient.Client
	// wake is signalled when the server reports a new message in the
	// selected mailbox. Buffered: a signal arriving outside IdleWait
	// must not be lost, it only causes one extra cheap cycle.
	wake chan struct{}
}

// Connect dials the IMAP server and logs in. The returned session
// signals new mail to IdleWait.
func Connect(host, email, password string, debug bool) (*Session, error) {
	s := &Session{wake: make(chan struct{}, 1)}
	client, err := dial(host, debug, &imapclient.UnilateralDataHandler{
		Mailbox: func(data *imapclient.UnilateralDataMailbox) {
			if data.NumMessages != nil {
				select {
				case s.wake <- struct{}{}:
				default:
				}
			}
		},
	})
	if err != nil {
		return nil, fmt.Errorf("connecting to %s failed: %w", host, err)
	}
	s.client = client
	if err := client.Login(email, password).Wait(); err != nil {
		s.Close()
		return nil, fmt.Errorf("login as %s failed: %w", email, err)
	}
	return s, nil
}

// Close logs out and closes the connection.
func (s *Session) Close() {
	if s == nil || s.client == nil {
		return
	}
	// LOGOUT is polite towards the server; the connection is closed
	// either way.
	_ = s.client.Logout().Wait()
	_ = s.client.Close()
}

// Status opens folder and reports its UIDVALIDITY and the UID the next
// new mail will get.
func (s *Session) Status(folder string) (uidValidity, uidNext uint32, err error) {
	selected, err := s.client.Select(folder, nil).Wait()
	if err != nil {
		return 0, 0, fmt.Errorf("could not open folder %s: %w", folder, err)
	}
	if selected.UIDNext == 0 {
		// Old RFC 2060 servers may leave UIDNEXT out. Without it the
		// "start from now" snapshot is impossible — a loud, retried
		// error beats a folder that silently never fetches anything.
		return 0, 0, fmt.Errorf("folder %s: the server does not report UIDNEXT, the daemon cannot tell which mails are new", folder)
	}
	return selected.UIDValidity, uint32(selected.UIDNext), nil
}

// NewMessages fetches every mail in folder with a UID above afterUID: the
// mails that name sentTo in their recipient headers come back in
// Messages, the rejected ones are logged and only advance Highest. The
// filter is applied client-side like in Stream, deliberately without a
// date limit: which mails are new is decided by the UID watermark alone.
func (s *Session) NewMessages(ctx context.Context, folder string, afterUID uint32, sentTo string) (Batch, error) {
	if afterUID == ^uint32(0) {
		// A watermark of MaxUint32 has nowhere left to go; treat it as
		// "nothing new" instead of wrapping the range start to 0.
		return Batch{}, nil
	}
	selected, err := s.client.Select(folder, nil).Wait()
	if err != nil {
		return Batch{}, fmt.Errorf("could not open folder %s: %w", folder, err)
	}
	var batch Batch
	if selected.NumMessages == 0 {
		return batch, nil
	}

	// afterUID+1 .. * covers every UID the watermark has not seen,
	// including ones assigned while this fetch is running.
	set := imap.UIDSet{imap.UIDRange{Start: imap.UID(afterUID + 1), Stop: 0}}
	envelopes, err := fetchEnvelopes(ctx, s.client, folder, []imap.NumSet{set})
	if err != nil {
		return Batch{}, err
	}

	uids, highest := newSince(envelopes, afterUID, sentTo)
	batch.Highest = highest
	if len(uids) == 0 {
		return batch, nil
	}
	slog.Info("matching mails found", "folder", folder, "count", len(uids))

	messages, err := fetchFull(ctx, s.client, folder, uidBatches(uids))
	if err != nil {
		return Batch{}, err
	}
	batch.Messages = messages
	return batch, nil
}

// newSince picks the mails that are new for the recipient filter. It
// first drops everything at or below afterUID: an "n:*" fetch always
// includes the newest message of the mailbox per RFC 3501, even when n
// is past every UID, so without this check the newest mail would be
// re-delivered — and re-forwarded — on every poll. An empty sentTo
// disables the recipient check: every new mail is kept. Of the rest it
// keeps the UIDs of the mails naming sentTo, in ascending order, and
// reports the highest UID examined. Like in Stream, the envelope
// recipients are already lowercase (parseEnvelope lowercases them);
// sentTo is lowered here.
func newSince(envelopes []envelope, afterUID uint32, sentTo string) (uids []imap.UID, highest imap.UID) {
	sentTo = strings.ToLower(sentTo)
	for _, env := range envelopes {
		if env.uid <= imap.UID(afterUID) {
			continue
		}
		if env.uid > highest {
			highest = env.uid
		}
		if sentTo == "" || strings.Contains(env.to, sentTo) {
			uids = append(uids, env.uid)
		} else {
			slog.Debug("mail discarded", "reason", "recipient does not match the filter",
				"uid", env.uid, "to", env.to, "subject", env.subject, "date", env.date)
		}
	}
	return uids, highest
}

// IdleWait waits until the server reports new mail in the selected
// mailbox, the poll interval has passed or ctx ends — whichever comes
// first. Servers without IDLE support (or with a failing IDLE) fall back
// to the plain timer. A nil error means the wait ended normally; only a
// broken connection or ctx cancellation returns an error.
func (s *Session) IdleWait(ctx context.Context, interval time.Duration) error {
	idle, err := s.client.Idle()
	if err != nil {
		// Without IDLE the daemon only learns about new mail at the next
		// tick. A one-off failure is harmless: the next wait tries again.
		slog.Debug("IDLE unavailable, waiting until the next poll interval", "error", err)
		return sleepCtx(ctx, interval)
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		s.stopIdle(idle)
		return ctx.Err()
	case <-s.wake:
		s.stopIdle(idle)
		return nil
	case <-timer.C:
		s.stopIdle(idle)
		return nil
	}
}

// stopIdle ends IDLE and waits for the server's acknowledgement, so the
// commands of the next cycle see a clean connection state. Failures are
// logged at Debug level: they surface through the next command anyway.
func (s *Session) stopIdle(idle *imapclient.IdleCommand) {
	if err := idle.Close(); err != nil {
		slog.Debug("IDLE could not be stopped cleanly", "error", err)
		return
	}
	if err := idle.Wait(); err != nil {
		slog.Debug("the IDLE acknowledgement never arrived", "error", err)
	}
}

// fetchFull downloads the full raw messages described by sets from the
// currently selected folder and parses them in ascending UID order.
func fetchFull(ctx context.Context, client *imapclient.Client, folder string, sets []imap.NumSet) ([]*Message, error) {
	var messages []*Message
	for _, set := range sets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		fetchCmd := client.Fetch(set, &imap.FetchOptions{
			UID:         true,
			BodySection: []*imap.FetchItemBodySection{{Peek: true}},
		})
		for item := fetchCmd.Next(); item != nil; item = fetchCmd.Next() {
			buffer, err := item.Collect()
			if err != nil {
				slog.Warn("could not download mail", "folder", folder, "uid", item.SeqNum, "error", err)
				continue
			}
			if len(buffer.BodySection) == 0 {
				slog.Warn("the server delivered no message content", "folder", folder, "uid", buffer.UID)
				continue
			}

			msg, err := parseMessage(buffer.BodySection[0].Bytes)
			switch {
			case err == nil:
			case ctx.Err() != nil:
				return nil, ctx.Err()
			default:
				slog.Warn("could not read mail", "folder", folder, "uid", buffer.UID, "error", err)
				continue
			}
			msg.UID = buffer.UID
			msg.Folder = folder
			messages = append(messages, msg)
		}
		if err := fetchCmd.Close(); err != nil {
			slog.Warn("fetch incomplete in folder", "folder", folder, "error", err)
		}
	}
	// The watermark logic relies on ascending order, and a server is
	// free to answer a FETCH in any order it likes.
	slices.SortFunc(messages, func(a, b *Message) int { return int(a.UID) - int(b.UID) })
	return messages, nil
}

// sleepCtx waits for d or until ctx ends.
func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
