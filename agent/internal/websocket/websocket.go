// Package websocket speaks the server side of RFC 6455, as far as the web
// terminal needs it: no extensions, no subprotocols, whole messages up to a
// limit, and pings answered while reading. rayxod runs as root, so it takes
// no WebSocket library for this; the client side here only serves the tests.
package websocket

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1" // RFC 6455 defines the handshake with SHA-1.
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Opcode is what a frame carries.
type Opcode byte

// The opcodes of RFC 6455.
const (
	opContinuation Opcode = 0x0
	Text           Opcode = 0x1
	Binary         Opcode = 0x2
	opClose        Opcode = 0x8
	opPing         Opcode = 0x9
	opPong         Opcode = 0xA
)

// The close codes the terminal uses or understands.
const (
	CloseNormal        = 1000
	CloseGoingAway     = 1001
	CloseProtocolError = 1002
	CloseUnsupported   = 1003
	closeNoStatus      = 1005
	CloseInvalidData   = 1007
	ClosePolicy        = 1008
	CloseTooBig        = 1009
	CloseInternal      = 1011
)

const (
	acceptGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

	// maxControl is the largest payload of a control frame.
	maxControl = 125
)

// ErrBadHandshake means the request is not a WebSocket handshake; Upgrade
// has answered it already.
var ErrBadHandshake = errors.New("not a WebSocket handshake")

// CloseError is why the connection closed: what the peer said in its close
// frame, or what this side closed it for.
type CloseError struct {
	Code   int
	Reason string
}

func (e *CloseError) Error() string {
	if e.Reason == "" {
		return fmt.Sprintf("websocket closed (%d)", e.Code)
	}

	return fmt.Sprintf("websocket closed (%d: %s)", e.Code, e.Reason)
}

// Conn is one WebSocket connection. ReadMessage must be called from one
// goroutine at a time; the write methods may be called from any.
type Conn struct {
	conn   net.Conn
	reader *bufio.Reader
	// client masks what it sends and takes unmasked frames; the server the
	// other way round.
	client     bool
	maxMessage int

	// ReadTimeout, when set, is how long reading waits for the next frame;
	// a pong counts too, so pings keep a quiet connection open.
	ReadTimeout time.Duration
	// WriteTimeout, when set, is how long one frame may take to go out.
	WriteTimeout time.Duration

	writeMu   sync.Mutex
	closeSent bool
}

// Upgrade answers r's WebSocket handshake and takes over its connection.
// Messages from the peer larger than maxMessage close the connection. On an
// error it has answered the request itself.
func Upgrade(w http.ResponseWriter, r *http.Request, maxMessage int) (*Conn, error) {
	fail := func(status int, message string) (*Conn, error) {
		http.Error(w, message, status)

		return nil, fmt.Errorf("%w: %s", ErrBadHandshake, message)
	}

	if r.Method != http.MethodGet {
		return fail(http.StatusMethodNotAllowed, "the WebSocket handshake is a GET")
	}

	if !hasToken(r.Header, "Connection", "upgrade") || !hasToken(r.Header, "Upgrade", "websocket") {
		return fail(http.StatusBadRequest, "this address only speaks WebSocket")
	}

	if r.Header.Get("Sec-WebSocket-Version") != "13" {
		w.Header().Set("Sec-WebSocket-Version", "13")

		return fail(http.StatusUpgradeRequired, "WebSocket version 13 is needed")
	}

	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if nonce, err := base64.StdEncoding.DecodeString(key); err != nil || len(nonce) != 16 {
		return fail(http.StatusBadRequest, "the WebSocket key is not valid")
	}

	hijacker, ok := w.(http.Hijacker)
	if !ok {
		return fail(http.StatusInternalServerError, "this connection cannot be taken over")
	}

	conn, buffered, err := hijacker.Hijack()
	if err != nil {
		return nil, fmt.Errorf("take over the connection: %w", err)
	}

	// The HTTP server's deadlines were for the handshake.
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()

		return nil, fmt.Errorf("take over the connection: %w", err)
	}

	response := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + acceptKey(key) + "\r\n\r\n"

	if _, err := conn.Write([]byte(response)); err != nil {
		_ = conn.Close()

		return nil, fmt.Errorf("answer the handshake: %w", err)
	}

	return &Conn{conn: conn, reader: buffered.Reader, maxMessage: maxMessage}, nil
}

// Dial makes the client's side of the handshake over conn, for the tests:
// path on host, with the extra headers. The response is returned as well,
// also with an error when the server did not upgrade.
func Dial(ctx context.Context, conn net.Conn, host, path string, header http.Header, maxMessage int) (*Conn, *http.Response, error) {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)

		defer func() { _ = conn.SetDeadline(time.Time{}) }()
	}

	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}

	key := base64.StdEncoding.EncodeToString(nonce)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+path, nil)
	if err != nil {
		return nil, nil, err
	}

	for name, values := range header {
		request.Header[name] = values
	}

	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Sec-WebSocket-Version", "13")
	request.Header.Set("Sec-WebSocket-Key", key)

	if err := request.Write(conn); err != nil {
		return nil, nil, fmt.Errorf("send the handshake: %w", err)
	}

	reader := bufio.NewReader(conn)

	response, err := http.ReadResponse(reader, request)
	if err != nil {
		return nil, nil, fmt.Errorf("read the handshake: %w", err)
	}

	if response.StatusCode != http.StatusSwitchingProtocols {
		return nil, response, fmt.Errorf("%w: answered %s", ErrBadHandshake, response.Status)
	}

	if response.Header.Get("Sec-WebSocket-Accept") != acceptKey(key) {
		return nil, response, fmt.Errorf("%w: wrong Sec-WebSocket-Accept", ErrBadHandshake)
	}

	return &Conn{conn: conn, reader: reader, client: true, maxMessage: maxMessage}, response, nil
}

func acceptKey(key string) string {
	sum := sha1.Sum([]byte(key + acceptGUID))

	return base64.StdEncoding.EncodeToString(sum[:])
}

// hasToken reports whether one of the comma-separated values of header name
// is token, whatever its case.
func hasToken(header http.Header, name, token string) bool {
	for _, value := range header.Values(name) {
		for part := range strings.SplitSeq(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}

	return false
}

type frame struct {
	final   bool
	op      Opcode
	payload []byte
}

// ReadMessage returns the next message: Text or Binary with its whole
// payload. Pings are answered and pongs dropped on the way. Once the peer
// closes, or breaks the protocol, it returns a *CloseError and the
// connection is closed; other errors are the connection's own.
func (c *Conn) ReadMessage() (Opcode, []byte, error) {
	var (
		op      Opcode
		message []byte
		started bool
	)

	for {
		f, err := c.readFrame(len(message))
		if err != nil {
			return 0, nil, c.failed(err)
		}

		switch f.op {
		case opPing:
			if err := c.write(opPong, f.payload); err != nil {
				return 0, nil, c.failed(err)
			}

			continue
		case opPong:
			continue
		case opClose:
			return 0, nil, c.answerClose(f.payload)
		case opContinuation:
			if !started {
				return 0, nil, c.failed(protocolError("a continuation without a message"))
			}
		case Text, Binary:
			if started {
				return 0, nil, c.failed(protocolError("a new message inside another"))
			}

			op, started = f.op, true
		default:
			return 0, nil, c.failed(protocolError("an unknown opcode"))
		}

		message = append(message, f.payload...)

		if !f.final {
			continue
		}

		if op == Text && !utf8.Valid(message) {
			return 0, nil, c.failed(&CloseError{Code: CloseInvalidData, Reason: "text that is not UTF-8"})
		}

		return op, message, nil
	}
}

// readFrame reads one frame. sofar is what the current message holds
// already, for its limit.
func (c *Conn) readFrame(sofar int) (frame, error) {
	if c.ReadTimeout > 0 {
		if err := c.conn.SetReadDeadline(time.Now().Add(c.ReadTimeout)); err != nil {
			return frame{}, err
		}
	}

	var head [8]byte
	if _, err := io.ReadFull(c.reader, head[:2]); err != nil {
		return frame{}, err
	}

	if head[0]&0x70 != 0 {
		return frame{}, protocolError("reserved bits without an extension")
	}

	f := frame{final: head[0]&0x80 != 0, op: Opcode(head[0] & 0x0F)}
	masked := head[1]&0x80 != 0
	length := uint64(head[1] & 0x7F)

	if masked == c.client {
		return frame{}, protocolError("the client masks its frames, the server does not")
	}

	if f.op >= opClose && (!f.final || length > maxControl) {
		return frame{}, protocolError("a control frame in parts or too long")
	}

	switch length {
	case 126:
		if _, err := io.ReadFull(c.reader, head[:2]); err != nil {
			return frame{}, err
		}

		length = uint64(binary.BigEndian.Uint16(head[:2]))
	case 127:
		if _, err := io.ReadFull(c.reader, head[:8]); err != nil {
			return frame{}, err
		}

		length = binary.BigEndian.Uint64(head[:8])
	}

	// Checked before anything is allocated for it.
	if f.op < opClose && length > uint64(max(0, c.maxMessage-sofar)) {
		return frame{}, &CloseError{Code: CloseTooBig, Reason: "the message is too big"}
	}

	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(c.reader, mask[:]); err != nil {
			return frame{}, err
		}
	}

	f.payload = make([]byte, length)
	if _, err := io.ReadFull(c.reader, f.payload); err != nil {
		return frame{}, err
	}

	if masked {
		for i := range f.payload {
			f.payload[i] ^= mask[i%4]
		}
	}

	return f, nil
}

func protocolError(reason string) *CloseError {
	return &CloseError{Code: CloseProtocolError, Reason: reason}
}

// failed closes the connection for err; a *CloseError is sent to the peer
// first.
func (c *Conn) failed(err error) error {
	if closed, ok := errors.AsType[*CloseError](err); ok {
		_ = c.WriteClose(closed.Code, closed.Reason)
	}

	_ = c.conn.Close()

	return err
}

// answerClose answers the peer's close frame with the same code and closes
// the connection.
func (c *Conn) answerClose(payload []byte) error {
	if len(payload) == 0 {
		_ = c.WriteClose(CloseNormal, "")
		_ = c.conn.Close()

		return &CloseError{Code: closeNoStatus}
	}

	if len(payload) == 1 {
		return c.failed(protocolError("a close code of one byte"))
	}

	closed := &CloseError{Code: int(binary.BigEndian.Uint16(payload)), Reason: string(payload[2:])}

	if !validCloseCode(closed.Code) || !utf8.ValidString(closed.Reason) {
		return c.failed(protocolError("a close code or reason that may not be sent"))
	}

	_ = c.WriteClose(closed.Code, "")
	_ = c.conn.Close()

	return closed
}

func validCloseCode(code int) bool {
	switch {
	case code >= 3000 && code <= 4999:
		return true
	case code >= 1000 && code <= 1003, code >= 1007 && code <= 1011:
		return true
	default:
		return false
	}
}

// WriteMessage sends data as one message, Text or Binary.
func (c *Conn) WriteMessage(op Opcode, data []byte) error {
	return c.write(op, data)
}

// WritePing asks the peer for a pong, which resets ReadTimeout.
func (c *Conn) WritePing() error {
	return c.write(opPing, nil)
}

// WriteClose tells the peer why this side closes, with a reason cut to what
// a close frame holds. Only the first close goes out, and nothing after it;
// Close still has to be called.
func (c *Conn) WriteClose(code int, reason string) error {
	for len(reason) > maxControl-2 {
		_, size := utf8.DecodeLastRuneInString(reason)
		reason = reason[:len(reason)-size]
	}

	payload := binary.BigEndian.AppendUint16(make([]byte, 0, 2+len(reason)), uint16(code))

	return c.write(opClose, append(payload, reason...))
}

// Close closes the connection without a close frame.
func (c *Conn) Close() error {
	return c.conn.Close()
}

// maxHeader is the length of the longest frame header: two bytes, eight of
// the payload's length and four of the mask.
const maxHeader = 14

func (c *Conn) write(op Opcode, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if c.closeSent {
		return net.ErrClosed
	}

	c.closeSent = op == opClose

	buffer := make([]byte, 0, maxHeader)
	buffer = append(buffer, 0x80|byte(op))

	var maskBit byte
	if c.client {
		maskBit = 0x80
	}

	switch length := len(payload); {
	case length <= maxControl:
		buffer = append(buffer, maskBit|byte(length))
	case length <= 0xFFFF:
		buffer = append(buffer, maskBit|126)
		buffer = binary.BigEndian.AppendUint16(buffer, uint16(length))
	default:
		buffer = append(buffer, maskBit|127)
		buffer = binary.BigEndian.AppendUint64(buffer, uint64(length))
	}

	if c.client {
		var mask [4]byte
		if _, err := rand.Read(mask[:]); err != nil {
			return err
		}

		buffer = append(buffer, mask[:]...)

		for i, b := range payload {
			buffer = append(buffer, b^mask[i%4])
		}
	} else {
		buffer = append(buffer, payload...)
	}

	if c.WriteTimeout > 0 {
		if err := c.conn.SetWriteDeadline(time.Now().Add(c.WriteTimeout)); err != nil {
			return err
		}
	}

	_, err := c.conn.Write(buffer)

	return err
}
