// Package dnsquery asks one DNS server one question. Go's own resolver only
// asks the servers of /etc/resolv.conf, and cannot ask for an SOA; RAYXO
// needs both to see whether every DNS server of a cluster gives the same
// answer, whether a zone's signatures hold (see signature.go), and which
// answer resolvers around the world have.
package dnsquery

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// The record types that can be asked for.
const (
	TypeA      uint16 = 1
	TypeNS     uint16 = 2
	TypeCNAME  uint16 = 5
	TypeSOA    uint16 = 6
	TypeMX     uint16 = 15
	TypeTXT    uint16 = 16
	TypeAAAA   uint16 = 28
	TypeSRV    uint16 = 33
	TypeRRSIG  uint16 = 46
	TypeDNSKEY uint16 = 48
	TypeNSEC3  uint16 = 50
	TypeCAA    uint16 = 257
)

// The answer codes RAYXO tells apart.
const (
	Success  = 0
	NXDomain = 3
	Refused  = 5
)

const (
	classIN = 1
	// timeout bounds one try; a lost packet is asked for once more.
	timeout = 2 * time.Second
	tries   = 2
	// headerSize is the size of a DNS message's header.
	headerSize = 12
	// maxPointers is how many compression pointers one name may follow.
	maxPointers = 32

	// typeOPT is the record that says what the asker understands (EDNS):
	// here, answers over UDP of up to udpSize bytes, which no network has to
	// split, and with wantSignatures those of DNSSEC.
	typeOPT        = 41
	udpSize        = 1232
	wantSignatures = 0x8000
	// recursionDesired is the bit of the header that asks a resolver to look
	// elsewhere for the answer.
	recursionDesired = 0x01
)

var errMessage = errors.New("unreadable DNS answer")

// Record is one record of an answer's answer section.
type Record struct {
	// Name is lowercase without the trailing dot.
	Name string
	Type uint16
	// TTL is how many seconds the answer may still be kept.
	TTL uint32
	// Text is the value: a host name for NS and CNAME, the joined strings for
	// TXT, an address for A and AAAA, "priority host" for MX, "priority weight
	// port host" for SRV and "flags tag value" for CAA.
	Text string
	// Serial is an SOA's serial.
	Serial uint32
	// Data is the value of a DNSSEC record as it was sent; those hold no
	// compressed names.
	Data []byte
}

// Answer is a server's answer.
type Answer struct {
	Code          int
	Authoritative bool
	Records       []Record
	// Authority says who answers for a name, or proves that there is none.
	Authority []Record
}

// Options change how a question is asked.
type Options struct {
	// Recurse has a resolver look elsewhere for the answer.
	Recurse bool
	// Signatures asks for DNSSEC's records too.
	Signatures bool
}

// Ask asks server for the records of name with type kind, without asking it
// to look elsewhere. An error means no usable answer arrived; an answer with
// another Code than Success is not an error.
func Ask(ctx context.Context, server netip.AddrPort, name string, kind uint16) (Answer, error) {
	return Query(ctx, server, name, kind, Options{})
}

// Query is Ask with options.
func Query(ctx context.Context, server netip.AddrPort, name string, kind uint16, options Options) (Answer, error) {
	question, id, err := newQuestion(name, kind, options)
	if err != nil {
		return Answer{}, err
	}

	var answer Answer

	for range tries {
		var message []byte

		message, err = exchange(ctx, "udp", server, question, id)
		if err == nil && message[2]&0x02 != 0 {
			// Truncated: the whole answer only fits TCP.
			message, err = exchange(ctx, "tcp", server, question, id)
		}

		if err == nil {
			answer, err = parse(message)
		}

		if err == nil || ctx.Err() != nil {
			return answer, err
		}
	}

	return Answer{}, err
}

// newQuestion builds the query and returns it with its random id.
func newQuestion(name string, kind uint16, options Options) ([]byte, uint16, error) {
	var random [2]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, 0, err
	}

	id := binary.BigEndian.Uint16(random[:])

	message := make([]byte, headerSize, headerSize+len(name)+6)
	binary.BigEndian.PutUint16(message[0:], id)
	binary.BigEndian.PutUint16(message[4:], 1)

	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if label == "" || len(label) > 63 {
			return nil, 0, fmt.Errorf("%q is not a DNS name", name)
		}

		message = append(message, byte(len(label)))
		message = append(message, label...)
	}

	message = append(message, 0)
	if len(message)-headerSize > 255 {
		return nil, 0, fmt.Errorf("%q is not a DNS name", name)
	}

	message = binary.BigEndian.AppendUint16(message, kind)
	message = binary.BigEndian.AppendUint16(message, classIN)

	if options.Recurse {
		message[2] |= recursionDesired
	}

	if options.Signatures {
		binary.BigEndian.PutUint16(message[10:], 1)
		message = append(message, 0)
		message = binary.BigEndian.AppendUint16(message, typeOPT)
		message = binary.BigEndian.AppendUint16(message, udpSize)
		message = binary.BigEndian.AppendUint32(message, wantSignatures)
		message = binary.BigEndian.AppendUint16(message, 0)
	}

	return message, id, nil
}

// exchange sends question over network and returns the answer to it.
func exchange(ctx context.Context, network string, server netip.AddrPort, question []byte, id uint16) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var dialer net.Dialer

	conn, err := dialer.DialContext(ctx, network, server.String())
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	// A cancelled ctx ends the wait at once.
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	if network == "tcp" {
		framed := binary.BigEndian.AppendUint16(nil, uint16(len(question)))
		if _, err := conn.Write(append(framed, question...)); err != nil {
			return nil, err
		}

		var size [2]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return nil, err
		}

		message := make([]byte, binary.BigEndian.Uint16(size[:]))
		if _, err := io.ReadFull(conn, message); err != nil {
			return nil, err
		}

		if !answers(message, question, id) {
			return nil, errMessage
		}

		return message, nil
	}

	if _, err := conn.Write(question); err != nil {
		return nil, err
	}

	buffer := make([]byte, 4096)

	for {
		n, err := conn.Read(buffer)
		if err != nil {
			return nil, err
		}

		// Anything that does not answer this question is not ours; the right
		// answer may still come.
		if answers(buffer[:n], question, id) {
			return buffer[:n], nil
		}
	}
}

// answers reports whether message is a response to question.
func answers(message, question []byte, id uint16) bool {
	// What was asked ends behind the name, the type and the class; what
	// follows it only says what the asker understands.
	_, end, err := readName(question, headerSize)
	if err != nil {
		return false
	}

	end += 4

	return len(message) >= end &&
		binary.BigEndian.Uint16(message) == id &&
		message[2]&0x80 != 0 &&
		binary.BigEndian.Uint16(message[4:]) == 1 &&
		strings.EqualFold(string(message[headerSize:end]), string(question[headerSize:end]))
}

// parse reads the header, the answer section and the authority section of
// message.
func parse(message []byte) (Answer, error) {
	if len(message) < headerSize {
		return Answer{}, errMessage
	}

	answer := Answer{Code: int(message[3] & 0x0f), Authoritative: message[2]&0x04 != 0}

	_, offset, err := readName(message, headerSize)
	if err != nil {
		return Answer{}, err
	}

	offset += 4

	if answer.Records, offset, err = readSection(message, offset, binary.BigEndian.Uint16(message[6:])); err != nil {
		return Answer{}, err
	}

	if answer.Authority, _, err = readSection(message, offset, binary.BigEndian.Uint16(message[8:])); err != nil {
		return Answer{}, err
	}

	return answer, nil
}

// readSection reads count records from offset on, and returns them with the
// offset behind them.
func readSection(message []byte, offset int, count uint16) ([]Record, int, error) {
	var records []Record

	for range count {
		var (
			record Record
			err    error
		)

		record.Name, offset, err = readName(message, offset)
		if err != nil {
			return nil, 0, err
		}

		if offset+10 > len(message) {
			return nil, 0, errMessage
		}

		record.Type = binary.BigEndian.Uint16(message[offset:])
		record.TTL = binary.BigEndian.Uint32(message[offset+4:])
		size := int(binary.BigEndian.Uint16(message[offset+8:]))
		offset += 10

		if offset+size > len(message) {
			return nil, 0, errMessage
		}

		if err := record.read(message, offset, size); err != nil {
			return nil, 0, err
		}

		records = append(records, record)
		offset += size
	}

	return records, offset, nil
}

// read fills in the record's value from the size bytes at offset.
func (r *Record) read(message []byte, offset, size int) error {
	switch r.Type {
	case TypeRRSIG, TypeDNSKEY, TypeNSEC3:
		r.Data = append([]byte(nil), message[offset:offset+size]...)
	case TypeA, TypeAAAA:
		if address, ok := netip.AddrFromSlice(message[offset : offset+size]); ok {
			r.Text = address.String()
		}
	case TypeNS, TypeCNAME:
		name, _, err := readName(message, offset)
		if err != nil {
			return err
		}

		r.Text = name
	case TypeMX:
		return r.readHost(message, offset, size, 1)
	case TypeSRV:
		return r.readHost(message, offset, size, 3)
	case TypeCAA:
		if size < 2 || 2+int(message[offset+1]) > size {
			return errMessage
		}

		tag := offset + 2 + int(message[offset+1])
		r.Text = strconv.Itoa(int(message[offset])) + " " + string(message[offset+2:tag]) + " " + string(message[tag:offset+size])
	case TypeTXT:
		for at := offset; at < offset+size; {
			length := int(message[at])
			if at+1+length > offset+size {
				return errMessage
			}

			r.Text += string(message[at+1 : at+1+length])
			at += 1 + length
		}
	case TypeSOA:
		_, at, err := readName(message, offset)
		if err != nil {
			return err
		}

		if _, at, err = readName(message, at); err != nil {
			return err
		}

		if at+4 > len(message) {
			return errMessage
		}

		r.Serial = binary.BigEndian.Uint32(message[at:])
	}

	return nil
}

// readHost fills in a value of some numbers and the host name behind them.
func (r *Record) readHost(message []byte, offset, size, numbers int) error {
	if size < 2*numbers+1 {
		return errMessage
	}

	for i := range numbers {
		r.Text += strconv.Itoa(int(binary.BigEndian.Uint16(message[offset+2*i:]))) + " "
	}

	name, _, err := readName(message, offset+2*numbers)
	if err != nil {
		return err
	}

	r.Text += name

	return nil
}

// readName reads the name at offset and returns it with the offset behind it.
func readName(message []byte, offset int) (string, int, error) {
	var labels []string

	end, pointers := -1, 0

	for {
		if offset >= len(message) {
			return "", 0, errMessage
		}

		length := int(message[offset])

		switch {
		case length == 0:
			if end < 0 {
				end = offset + 1
			}

			return strings.ToLower(strings.Join(labels, ".")), end, nil
		case length&0xc0 == 0xc0:
			if offset+1 >= len(message) || pointers == maxPointers {
				return "", 0, errMessage
			}

			if end < 0 {
				end = offset + 2
			}

			offset = (length&0x3f)<<8 | int(message[offset+1])
			pointers++
		case length > 63 || offset+1+length > len(message):
			return "", 0, errMessage
		default:
			labels = append(labels, string(message[offset+1:offset+1+length]))
			offset += 1 + length
		}
	}
}
