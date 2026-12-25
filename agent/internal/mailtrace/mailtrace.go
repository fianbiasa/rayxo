// Package mailtrace tells what became of every email, from the lines
// Postfix and Dovecot write to the journal: who sent it, each recipient,
// and whether it was delivered, waits, came back or was refused, with the
// answer of the other server.
//
// The lines of one message are spread over time, up to the five days
// Postfix keeps trying, so a report holds what was new since the cursor of
// the previous one; the panel puts the pieces together by queue ID. The
// agent keeps nothing.
package mailtrace

import (
	"context"
	"fmt"
	"os/user"
	"time"

	"rayxo/agent/internal/journal"
	"rayxo/agent/internal/srs"
)

// Lines is how many lines of the journal one report reads at most.
const Lines = 5000

// Status is what became of a message for one recipient.
type Status string

const (
	// Sent: the server of the recipient, or the mailbox here, has it.
	Sent Status = "sent"
	// Deferred: not accepted yet; Postfix tries again by itself.
	Deferred Status = "deferred"
	// Bounced: given up on; the sender gets a report.
	Bounced Status = "bounced"
	// Rejected: refused here before it was taken in.
	Rejected Status = "rejected"
	// Postponed: refused here for now; the sender should try again.
	Postponed Status = "postponed"
	// Held: from a script of an account, and waiting for its daily send
	// limit; Postfix tries it again by itself.
	Held Status = "held"
	// Deleted: taken out of the queue by the administrator.
	Deleted Status = "deleted"
)

// Message is what a report has of one message.
type Message struct {
	// QueueID is Postfix's name for the message. Short ones, from before
	// setup.sh turned long ones on, are used again for others later. Empty
	// for one refused before it got one.
	QueueID string `json:"queue_id"`
	// At is when the first line of it in this report was written.
	At int64 `json:"at"`
	// Started is whether this report has its beginning. Otherwise it goes
	// on with a message of an earlier report, if there is one.
	Started bool `json:"started"`
	// Finished is whether Postfix is done with it: the queue ID may belong
	// to another message from here on.
	Finished bool `json:"finished"`
	// Expired is whether Postfix gave up on the recipients it still tried.
	Expired bool `json:"expired"`
	// Deleted is whether it was deleted from the queue.
	Deleted bool `json:"deleted"`
	// Client is the server or device it came from, name[address].
	Client string `json:"client"`
	// Login is the mailbox that signed in to send it.
	Login string `json:"login"`
	// User is the Linux user that sent it with the local sendmail: a
	// hosting account's website, cron job or mail filter.
	User string `json:"user"`
	// MessageID is its Message-ID header.
	MessageID string `json:"message_id"`
	// Sender is its envelope sender: empty for a report of a mail server,
	// null when this report does not say.
	Sender     *string     `json:"sender"`
	Size       int64       `json:"size"`
	Deliveries []*Delivery `json:"deliveries"`
}

// Delivery is what became of a message for one recipient.
type Delivery struct {
	Recipient string `json:"recipient"`
	// Original is the address it was sent to, when a forwarder, catch-all
	// or pointer made Recipient of it.
	Original string `json:"original"`
	Status   Status `json:"status"`
	// Code is the enhanced status code, such as 5.1.1.
	Code string `json:"code"`
	// Relay is the server that answered, name[address]:port; empty when
	// none was reached.
	Relay string `json:"relay"`
	// Answer is what the server said, or why none was reached.
	Answer string `json:"answer"`
	// Folder is where the mailbox put it, when it is one here.
	Folder string `json:"folder"`
	// Discarded is whether a filter of the mailbox deleted it.
	Discarded bool `json:"discarded"`
	// At is the time of the last try, and Attempts how many this report
	// has.
	At       int64 `json:"at"`
	Attempts int   `json:"attempts"`
}

// Report is what happened since the cursor it was asked from.
type Report struct {
	Messages []*Message `json:"messages"`
	Cursor   string     `json:"cursor"`
	// Complete is false when there is more to read.
	Complete bool `json:"complete"`
}

// Config is where a Tracer gets the lines, so tests can hand it theirs.
type Config struct {
	// Read reads the journal; nil reads the server's.
	Read func(ctx context.Context, query journal.Query) (journal.Page, error)
	// UserID returns the id of a Linux user; nil asks the server.
	UserID func(name string) (string, error)
	// Username returns the name of a Linux user id; nil asks the server.
	Username func(uid string) (string, error)
	// Rewriter knows the addresses this server makes to pass messages on
	// (SRS). Anyone can write an address that looks like one, so only its
	// signature tells them apart. nil, or an error, reads none of them.
	Rewriter func() (*srs.Rewriter, error)
}

// Tracer makes reports.
type Tracer struct {
	cfg Config
}

// New returns a Tracer for cfg.
func New(cfg Config) *Tracer {
	if cfg.Read == nil {
		cfg.Read = journal.Reader{}.Read
	}

	if cfg.UserID == nil {
		cfg.UserID = func(name string) (string, error) {
			found, err := user.Lookup(name)
			if err != nil {
				return "", err
			}

			return found.Uid, nil
		}
	}

	if cfg.Username == nil {
		cfg.Username = func(uid string) (string, error) {
			found, err := user.LookupId(uid)
			if err != nil {
				return "", err
			}

			return found.Username, nil
		}
	}

	return &Tracer{cfg: cfg}
}

// Read returns what happened to email after cursor, or since a time when
// there is no cursor yet.
func (t *Tracer) Read(ctx context.Context, cursor string, since time.Time) (Report, error) {
	matches, err := Matches(t.cfg.UserID)
	if err != nil {
		return Report{}, err
	}

	page, err := t.cfg.Read(ctx, journal.Query{Matches: matches, After: cursor, Since: since, Lines: Lines})
	if err != nil {
		return Report{}, err
	}

	users := map[string]string{}
	parser := newParser(func(uid string) string {
		if name, ok := users[uid]; ok {
			return name
		}

		// An account that is gone by now sent it.
		name, err := t.cfg.Username(uid)
		if err != nil {
			name = ""
		}

		users[uid] = name

		return name
	}, t.original())

	for _, entry := range page.Entries {
		parser.add(entry)
	}

	return Report{Messages: parser.finish(), Cursor: page.Cursor, Complete: page.Complete}, nil
}

// original returns what turns an address this server made to pass a message
// on back into the one it was made from.
func (t *Tracer) original() func(address string) string {
	var rewriter *srs.Rewriter

	if t.cfg.Rewriter != nil {
		// Without it the addresses are shown as they are.
		rewriter, _ = t.cfg.Rewriter()
	}

	return func(address string) string {
		if rewriter != nil {
			if original, ok := rewriter.Reverse(address); ok {
				return original
			}
		}

		return address
	}
}

// Matches are the lines of the journal the mail server wrote itself.
// Every user of the server can write to the journal under any name, so the
// lines are told by the unit and the user they come from, which the journal
// fills in: Postfix's programs run as root or postfix, Dovecot's log is
// written by root. Ubuntu runs Postfix as postfix@-.service.
func Matches(userID func(name string) (string, error)) ([][]string, error) {
	matches, err := PostfixLines(userID)
	if err != nil {
		return nil, err
	}

	return append(matches, []string{"_SYSTEMD_UNIT=dovecot.service", "_UID=0"}), nil
}

// PostfixLines are the lines of Postfix among those of Matches.
func PostfixLines(userID func(name string) (string, error)) ([][]string, error) {
	postfix, err := userID("postfix")
	if err != nil {
		return nil, fmt.Errorf("find the user of Postfix: %w", err)
	}

	// Deleting a message from the queue, by the panel or by hand, is done
	// outside the units.
	matches := [][]string{{"_COMM=postsuper", "_UID=" + postfix}}

	for _, unit := range []string{"postfix@-.service", "postfix.service"} {
		for _, uid := range []string{"0", postfix} {
			matches = append(matches, []string{"_SYSTEMD_UNIT=" + unit, "_UID=" + uid})
		}
	}

	return matches, nil
}
