package websocket

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testLimit = 1024

// echoServer answers every message with itself and reports why each
// connection ended.
func echoServer(t *testing.T) (*httptest.Server, <-chan error) {
	t.Helper()

	ended := make(chan error, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := Upgrade(w, r, testLimit)
		if err != nil {
			ended <- err

			return
		}

		for {
			op, data, err := conn.ReadMessage()
			if err != nil {
				ended <- err

				return
			}

			if err := conn.WriteMessage(op, data); err != nil {
				ended <- err

				return
			}
		}
	}))
	t.Cleanup(server.Close)

	return server, ended
}

func dialRaw(t *testing.T, server *httptest.Server) net.Conn {
	t.Helper()

	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

func dial(t *testing.T, server *httptest.Server, limit int) *Conn {
	t.Helper()

	conn, _, err := Dial(t.Context(), dialRaw(t, server), "panel.test", "/", nil, limit)
	if err != nil {
		t.Fatal(err)
	}

	conn.ReadTimeout = 10 * time.Second

	return conn
}

func TestAMessageOfEveryLengthFormComesBackWhole(t *testing.T) {
	server, _ := echoServer(t)

	for _, size := range []int{0, 1, 125, 126, testLimit} {
		conn := dial(t, server, testLimit)
		sent := bytes.Repeat([]byte{0xC3}, size)

		if err := conn.WriteMessage(Binary, sent); err != nil {
			t.Fatal(err)
		}

		op, got, err := conn.ReadMessage()
		if err != nil || op != Binary || !bytes.Equal(got, sent) {
			t.Errorf("%d bytes came back as %d bytes, opcode %d, error %v", size, len(got), op, err)
		}

		_ = conn.Close()
	}
}

func TestALargeMessageOfTheServerArrives(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 70_000)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := Upgrade(w, r, testLimit)
		if err != nil {
			t.Error(err)

			return
		}

		_ = conn.WriteMessage(Binary, big)
		_, _, _ = conn.ReadMessage()
	}))
	t.Cleanup(server.Close)

	if _, got, err := dial(t, server, len(big)).ReadMessage(); err != nil || !bytes.Equal(got, big) {
		t.Errorf("got %d bytes, error %v", len(got), err)
	}
}

func TestTheHandshakeAnswersTheKeyOfTheRFC(t *testing.T) {
	if got := acceptKey("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Errorf("accept = %s", got)
	}
}

func TestABadHandshakeIsRefused(t *testing.T) {
	for name, test := range map[string]struct {
		change func(r *http.Request)
		status int
	}{
		"a POST":              {func(r *http.Request) { r.Method = http.MethodPost }, http.StatusMethodNotAllowed},
		"an ordinary request": {func(r *http.Request) { r.Header.Del("Upgrade") }, http.StatusBadRequest},
		"no Connection":       {func(r *http.Request) { r.Header.Del("Connection") }, http.StatusBadRequest},
		"another protocol":    {func(r *http.Request) { r.Header.Set("Upgrade", "h2c") }, http.StatusBadRequest},
		"another version":     {func(r *http.Request) { r.Header.Set("Sec-WebSocket-Version", "8") }, http.StatusUpgradeRequired},
		"no key":              {func(r *http.Request) { r.Header.Del("Sec-WebSocket-Key") }, http.StatusBadRequest},
		"a short key":         {func(r *http.Request) { r.Header.Set("Sec-WebSocket-Key", "c2hvcnQ=") }, http.StatusBadRequest},
		// A recorder cannot be hijacked, so a good handshake gets this far.
		"a good one": {func(*http.Request) {}, http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			r, recorder := httptest.NewRequest(http.MethodGet, "/terminal/ws", nil), httptest.NewRecorder()
			r.Header.Set("Connection", "keep-alive, Upgrade")
			r.Header.Set("Upgrade", "WebSocket")
			r.Header.Set("Sec-WebSocket-Version", "13")
			r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			test.change(r)

			if _, err := Upgrade(recorder, r, testLimit); !errors.Is(err, ErrBadHandshake) {
				t.Errorf("error = %v", err)
			}

			if recorder.Code != test.status {
				t.Errorf("status = %d, want %d", recorder.Code, test.status)
			}
		})
	}
}

// clientFrame is one masked frame, with first as its first byte.
func clientFrame(first byte, payload []byte) []byte {
	mask := [4]byte{1, 2, 3, 4}

	out := []byte{first, 0x80 | byte(len(payload))}
	if len(payload) > maxControl {
		out = binary.BigEndian.AppendUint16([]byte{first, 0x80 | 126}, uint16(len(payload)))
	}

	out = append(out, mask[:]...)

	for i, b := range payload {
		out = append(out, b^mask[i%4])
	}

	return out
}

// rawConn is a connection past its handshake, to send frames by hand.
func rawConn(t *testing.T, server *httptest.Server) (net.Conn, *bufio.Reader) {
	t.Helper()

	conn := dialRaw(t, server)

	ws, _, err := Dial(t.Context(), conn, "panel.test", "/", nil, testLimit)
	if err != nil {
		t.Fatal(err)
	}

	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}

	return conn, ws.reader
}

func readServerFrame(t *testing.T, reader io.Reader) (first byte, payload []byte) {
	t.Helper()

	head := make([]byte, 2)
	if _, err := io.ReadFull(reader, head); err != nil {
		t.Fatal(err)
	}

	if head[1] > maxControl {
		t.Fatalf("the server's frame is masked or long: % x", head)
	}

	payload = make([]byte, head[1])
	if _, err := io.ReadFull(reader, payload); err != nil {
		t.Fatal(err)
	}

	return head[0], payload
}

func TestAMessageInPartsIsPutTogetherAroundAPing(t *testing.T) {
	server, _ := echoServer(t)
	conn, reader := rawConn(t, server)

	for _, part := range [][]byte{
		// "é" is split over the two frames: only the whole must be UTF-8.
		clientFrame(byte(Text), []byte("caf\xC3")),
		clientFrame(0x80|byte(opPing), []byte("still there?")),
		clientFrame(0x80|byte(opContinuation), []byte("\xA9")),
	} {
		if _, err := conn.Write(part); err != nil {
			t.Fatal(err)
		}
	}

	if first, payload := readServerFrame(t, reader); first != 0x80|byte(opPong) || string(payload) != "still there?" {
		t.Errorf("the ping was answered with %#x %q", first, payload)
	}

	if first, payload := readServerFrame(t, reader); first != 0x80|byte(Text) || string(payload) != "café" {
		t.Errorf("the message came back as %#x %q", first, payload)
	}
}

func TestFramesThatBreakTheProtocolCloseTheConnection(t *testing.T) {
	// 2^63 bytes announced: refused before anything is allocated.
	huge := binary.BigEndian.AppendUint64([]byte{0x80 | byte(Binary), 0x80 | 127}, 1<<63)

	for name, test := range map[string]struct {
		frames []byte
		code   int
	}{
		"an unmasked frame":                {[]byte{0x80 | byte(Binary), 1, 'x'}, CloseProtocolError},
		"a reserved bit":                   {clientFrame(0xC0|byte(Binary), nil), CloseProtocolError},
		"an unknown opcode":                {clientFrame(0x83, nil), CloseProtocolError},
		"an unknown control opcode":        {clientFrame(0x8B, nil), CloseProtocolError},
		"a continuation of nothing":        {clientFrame(0x80|byte(opContinuation), nil), CloseProtocolError},
		"a message inside another":         {append(clientFrame(byte(Text), nil), clientFrame(0x80|byte(Text), nil)...), CloseProtocolError},
		"a ping in parts":                  {clientFrame(byte(opPing), nil), CloseProtocolError},
		"a ping that is too long":          {clientFrame(0x80|byte(opPing), make([]byte, maxControl+1)), CloseProtocolError},
		"text that is not UTF-8":           {clientFrame(0x80|byte(Text), []byte{0xFF}), CloseInvalidData},
		"a message over the limit":         {clientFrame(0x80|byte(Binary), make([]byte, testLimit+1)), CloseTooBig},
		"parts that add up over the limit": {append(clientFrame(byte(Binary), make([]byte, testLimit)), clientFrame(0x80, []byte("x"))...), CloseTooBig},
		"a length no machine has":          {huge, CloseTooBig},
		"a close code of one byte":         {clientFrame(0x80|byte(opClose), []byte{3}), CloseProtocolError},
		"a close code never sent":          {clientFrame(0x80|byte(opClose), []byte{0x03, 0xED}), CloseProtocolError},
	} {
		t.Run(name, func(t *testing.T) {
			server, ended := echoServer(t)
			conn, reader := rawConn(t, server)

			if _, err := conn.Write(test.frames); err != nil {
				t.Fatal(err)
			}

			first, payload := readServerFrame(t, reader)
			if first != 0x80|byte(opClose) || len(payload) < 2 || int(binary.BigEndian.Uint16(payload)) != test.code {
				t.Errorf("answered %#x % x, want a close with %d", first, payload, test.code)
			}

			if closed, ok := errors.AsType[*CloseError](<-ended); !ok || closed.Code != test.code {
				t.Errorf("the server ended with %v, want code %d", closed, test.code)
			}
		})
	}
}

func TestACloseIsAnsweredAndReported(t *testing.T) {
	server, ended := echoServer(t)
	conn := dial(t, server, testLimit)

	if err := conn.WriteClose(CloseGoingAway, "tab closed"); err != nil {
		t.Fatal(err)
	}

	if closed, ok := errors.AsType[*CloseError](<-ended); !ok || closed.Code != CloseGoingAway || closed.Reason != "tab closed" {
		t.Errorf("the server saw %v", closed)
	}

	_, _, err := conn.ReadMessage()
	if closed, ok := errors.AsType[*CloseError](err); !ok || closed.Code != CloseGoingAway {
		t.Errorf("the client got %v back", err)
	}

	if err := conn.WriteMessage(Text, []byte("late")); !errors.Is(err, net.ErrClosed) {
		t.Errorf("writing after the close = %v, want net.ErrClosed", err)
	}
}

func TestALongCloseReasonIsCutBetweenCharacters(t *testing.T) {
	server, ended := echoServer(t)
	conn := dial(t, server, testLimit)

	if err := conn.WriteClose(ClosePolicy, strings.Repeat("é", 100)); err != nil {
		t.Fatal(err)
	}

	if closed, ok := errors.AsType[*CloseError](<-ended); !ok || closed.Reason != strings.Repeat("é", 61) {
		t.Errorf("the server saw %v", closed)
	}
}

func TestPongsKeepAQuietConnectionOpenAndSilenceEndsIt(t *testing.T) {
	const wait = 300 * time.Millisecond

	lasted := make(chan time.Duration, 1)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := Upgrade(w, r, testLimit)
		if err != nil {
			t.Error(err)

			return
		}

		conn.ReadTimeout = wait
		started := time.Now()

		go func() {
			for range 6 {
				time.Sleep(wait / 3)

				_ = conn.WritePing()
			}
		}()

		_, _, err = conn.ReadMessage()

		if timeout, ok := errors.AsType[net.Error](err); !ok || !timeout.Timeout() {
			t.Errorf("reading ended with %v, want a timeout", err)
		}

		lasted <- time.Since(started)
	}))
	t.Cleanup(server.Close)

	conn := dial(t, server, testLimit)

	// Reading is what answers the pings.
	go func() { _, _, _ = conn.ReadMessage() }()

	if got := <-lasted; got < 2*wait {
		t.Errorf("the connection ended after %s although it answered pings", got)
	}
}
