package dnsquery

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"
)

// serve answers every UDP question on a local port with reply(question).
func serve(t *testing.T, reply func(question []byte) [][]byte) netip.AddrPort {
	t.Helper()

	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	go func() {
		buffer := make([]byte, 1500)

		for {
			n, from, err := conn.ReadFrom(buffer)
			if err != nil {
				return
			}

			for _, message := range reply(append([]byte(nil), buffer[:n]...)) {
				_, _ = conn.WriteTo(message, from)
			}
		}
	}()

	return conn.LocalAddr().(*net.UDPAddr).AddrPort()
}

// answerWith turns question into a response with one answer record whose
// name points at the question.
func answerWith(question []byte, code byte, kind uint16, data []byte) []byte {
	message := append([]byte(nil), question...)
	message[2] |= 0x84
	message[3] = code

	if data == nil {
		return message
	}

	binary.BigEndian.PutUint16(message[6:], 1)
	message = append(message, 0xc0, headerSize)
	message = binary.BigEndian.AppendUint16(message, kind)
	message = binary.BigEndian.AppendUint16(message, classIN)
	message = binary.BigEndian.AppendUint32(message, 300)
	message = binary.BigEndian.AppendUint16(message, uint16(len(data)))

	return append(message, data...)
}

func TestAskReadsAnSOASerial(t *testing.T) {
	soa := []byte{3, 'n', 's', '1', 0xc0, headerSize, 4, 'h', 'o', 's', 't', 0}
	soa = binary.BigEndian.AppendUint32(soa, 2026122407)
	soa = append(soa, make([]byte, 16)...)

	server := serve(t, func(question []byte) [][]byte {
		// An answer to another question comes first and is passed over.
		stray := answerWith(question, 0, TypeSOA, soa)
		stray[0] ^= 0xff

		return [][]byte{stray, answerWith(question, 0, TypeSOA, soa)}
	})

	answer, err := Ask(context.Background(), server, "example.com", TypeSOA)
	if err != nil {
		t.Fatal(err)
	}

	if !answer.Authoritative || answer.Code != Success || len(answer.Records) != 1 ||
		answer.Records[0].Name != "example.com" || answer.Records[0].Serial != 2026122407 {
		t.Fatalf("answer = %+v", answer)
	}
}

func TestAskJoinsTheStringsOfATXTRecord(t *testing.T) {
	server := serve(t, func(question []byte) [][]byte {
		return [][]byte{answerWith(question, 0, TypeTXT, []byte{3, 'a', 'b', 'c', 2, 'd', 'e'})}
	})

	answer, err := Ask(context.Background(), server, "_acme-challenge.example.com", TypeTXT)
	if err != nil || len(answer.Records) != 1 || answer.Records[0].Text != "abcde" {
		t.Fatalf("answer = %+v, %v", answer, err)
	}
}

func TestARefusalIsAnAnswer(t *testing.T) {
	server := serve(t, func(question []byte) [][]byte {
		return [][]byte{answerWith(question, Refused, 0, nil)}
	})

	answer, err := Ask(context.Background(), server, "example.com", TypeSOA)
	if err != nil || answer.Code != Refused || len(answer.Records) != 0 {
		t.Fatalf("answer = %+v, %v", answer, err)
	}
}

func TestASilentServerIsAnError(t *testing.T) {
	server := serve(t, func([]byte) [][]byte { return nil })

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	if _, err := Ask(ctx, server, "example.com", TypeSOA); err == nil {
		t.Fatal("no error")
	}
}

func TestBrokenAnswersAreErrorsNotPanics(t *testing.T) {
	question, _, err := newQuestion("example.com", TypeSOA, Options{})
	if err != nil {
		t.Fatal(err)
	}

	whole := answerWith(question, 0, TypeSOA, append([]byte{0xc0, headerSize, 0xc0, headerSize}, make([]byte, 20)...))

	for size := range whole {
		_, _ = parse(whole[:size])
	}

	// A name that points at itself.
	loop := append([]byte(nil), question[:headerSize]...)
	if _, err := parse(append(loop, 0xc0, headerSize, 0, 6, 0, 1)); err == nil {
		t.Fatal("a pointer loop was read")
	}
}

func FuzzParse(f *testing.F) {
	question, _, _ := newQuestion("example.com", TypeTXT, Options{})
	f.Add(answerWith(question, 0, TypeTXT, []byte{3, 'a', 'b', 'c'}))
	f.Fuzz(func(_ *testing.T, message []byte) { _, _ = parse(message) })
}

func TestNamesThatAreNotDNSNamesAreRefused(t *testing.T) {
	for _, name := range []string{"", "a..b", string(make([]byte, 64)) + ".com"} {
		if _, _, err := newQuestion(name, TypeSOA, Options{}); err == nil {
			t.Errorf("%q was accepted", name)
		}
	}
}

func TestTheValueOfEveryTypeIsRead(t *testing.T) {
	host := []byte{4, 'm', 'a', 'i', 'l', 0xc0, headerSize}

	for _, test := range []struct {
		kind uint16
		data []byte
		want string
	}{
		{TypeA, []byte{192, 0, 2, 1}, "192.0.2.1"},
		{TypeAAAA, []byte{0x20, 1, 0xd, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}, "2001:db8::1"},
		{TypeNS, host, "mail.example.com"},
		{TypeCNAME, host, "mail.example.com"},
		{TypeMX, append([]byte{0, 10}, host...), "10 mail.example.com"},
		{TypeSRV, append([]byte{0, 10, 0, 5, 0x13, 0xc4}, host...), "10 5 5060 mail.example.com"},
		{TypeCAA, []byte("\x00\x05issueletsencrypt.org"), "0 issue letsencrypt.org"},
	} {
		server := serve(t, func(question []byte) [][]byte {
			return [][]byte{answerWith(question, 0, test.kind, test.data)}
		})

		answer, err := Ask(context.Background(), server, "example.com", test.kind)
		if err != nil || len(answer.Records) != 1 || answer.Records[0].Text != test.want || answer.Records[0].TTL != 300 {
			t.Errorf("type %d: answer = %+v, %v, want %q", test.kind, answer, err, test.want)
		}

		question, _, _ := newQuestion("example.com", test.kind, Options{})
		whole := answerWith(question, 0, test.kind, test.data)

		// A value cut short is an error or shorter, never a panic.
		for size := range len(test.data) {
			cut := append([]byte(nil), whole[:len(whole)-len(test.data)+size]...)
			binary.BigEndian.PutUint16(cut[len(cut)-size-2:], uint16(size))

			_, _ = parse(cut)
		}
	}
}

func TestOptionsAreAskedForAndTheAnswerIsStillRecognised(t *testing.T) {
	// Room for the times a question is asked again.
	questions := make(chan []byte, 8)

	server := serve(t, func(question []byte) [][]byte {
		questions <- question

		// The answer to a question with options comes without them here.
		end := headerSize + len("\x07example\x03com\x00") + 4
		reply := answerWith(question[:end], 0, TypeA, []byte{192, 0, 2, 1})
		reply[11] = 0

		return [][]byte{reply}
	})

	answer, err := Query(context.Background(), server, "example.com", TypeA, Options{Recurse: true, Signatures: true})
	if err != nil || len(answer.Records) != 1 {
		t.Fatalf("answer = %+v, %v", answer, err)
	}

	asked := <-questions

	if asked[2]&recursionDesired == 0 {
		t.Error("the resolver was not asked to look elsewhere")
	}

	if options := asked[len(asked)-11:]; asked[11] != 1 || binary.BigEndian.Uint16(options[1:]) != typeOPT || options[7]&0x80 == 0 {
		t.Errorf("the signatures were not asked for: %x", options)
	}
}
