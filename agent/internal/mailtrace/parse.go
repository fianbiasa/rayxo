package mailtrace

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"rayxo/agent/internal/journal"
)

const (
	maxAddress   = 320
	maxAnswer    = 1000
	maxMessageID = 255
	maxName      = 255
	// maxDeliveries bounds the recipients a report keeps of one message.
	maxDeliveries = 1000
)

const (
	// plain is an address as Postfix writes it, without the quotes that let
	// it hold spaces, semicolons and angle brackets. No mailbox here can
	// have those, and with them it could imitate the rest of a line.
	plain = `<([^<>\s"\\]*)>`
	// address may be quoted too. Only a pattern that starts at the start of
	// the line and has nothing but fixed text before the address may use
	// it: it knows where the quotes begin, so what is in them stays there.
	address = `<("(?:[^"\\]|\\.)*"(?:@[^<>\s"\\]*)?|[^<>\s"\\]*)>`
)

var (
	// queued splits a line about a message in the queue into its ID and
	// the rest.
	queued = regexp.MustCompile(`^([0-9A-Za-z]{6,32}): (.*)$`)

	clientLine = regexp.MustCompile(`^client=([^\s,]+)(?:, |$)`)
	loginField = regexp.MustCompile(`, sasl_username=([^\s,<>"]+)(?:, |$)`)
	pickupLine = regexp.MustCompile(`^uid=(\d+) from=`)
	idLine     = regexp.MustCompile(`^message-id=(\S*)$`)
	queueLine  = regexp.MustCompile(`^from=` + address + `, size=(\d+), nrcpt=\d+ `)
	expireLine = regexp.MustCompile(`^from=` + address + `, status=(?:force-)?expired, `)
	tryLine    = regexp.MustCompile(`^to=` + address + `, (?:orig_to=` + address + `, )?relay=(.*?), (?:conn_use=\d+, )?delay=[\d.]+, delays=[\d./]+, dsn=(\d\.\d{1,3}\.\d{1,3}), status=(sent|deferred|bounced) \((.*)\)$`)

	// refusal is a message, or one recipient of it, that Postfix or one of
	// its filters did not take in. The answer repeats an address and comes
	// before the addresses, so all that follows it is read up to the end of
	// the line: text in an address that looks like the rest is not the rest.
	refusal    = regexp.MustCompile(`^(?:milter-)?reject: \S+ from ([^\s\[\]]+\[[^\s\[\]]*\])(?::\d+)?: (?:(\d)\d\d )?(?:(\d\.\d{1,3}\.\d{1,3}) )?(.*); from=` + plain + `(?: to=` + plain + `)?(?: proto=[A-Z]+)?(?: helo=<[^<>\s"]*>)?(?: sasl_[a-z]+=<?[^<>\s"]*>?)*$`)
	notOwnedBy = regexp.MustCompile(`: Sender address rejected: not owned by user ([^\s<>"]+)$`)

	// savedAs is the session in Dovecot's answer to a delivery, by which
	// its own lines name the mailbox's folder.
	savedAs   = regexp.MustCompile(`^250 2\.0\.0 <[^<>]*> (\S+) Saved$`)
	sieveLine = regexp.MustCompile(`^lmtp\([^()\s]+\)<\d+><([^<>\s]+)>: sieve: (.*)$`)
	// The line starts with the Message-ID, which the sender chose: what the
	// mailbox did is at its end.
	storedIn  = regexp.MustCompile(`^.*: stored mail into mailbox '(.+)'$`)
	discarded = regexp.MustCompile(`: discard action: Marked message to be discarded if not explicitly delivered \(discard action\)$`)
)

// notQueueIDs are words that start lines about no message.
var notQueueIDs = []string{"NOQUEUE", "warning", "statistics", "postscreen"}

// parser puts the lines of a report together.
type parser struct {
	username func(uid string) string
	// original turns an address this server made to pass a message on back
	// into the one it was made from; others stay as they are.
	original func(address string) string
	messages []*Message
	// open are the messages of this report whose queue ID still is theirs.
	open map[string]*Message
	// refused are the refusals without a queue ID, by what they say, so a
	// sender that keeps trying fills one entry.
	refused map[string]*Message
	// stored is what Dovecot said of a delivery, by its session. Its lines
	// come before or after Postfix's.
	stored   map[string]*storage
	sessions map[string]*Delivery
}

type storage struct {
	folders   []string
	discarded bool
}

func newParser(username, original func(string) string) *parser {
	return &parser{
		username: username,
		original: original,
		messages: []*Message{},
		open:     map[string]*Message{},
		refused:  map[string]*Message{},
		stored:   map[string]*storage{},
		sessions: map[string]*Delivery{},
	}
}

// add reads one line of the journal.
func (p *parser) add(entry journal.Entry) {
	at := entry.Time.Unix()

	if entry.Identifier == "dovecot" {
		p.addStorage(entry.Message)

		return
	}

	service, ok := strings.CutPrefix(entry.Identifier, "postfix/")
	if !ok {
		return
	}

	// Mailboxes send through the services submission and smtps, which only
	// serve who signed in.
	signedIn := false
	if name, program, found := strings.Cut(service, "/"); found {
		signedIn = name == "submission" || name == "smtps"
		service = program
	}

	if rest, ok := strings.CutPrefix(entry.Message, "NOQUEUE: "); ok {
		if service == "smtpd" {
			p.addRefusal(at, rest, signedIn)
		}

		return
	}

	match := queued.FindStringSubmatch(entry.Message)
	if match == nil || slices.Contains(notQueueIDs, match[1]) {
		return
	}

	p.addQueued(at, service, match[1], match[2])
}

// addQueued reads a line about the message with id in the queue.
func (p *parser) addQueued(at int64, service, id, rest string) {
	switch service {
	case "smtpd":
		if match := clientLine.FindStringSubmatch(rest); match != nil {
			message := p.start(id, at)
			message.Client = shorten(match[1], maxName)

			if login := loginField.FindStringSubmatch(rest); login != nil {
				message.Login = fit(strings.ToLower(login[1]))
			}

			return
		}

		p.addQueuedRefusal(id, at, rest)
	case "pickup":
		if match := pickupLine.FindStringSubmatch(rest); match != nil {
			p.start(id, at).User = p.username(match[1])
		}
	case "cleanup":
		if match := idLine.FindStringSubmatch(rest); match != nil {
			p.message(id, at).MessageID = shorten(match[1], maxMessageID)

			return
		}

		p.addQueuedRefusal(id, at, rest)
	case "qmgr":
		p.addQueueManager(id, at, rest)
	case "postsuper":
		if rest == "removed" {
			message := p.message(id, at)
			message.Deleted = true
			settle(message, Deleted)
			p.finished(message)
		}
	default:
		// The programs that deliver: smtp, lmtp, local, error, retry, …
		if match := tryLine.FindStringSubmatch(rest); match != nil {
			delivery := p.addTry(p.message(id, at), at, match)

			// Only Dovecot's own answer names a session of Dovecot; another
			// server can answer what it likes.
			if session := savedAs.FindStringSubmatch(match[6]); session != nil && delivery != nil && service == "lmtp" {
				p.sessions[session[1]] = delivery
			}
		}
	}
}

func (p *parser) addQueueManager(id string, at int64, rest string) {
	if rest == "removed" {
		p.finished(p.message(id, at))

		return
	}

	if match := queueLine.FindStringSubmatch(rest); match != nil {
		message := p.message(id, at)
		sender := fit(p.original(match[1]))
		message.Sender = &sender
		message.Size, _ = strconv.ParseInt(match[2], 10, 64)

		return
	}

	if expireLine.MatchString(rest) {
		message := p.message(id, at)
		message.Expired = true
		settle(message, Bounced)
	}
}

// addTry reads one try to deliver a message to a recipient.
func (p *parser) addTry(message *Message, at int64, match []string) *Delivery {
	recipient, orig := fit(p.original(match[1])), fit(p.original(match[2]))
	if recipient == "" {
		return nil
	}

	if strings.EqualFold(recipient, orig) {
		orig = ""
	}

	delivery := message.delivery(recipient, orig)
	if delivery == nil {
		return nil
	}

	relay := match[3]
	if relay == "none" {
		relay = ""
	}

	delivery.Status = Status(match[5])
	delivery.Code = match[4]
	delivery.Relay = shorten(relay, maxName)
	delivery.Answer = shorten(match[6], maxAnswer)
	delivery.At = at
	delivery.Attempts++

	return delivery
}

// addQueuedRefusal reads the refusal of a message that has a queue ID: by a
// filter, once it was all there, or of a further recipient.
func (p *parser) addQueuedRefusal(id string, at int64, rest string) {
	match := refusal.FindStringSubmatch(rest)
	if match == nil {
		return
	}

	message := p.message(id, at)
	status, code, answer := refused(match)

	// Postfix keeps what the local sendmail handed it and tries again.
	if message.User != "" && status == Postponed {
		status = Held
	}

	if message.Sender == nil {
		sender := fit(p.original(match[5]))
		message.Sender = &sender
	}

	if recipient := fit(p.original(match[6])); recipient != "" {
		if delivery := message.delivery(recipient, ""); delivery != nil {
			delivery.Status, delivery.Code, delivery.Answer, delivery.At = status, code, answer, at
			delivery.Attempts++
		}
	}

	// Refused as a whole: there is no line that says it is gone.
	if strings.HasPrefix(rest, "milter-reject: END-OF-MESSAGE") {
		p.finished(message)
	}
}

// addRefusal reads a refusal before the message had a queue ID.
func (p *parser) addRefusal(at int64, rest string, signedIn bool) {
	match := refusal.FindStringSubmatch(rest)
	if match == nil {
		return
	}

	sender, recipient := fit(p.original(match[5])), fit(p.original(match[6]))
	status, code, answer := refused(match)

	if recipient == "" {
		return
	}

	login := ""

	if signedIn {
		// The log does not name the mailbox. When it is the recipient that
		// was refused, the sender was looked at before and is the mailbox's
		// own; anything else is someone who did not sign in.
		if owner := notOwnedBy.FindStringSubmatch(answer); owner != nil {
			login = strings.ToLower(owner[1])
		} else if strings.Contains(answer, ">: Recipient address rejected: ") {
			login = strings.ToLower(sender)
		}

		if login == "" || len(login) > maxAddress {
			return
		}
	}

	key := strings.Join([]string{login, sender, recipient, string(status), answer}, "\x00")

	message := p.refused[key]
	if message == nil {
		message = &Message{At: at, Started: true, Finished: true, Login: login, Sender: &sender, Deliveries: []*Delivery{}}
		p.refused[key] = message
		p.messages = append(p.messages, message)
	}

	message.Client = shorten(match[1], maxName)

	delivery := message.delivery(recipient, "")
	delivery.Status, delivery.Code, delivery.Answer, delivery.At = status, code, answer, at
	delivery.Attempts++
}

// refused returns what a refusal says: a code that starts with 4 asks the
// sender to try again.
func refused(match []string) (Status, string, string) {
	status := Rejected
	if match[2] == "4" || (match[2] == "" && strings.HasPrefix(match[3], "4")) {
		status = Postponed
	}

	return status, match[3], shorten(match[4], maxAnswer)
}

// addStorage reads what a mailbox here did with a message.
func (p *parser) addStorage(line string) {
	match := sieveLine.FindStringSubmatch(line)
	if match == nil {
		return
	}

	found := p.stored[match[1]]
	if found == nil {
		found = &storage{}
		p.stored[match[1]] = found
	}

	if folder := storedIn.FindStringSubmatch(match[2]); folder != nil {
		if len(found.folders) < 5 && !slices.Contains(found.folders, folder[1]) {
			found.folders = append(found.folders, folder[1])
		}
	} else if discarded.MatchString(match[2]) {
		found.discarded = true
	}
}

// finish returns the messages of the report.
func (p *parser) finish() []*Message {
	for session, delivery := range p.sessions {
		if found := p.stored[session]; found != nil {
			delivery.Folder = shorten(strings.Join(found.folders, ", "), maxName)
			delivery.Discarded = found.discarded && len(found.folders) == 0
		}
	}

	return p.messages
}

// start is a new message with id: its first line.
func (p *parser) start(id string, at int64) *Message {
	message := &Message{QueueID: id, At: at, Started: true, Deliveries: []*Delivery{}}
	p.open[id] = message
	p.messages = append(p.messages, message)

	return message
}

// message is the message that has id now. A first line that is none of the
// beginning may belong to a message of an earlier report.
func (p *parser) message(id string, at int64) *Message {
	if message := p.open[id]; message != nil {
		return message
	}

	message := p.start(id, at)
	message.Started = false

	return message
}

func (p *parser) finished(message *Message) {
	message.Finished = true
	delete(p.open, message.QueueID)
}

// delivery is the entry of a recipient, or nil when there are too many.
func (m *Message) delivery(recipient, orig string) *Delivery {
	for _, delivery := range m.Deliveries {
		if delivery.Recipient == recipient && delivery.Original == orig {
			return delivery
		}
	}

	if len(m.Deliveries) >= maxDeliveries {
		return nil
	}

	delivery := &Delivery{Recipient: recipient, Original: orig}
	m.Deliveries = append(m.Deliveries, delivery)

	return delivery
}

// settle gives the recipients that were still being tried their end.
func settle(message *Message, status Status) {
	for _, delivery := range message.Deliveries {
		if delivery.Status == Deferred {
			delivery.Status = status
		}
	}
}

// QueuedFrom reads the line with which the queue manager takes up a message,
// without its queue ID: the envelope sender and the size in bytes.
func QueuedFrom(line string) (sender string, size int64, ok bool) {
	match := queueLine.FindStringSubmatch(line)
	if match == nil {
		return "", 0, false
	}

	size, err := strconv.ParseInt(match[2], 10, 64)

	return match[1], size, err == nil
}

// DeliveredTo reads the line of a message that was delivered, without its
// queue ID: the recipient.
func DeliveredTo(line string) (recipient string, ok bool) {
	match := tryLine.FindStringSubmatch(line)
	if match == nil || Status(match[5]) != Sent {
		return "", false
	}

	return match[1], true
}

// fit cuts an address that is longer than any real one before its domain,
// which says whose it is.
func fit(address string) string {
	at := strings.LastIndexByte(address, '@')
	if at < 0 || len(address) <= maxAddress || len(address)-at >= maxAddress {
		return shorten(address, maxAddress)
	}

	return shorten(address[:at], maxAddress-(len(address)-at)) + address[at:]
}

// shorten cuts text to length bytes, at the end of a character.
func shorten(text string, length int) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	if len(text) <= length {
		return text
	}

	text = text[:length]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}

	return text
}
