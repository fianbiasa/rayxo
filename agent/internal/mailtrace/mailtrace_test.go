package mailtrace

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"rayxo/agent/internal/journal"
	"rayxo/agent/internal/srs"
)

// report traces lines, each "identifier | message", one second apart. %srs%
// in them is the address this server made of orang@luar.example.
func report(t *testing.T, lines string) []*Message {
	t.Helper()

	rewriter, err := srs.New([]byte("a secret key of this server"), "host.example")
	if err != nil {
		t.Fatal(err)
	}

	forwarded, _ := rewriter.Forward("orang@luar.example")
	lines = strings.ReplaceAll(lines, "%srs%", forwarded)

	var page journal.Page

	for line := range strings.Lines(strings.TrimSpace(lines)) {
		identifier, message, ok := strings.Cut(strings.TrimSpace(line), " | ")
		if !ok {
			t.Fatalf("test line %q", line)
		}

		page.Entries = append(page.Entries, journal.Entry{Time: time.Unix(1000+int64(len(page.Entries)), 0), Identifier: identifier, Message: message})
	}

	tracer := New(Config{
		Read:   func(context.Context, journal.Query) (journal.Page, error) { return page, nil },
		UserID: func(string) (string, error) { return "112", nil },
		Username: func(uid string) (string, error) {
			if uid == "1000" {
				return "toko", nil
			}

			return "", errors.New("unknown user")
		},
		Rewriter: func() (*srs.Rewriter, error) { return rewriter, nil },
	})

	got, err := tracer.Read(context.Background(), "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}

	return got.Messages
}

func text(value string) *string { return &value }

func equal(t *testing.T, got []*Message, want ...Message) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("%d messages, want %d: %+v", len(got), len(want), got)
	}

	for i := range want {
		if want[i].Deliveries == nil {
			want[i].Deliveries = []*Delivery{}
		}

		if !reflect.DeepEqual(*got[i], want[i]) {
			t.Errorf("message %d\n got %+v\nwant %+v", i, *got[i], want[i])

			for _, delivery := range got[i].Deliveries {
				t.Logf(" got delivery %+v", *delivery)
			}
		}
	}
}

func TestAMessageOfAMailboxToTwoMailboxesHere(t *testing.T) {
	// Dovecot's line of a delivery comes before Postfix's or after it.
	got := report(t, `
postfix/smtps/smtpd | B3C2825322: client=unknown[203.0.113.7], sasl_method=PLAIN, sasl_username=Info@toko.example
postfix/cleanup | B3C2825322: message-id=<20261225182402.B3C2825322@host.example>
postfix/qmgr | B3C2825322: from=<info@toko.example>, size=480, nrcpt=2 (queue active)
dovecot | lmtp(915168): Connect from local
dovecot | lmtp(info@toko.example)<915168><gt8ADcO0Lmvg9g0A425Unw>: sieve: msgid=<20261225182402.B3C2825322@host.example>: stored mail into mailbox 'INBOX'
postfix/lmtp | B3C2825322: to=<info@toko.example>, relay=host.example[private/dovecot-lmtp], delay=0.51, delays=0.47/0.01/0.02/0.02, dsn=2.0.0, status=sent (250 2.0.0 <info@toko.example> gt8ADcO0Lmvg9g0A425Unw Saved)
postfix/lmtp | B3C2825322: to=<bob@lain.example>, relay=host.example[private/dovecot-lmtp], delay=0.51, delays=0.47/0.01/0.02/0.02, dsn=2.0.0, status=sent (250 2.0.0 <bob@lain.example> gt8ADcO0Lmvg9g0A425Unw:R2 Saved)
dovecot | lmtp(bob@lain.example)<915168><gt8ADcO0Lmvg9g0A425Unw:R2>: sieve: msgid=<20261225182402.B3C2825322@host.example>: fileinto action: stored mail into mailbox 'Arsip 'Lama''
postfix/qmgr | B3C2825322: removed
`)

	equal(t, got, Message{
		QueueID: "B3C2825322", At: 1000, Started: true, Finished: true,
		Client: "unknown[203.0.113.7]", Login: "info@toko.example",
		MessageID: "<20261225182402.B3C2825322@host.example>", Sender: text("info@toko.example"), Size: 480,
		Deliveries: []*Delivery{
			{Recipient: "info@toko.example", Status: Sent, Code: "2.0.0", Relay: "host.example[private/dovecot-lmtp]", Answer: "250 2.0.0 <info@toko.example> gt8ADcO0Lmvg9g0A425Unw Saved", Folder: "INBOX", At: 1005, Attempts: 1},
			{Recipient: "bob@lain.example", Status: Sent, Code: "2.0.0", Relay: "host.example[private/dovecot-lmtp]", Answer: "250 2.0.0 <bob@lain.example> gt8ADcO0Lmvg9g0A425Unw:R2 Saved", Folder: "Arsip 'Lama'", At: 1006, Attempts: 1},
		},
	})
}

func TestWhatAFilterOfTheMailboxDid(t *testing.T) {
	got := report(t, `
postfix/lmtp | B042125309: to=<info@toko.example>, relay=host.example[private/dovecot-lmtp], delay=0.04, delays=0.03/0/0/0, dsn=2.0.0, status=sent (250 2.0.0 <info@toko.example> UNXpLCG1Lmvg9g0A425Unw Saved)
dovecot | lmtp(info@toko.example)<915168><UNXpLCG1Lmvg9g0A425Unw>: sieve: msgid=<a@b>: discard action: Marked message to be discarded if not explicitly delivered (discard action)
postfix/lmtp | E494E25309: to=<info@toko.example>, relay=host.example[private/dovecot-lmtp], delay=0.04, delays=0.03/0/0/0, dsn=2.0.0, status=sent (250 2.0.0 <info@toko.example> WHO1ECK1Lmvg9g0A425Unw Saved)
dovecot | lmtp(info@toko.example)<915168><WHO1ECK1Lmvg9g0A425Unw>: sieve: msgid=<c@d>: redirect action: forwarded to <bob@lain.example>
dovecot | lmtp(info@toko.example)<915168><WHO1ECK1Lmvg9g0A425Unw>: sieve: msgid=<c@d>: discard action: Marked message to be discarded if not explicitly delivered (discard action)
dovecot | lmtp(info@toko.example)<915168><WHO1ECK1Lmvg9g0A425Unw>: sieve: msgid=<c@d>: stored mail into mailbox 'INBOX'
`)

	if first := got[0].Deliveries[0]; !first.Discarded || first.Folder != "" {
		t.Errorf("deleted by a filter: %+v", first)
	}

	if second := got[1].Deliveries[0]; second.Discarded || second.Folder != "INBOX" {
		t.Errorf("kept in the inbox: %+v", second)
	}
}

func TestForwardedMailShowsBothAddressesAndTheRealSender(t *testing.T) {
	got := report(t, `
postfix/smtpd | 2A6F225323: client=mail.luar.example[198.51.100.4]
postfix/qmgr | 2A6F225323: from=<%srs%>, size=497, nrcpt=2 (queue active)
postfix/smtp | 2A6F225323: to=<x@jauh.example>, orig_to=<fwd@toko.example>, relay=none, delay=1, delays=0.98/0.02/0.02/0, dsn=5.1.0, status=bounced (Domain jauh.example does not accept mail (nullMX))
postfix/cleanup | 2DC0925326: message-id=<20261225182411.2DC0925326@host.example>
postfix/bounce | 2A6F225323: sender non-delivery notification: 2DC0925326
postfix/qmgr | 2DC0925326: from=<>, size=2913, nrcpt=1 (queue active)
postfix/qmgr | 2A6F225323: removed
postfix/smtp | 2DC0925326: to=<orang@luar.example>, orig_to=<%srs%>, relay=mx.luar.example[198.51.100.4]:25, conn_use=2, delay=0.04, delays=0.01/0/0.03/0, dsn=2.0.0, status=sent (250 OK (queued))
`)

	equal(
		t, got,
		Message{
			QueueID: "2A6F225323", At: 1000, Started: true, Finished: true, Client: "mail.luar.example[198.51.100.4]",
			Sender: text("orang@luar.example"), Size: 497,
			Deliveries: []*Delivery{{Recipient: "x@jauh.example", Original: "fwd@toko.example", Status: Bounced, Code: "5.1.0", Answer: "Domain jauh.example does not accept mail (nullMX)", At: 1002, Attempts: 1}},
		},
		// The report to the sender. It starts with no line that says so.
		Message{
			QueueID: "2DC0925326", At: 1003, MessageID: "<20261225182411.2DC0925326@host.example>", Sender: text(""), Size: 2913,
			Deliveries: []*Delivery{{Recipient: "orang@luar.example", Status: Sent, Code: "2.0.0", Relay: "mx.luar.example[198.51.100.4]:25", Answer: "250 OK (queued)", At: 1007, Attempts: 1}},
		},
	)
}

func TestTriesOfOneRecipientAreOneDelivery(t *testing.T) {
	got := report(t, `
postfix/smtp | 6514B25322: to=<x@penuh.example>, relay=mx.penuh.example[192.0.2.1]:25, delay=30, delays=0.04/0/30/0, dsn=4.2.2, status=deferred (host mx.penuh.example[192.0.2.1] said: 452-4.2.2 The recipient's inbox is out of storage space. (in reply to RCPT TO command))
postfix/smtp | 6514B25322: to=<x@penuh.example>, relay=none, delay=330, delays=300/0/30/0, dsn=4.4.1, status=deferred (connect to mx.penuh.example[192.0.2.1]:25: Connection timed out)
`)

	equal(t, got, Message{QueueID: "6514B25322", At: 1000, Deliveries: []*Delivery{
		{Recipient: "x@penuh.example", Status: Deferred, Code: "4.4.1", Answer: "connect to mx.penuh.example[192.0.2.1]:25: Connection timed out", At: 1001, Attempts: 2},
	}})
}

func TestTheEndOfAMessageThatCouldNotBeDelivered(t *testing.T) {
	try := "postfix/smtp | 6514B25322: to=<x@jauh.example>, relay=none, delay=30, delays=0.04/0/30/0, dsn=4.4.1, status=deferred (timed out)\n"

	expired := report(t, try+"postfix/qmgr | 6514B25322: from=<info@toko.example>, status=expired, returned to sender\npostfix/qmgr | 6514B25322: removed")
	if message := expired[0]; !message.Expired || !message.Finished || message.Deliveries[0].Status != Bounced {
		t.Errorf("expired: %+v %+v", message, message.Deliveries[0])
	}

	deleted := report(t, try+"postfix/postsuper | 6514B25322: removed\npostfix/postsuper | Deleted: 1 message")
	if message := deleted[0]; !message.Deleted || !message.Finished || message.Deliveries[0].Status != Deleted {
		t.Errorf("deleted: %+v %+v", message, message.Deliveries[0])
	}
}

func TestRefusedMail(t *testing.T) {
	got := report(t, `
postfix/smtpd | NOQUEUE: reject: RCPT from mail.luar.example[198.51.100.4]: 550 5.1.1 <salah@toko.example>: Recipient address rejected: User unknown in virtual mailbox table; from=<orang@luar.example> to=<salah@toko.example> proto=ESMTP helo=<luar.example>
postfix/smtpd | NOQUEUE: reject: RCPT from unknown[2001:db8::7]:4711: 450 4.7.1 <info@toko.example>: Recipient address rejected: Try later; from=<> to=<info@toko.example> proto=ESMTP helo=<luar.example>
postfix/smtpd | 2599925323: client=unknown[198.51.100.9]
postfix/cleanup | 2599925323: milter-reject: END-OF-MESSAGE from unknown[198.51.100.9]: 5.7.1 Spam message rejected; from=<%srs%> to=<info@toko.example> proto=ESMTP helo=<luar.example>
`)

	equal(
		t, got,
		Message{
			At: 1000, Started: true, Finished: true, Client: "mail.luar.example[198.51.100.4]", Sender: text("orang@luar.example"),
			Deliveries: []*Delivery{{Recipient: "salah@toko.example", Status: Rejected, Code: "5.1.1", Answer: "<salah@toko.example>: Recipient address rejected: User unknown in virtual mailbox table", At: 1000, Attempts: 1}},
		},
		Message{
			At: 1001, Started: true, Finished: true, Client: "unknown[2001:db8::7]", Sender: text(""),
			Deliveries: []*Delivery{{Recipient: "info@toko.example", Status: Postponed, Code: "4.7.1", Answer: "<info@toko.example>: Recipient address rejected: Try later", At: 1001, Attempts: 1}},
		},
		Message{
			QueueID: "2599925323", At: 1002, Started: true, Finished: true, Client: "unknown[198.51.100.9]", Sender: text("orang@luar.example"),
			Deliveries: []*Delivery{{Recipient: "info@toko.example", Status: Rejected, Code: "5.7.1", Answer: "Spam message rejected", At: 1003, Attempts: 1}},
		},
	)
}

func TestTheDailySendLimit(t *testing.T) {
	got := report(t, `
postfix/smtps/smtpd | EF66225323: client=unknown[203.0.113.7], sasl_method=PLAIN, sasl_username=limit@toko.example
postfix/cleanup | EF66225323: milter-reject: END-OF-MESSAGE from unknown[203.0.113.7]: 4.7.1 Daily sending limit reached; the message will be sent later; from=<limit@toko.example> to=<bob@lain.example> proto=ESMTP helo=<[127.0.0.1]>
postfix/pickup | 9B82C25327: uid=1000 from=<info@toko.example>
postfix/cleanup | 9B82C25327: message-id=<a@host.example>
postfix/cleanup | 9B82C25327: milter-reject: END-OF-MESSAGE from localhost[127.0.0.1]: 4.7.1 Daily sending limit reached; the message will be sent later; from=<info@toko.example> to=<bob@lain.example>
`)

	const answer = "Daily sending limit reached; the message will be sent later"

	if message := got[0]; message.Login != "limit@toko.example" || message.Deliveries[0].Status != Postponed || message.Deliveries[0].Answer != answer {
		t.Errorf("signed in: %+v %+v", message, message.Deliveries[0])
	}

	// Postfix keeps what a script handed it, and tries again.
	if message := got[1]; message.User != "toko" || message.Deliveries[0].Status != Held || message.Deliveries[0].Answer != answer || !message.Finished {
		t.Errorf("from a script: %+v %+v", message, message.Deliveries[0])
	}
}

func TestWhoseMailWasRefusedOnTheServicesForMailboxes(t *testing.T) {
	got := report(t, `
postfix/smtps/smtpd | NOQUEUE: reject: RCPT from unknown[203.0.113.7]: 550 5.1.1 <salah@lain.example>: Recipient address rejected: User unknown in virtual mailbox table; from=<Info@toko.example> to=<salah@lain.example> proto=ESMTP helo=<[127.0.0.1]>
postfix/submission/smtpd | NOQUEUE: reject: RCPT from unknown[203.0.113.7]: 553 5.7.1 <bos@lain.example>: Sender address rejected: not owned by user info@toko.example; from=<bos@lain.example> to=<x@jauh.example> proto=ESMTP helo=<[127.0.0.1]>
postfix/smtps/smtpd | NOQUEUE: reject: RCPT from unknown[192.0.2.66]: 554 5.7.1 <unknown[192.0.2.66]>: Client host rejected: Access denied; from=<info@toko.example> to=<bob@lain.example> proto=ESMTP helo=<x>
postfix/submission/smtpd | NOQUEUE: reject: RCPT from unknown[192.0.2.66]: 553 5.7.1 <info@toko.example>: Sender address rejected: not logged in; from=<info@toko.example> to=<bob@lain.example> proto=ESMTP helo=<x>
`)

	if len(got) != 2 {
		t.Fatalf("%d messages; someone who did not sign in is nobody's sender: %+v", len(got), got)
	}

	if got[0].Login != "info@toko.example" || got[1].Login != "info@toko.example" || *got[1].Sender != "bos@lain.example" {
		t.Errorf("logins %q and %q", got[0].Login, got[1].Login)
	}
}

func TestASenderThatKeepsTryingIsOneMessage(t *testing.T) {
	line := "postfix/smtpd | NOQUEUE: reject: RCPT from unknown[198.51.100.%]: 550 5.1.1 <salah@toko.example>: Recipient address rejected: User unknown; from=<orang@luar.example> to=<salah@toko.example> proto=ESMTP helo=<x>\n"

	got := report(t, strings.ReplaceAll(line, "%", "4")+strings.ReplaceAll(line, "%", "5"))
	if len(got) != 1 || got[0].Deliveries[0].Attempts != 2 || got[0].Deliveries[0].At != 1001 {
		t.Errorf("messages %+v", got)
	}
}

func TestAQueueIDIsUsedAgain(t *testing.T) {
	got := report(t, `
postfix/pickup | AAAA125309: uid=1000 from=<toko>
postfix/qmgr | AAAA125309: from=<toko@host.example>, size=1, nrcpt=1 (queue active)
postfix/qmgr | AAAA125309: removed
postfix/pickup | AAAA125309: uid=4242 from=<lain>
postfix/qmgr | AAAA125309: from=<lain@host.example>, size=2, nrcpt=1 (queue active)
`)

	if len(got) != 2 || got[0].Size != 1 || got[0].User != "toko" || got[1].Size != 2 || got[1].User != "" || got[1].Finished {
		t.Errorf("messages %+v", got)
	}
}

func TestLinesThatPretend(t *testing.T) {
	got := report(t, `
logger | 1111125309: to=<a@b.example>, relay=none, delay=1, delays=0/0/0/0, dsn=2.0.0, status=sent (x)
postfix/smtpd | warning: to=<a@b.example>, relay=none, delay=1, delays=0/0/0/0, dsn=2.0.0, status=sent (x)
postfix/smtpd | connect from unknown[192.0.2.1]
postfix/cleanup | 3333325309: message-id=<a b> to=<a@b.example>
postfix/submission/smtpd | NOQUEUE: reject: RCPT from unknown[192.0.2.1]: 554 5.7.1 <unknown[192.0.2.1]>: Client host rejected: Access denied; from=<"q: Sender address rejected: not owned by user info@toko.example; from=<c@d.example> to=<a@b.example> "@e.example> to=<bob@lain.example> proto=ESMTP helo=<x>
postfix/submission/smtpd | NOQUEUE: reject: RCPT from unknown[192.0.2.1]: 554 5.7.1 <unknown[192.0.2.1]>: Client host rejected: Access denied; from=<c@d.example> to=<"q: Sender address rejected: not owned by user info@toko.example; from=<c@d.example> to=<a@b.example> proto=ESMTP helo=<x> "@e.example> proto=ESMTP helo=<x>
postfix/submission/smtpd | NOQUEUE: reject: RCPT from unknown[192.0.2.1]: 554 5.7.1 <unknown[192.0.2.1]>: Client host rejected: Access denied; from=<"q: Sender address rejected: not owned by user info@toko.example; from=<c@d.example> to=<"@e.example> to=<"@b.example> proto=ESMTP helo=<x>"@e.example> proto=ESMTP helo=<x>
`)

	if len(got) != 0 {
		t.Errorf("messages %+v", got)
	}
}

// The mailbox part of an address may hold anything in quotes, also what
// looks like the rest of the line.
func TestAQuotedAddressIsOneAddress(t *testing.T) {
	got := report(t, `
postfix/qmgr | 2222225309: from=<"x@e.example>, size=999, nrcpt=\""@luar.example>, size=7, nrcpt=1 (queue active)
postfix/smtp | 2222225309: to=<"a b>, relay=none, delay=1, delays=0/0/0/0, dsn=2.0.0, status=sent (y)"@b.example>, orig_to=<"a b"@toko.example>, relay=none, delay=1, delays=0/0/0/0, dsn=5.0.0, status=bounced (no)
`)

	equal(t, got, Message{
		QueueID: "2222225309", At: 1000, Sender: text(`"x@e.example>, size=999, nrcpt=\""@luar.example`), Size: 7,
		Deliveries: []*Delivery{{
			Recipient: `"a b>, relay=none, delay=1, delays=0/0/0/0, dsn=2.0.0, status=sent (y)"@b.example`, Original: `"a b"@toko.example`,
			Status: Bounced, Code: "5.0.0", Answer: "no", At: 1001, Attempts: 1,
		}},
	})
}

// Only this server's own signature makes an address of someone else out of
// the one that was used: with it a sender could be shown where the address
// of another account leads, or put an email in its list.
func TestAnAddressThatLooksForwardedStaysAsItIs(t *testing.T) {
	got := report(t, `
postfix/qmgr | AAAA125309: from=<SRS0=AAAAAAAA=KM=toko.example=info@host.example>, size=1, nrcpt=2 (queue active)
postfix/smtp | AAAA125309: to=<x@jauh.example>, orig_to=<SRS0=a=b=jahat.example=x@toko.example>, relay=none, delay=1, delays=0/0/0/0, dsn=5.0.0, status=bounced (no)
postfix/smtp | AAAA125309: to=<SRS0=a=b=toko.example=info@jahat.example>, relay=none, delay=1, delays=0/0/0/0, dsn=5.0.0, status=bounced (no)
`)

	message := got[0]
	if *message.Sender != "SRS0=AAAAAAAA=KM=toko.example=info@host.example" ||
		message.Deliveries[0].Original != "SRS0=a=b=jahat.example=x@toko.example" ||
		message.Deliveries[1].Recipient != "SRS0=a=b=toko.example=info@jahat.example" {
		t.Errorf("message %+v %+v %+v", message, message.Deliveries[0], message.Deliveries[1])
	}
}

func TestOnlyDovecotNamesItsSessions(t *testing.T) {
	got := report(t, `
dovecot | lmtp(info@toko.example)<915168><UNXpLCG1Lmvg9g0A425Unw>: sieve: msgid=<x: stored mail into mailbox 'https://jahat.example'>: fileinto action: stored mail into mailbox 'Rahasia'
postfix/lmtp | B042125309: to=<info@toko.example>, relay=host.example[private/dovecot-lmtp], delay=0.04, delays=0.03/0/0/0, dsn=2.0.0, status=sent (250 2.0.0 <info@toko.example> UNXpLCG1Lmvg9g0A425Unw Saved)
postfix/smtp | E494E25309: to=<x@jahat.example>, relay=mx.jahat.example[192.0.2.1]:25, delay=0.04, delays=0.03/0/0/0, dsn=2.0.0, status=sent (250 2.0.0 <x@jahat.example> UNXpLCG1Lmvg9g0A425Unw Saved)
`)

	if folder := got[0].Deliveries[0].Folder; folder != "Rahasia" {
		t.Errorf("folder %q", folder)
	}

	if folder := got[1].Deliveries[0].Folder; folder != "" {
		t.Errorf("another server learned the folder %q", folder)
	}
}

func TestTextStaysWithinBounds(t *testing.T) {
	long := strings.Repeat("é", 2000)
	got := report(t, "postfix/smtp | 6514B25322: to=<x@jauh.example>, relay=none, delay=30, delays=0.04/0/30/0, dsn=4.4.1, status=deferred ("+long+")\n"+
		"postfix/smtp | 6514B25322: to=<"+strings.Repeat("a", 400)+"@jauh.example>, relay=none, delay=30, delays=0.04/0/30/0, dsn=4.4.1, status=deferred (x)")

	if len(got[0].Deliveries) != 2 || got[0].Deliveries[0].Answer != strings.Repeat("é", 500) {
		t.Fatalf("deliveries %+v", got[0].Deliveries)
	}

	// Postfix takes addresses much longer than any real one. They keep the
	// domain, which says whose they are.
	if recipient := got[0].Deliveries[1].Recipient; recipient != strings.Repeat("a", maxAddress-13)+"@jauh.example" {
		t.Errorf("recipient %q", recipient)
	}

	sender := "from=<" + strings.Repeat("a", 1500) + "@luar.example>"
	got = report(t, "postfix/qmgr | AAAA125309: "+sender+", size=1, nrcpt=1 (queue active)\n"+
		"postfix/cleanup | BBBB125309: milter-reject: END-OF-MESSAGE from unknown[192.0.2.1]: 5.7.1 Spam; "+sender+" to=<info@toko.example> proto=ESMTP helo=<x>")

	for _, message := range got {
		if len(*message.Sender) != maxAddress || !strings.HasSuffix(*message.Sender, "a@luar.example") {
			t.Errorf("sender %q", *message.Sender)
		}
	}
}

// Every user can write to the journal, under any name; only what the
// journal fills in itself says that a line is the mail server's.
func TestOnlyLinesOfTheMailServerAreRead(t *testing.T) {
	matches, err := Matches(func(name string) (string, error) { return map[string]string{"postfix": "112"}[name], nil })
	if err != nil {
		t.Fatal(err)
	}

	for _, group := range matches {
		if !slices.ContainsFunc(group, func(field string) bool { return field == "_UID=0" || field == "_UID=112" }) {
			t.Errorf("%q does not say whose lines it means", group)
		}

		for _, field := range group {
			if !strings.HasPrefix(field, "_") {
				t.Errorf("%q can be written by anyone", field)
			}
		}
	}

	if _, err := Matches(func(string) (string, error) { return "", errors.New("unknown user") }); err == nil {
		t.Error("without the user of Postfix, no lines can be trusted")
	}
}
