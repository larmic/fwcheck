// Package mqtt publishes messages to an MQTT broker: connect, publish, disconnect. It speaks the
// part of MQTT 3.1.1 that takes (CONNECT with user name and password, PUBLISH with QoS 1 so every
// message is acknowledged, DISCONNECT) and nothing else: no subscriptions, no lasting connection.
// That is all fwcheck needs to report a run, and small enough not to need a library.
package mqtt

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// Message is one message to publish. Retained messages stay on the broker for every later
// subscriber, e.g. Home Assistant after a restart.
type Message struct {
	Topic   string
	Payload []byte
	Retain  bool
}

// Options say where and how to connect.
type Options struct {
	Addr     string      // host:port of the broker
	TLS      *tls.Config // nil for a plain connection
	Username string      // empty for none
	Password string
	ClientID string
	Timeout  time.Duration // for the whole exchange
}

// Packet types of MQTT 3.1.1 (the high nibble of the first byte).
const (
	connect    = 1
	connack    = 2
	publish    = 3
	puback     = 4
	disconnect = 14
)

// maxRemaining is the largest remaining length MQTT can encode.
const maxRemaining = 268_435_455

// connackErrors are the reasons a broker gives for refusing a connection.
var connackErrors = map[byte]string{
	1: "unacceptable protocol version",
	2: "client identifier rejected",
	3: "server unavailable",
	4: "bad user name or password",
	5: "not authorized",
}

// Publish connects, publishes every message with QoS 1, waits for each acknowledgement and
// disconnects. It fails if the broker refuses the connection or does not acknowledge a message.
func Publish(ctx context.Context, opts Options, msgs []Message) (err error) {
	if err := checkStrings(opts, msgs); err != nil {
		return err
	}
	if len(msgs) > 0xffff {
		return fmt.Errorf("%d messages are more than one session can publish", len(msgs))
	}
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	var conn net.Conn
	if opts.TLS != nil {
		d := tls.Dialer{Config: opts.TLS}
		conn, err = d.DialContext(ctx, "tcp", opts.Addr)
	} else {
		var d net.Dialer
		conn, err = d.DialContext(ctx, "tcp", opts.Addr)
	}
	if err != nil {
		return fmt.Errorf("connect to %s: %w", opts.Addr, err)
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return fmt.Errorf("set deadline: %w", err)
		}
	}
	return session(conn, opts, msgs)
}

func session(conn io.ReadWriter, opts Options, msgs []Message) error {
	r := bufio.NewReader(conn)
	if err := write(conn, connect<<4, connectPacket(opts)); err != nil {
		return fmt.Errorf("send CONNECT: %w", err)
	}
	typ, body, err := read(r)
	if err != nil {
		return fmt.Errorf("read CONNACK: %w", err)
	}
	if typ != connack || len(body) != 2 {
		return fmt.Errorf("expected CONNACK, got packet type %d", typ)
	}
	if code := body[1]; code != 0 {
		reason, ok := connackErrors[code]
		if !ok {
			reason = fmt.Sprintf("code %d", code)
		}
		return fmt.Errorf("broker refused the connection: %s", reason)
	}

	var id uint16
	for _, m := range msgs {
		id++                             // packet identifiers are 1..65535; Publish allows no more messages
		flags := byte(publish<<4 | 1<<1) // QoS 1
		if m.Retain {
			flags |= 1
		}
		var body []byte
		body = appendString(body, m.Topic)
		body = binary.BigEndian.AppendUint16(body, id)
		body = append(body, m.Payload...)
		if err := write(conn, flags, body); err != nil {
			return fmt.Errorf("publish %s: %w", m.Topic, err)
		}
		if err := waitAck(r, id); err != nil {
			return fmt.Errorf("publish %s: %w", m.Topic, err)
		}
	}
	if err := write(conn, disconnect<<4, nil); err != nil {
		return fmt.Errorf("send DISCONNECT: %w", err)
	}
	return nil
}

// waitAck reads until the PUBACK for id; other packets a broker may send are skipped.
func waitAck(r *bufio.Reader, id uint16) error {
	for {
		typ, body, err := read(r)
		if err != nil {
			return fmt.Errorf("read PUBACK: %w", err)
		}
		if typ == puback && len(body) == 2 && binary.BigEndian.Uint16(body) == id {
			return nil
		}
	}
}

func connectPacket(opts Options) []byte {
	var b []byte
	b = appendString(b, "MQTT")
	b = append(b, 4)      // protocol level of MQTT 3.1.1
	flags := byte(1 << 1) // clean session: nothing to keep between runs
	if opts.Username != "" {
		flags |= 1 << 7
		if opts.Password != "" {
			flags |= 1 << 6
		}
	}
	b = append(b, flags)
	b = binary.BigEndian.AppendUint16(b, 60) // keep alive in seconds; the session is much shorter
	b = appendString(b, opts.ClientID)
	if opts.Username != "" {
		b = appendString(b, opts.Username)
		if opts.Password != "" {
			b = appendString(b, opts.Password)
		}
	}
	return b
}

// write sends one packet: the first byte, the remaining length and the body.
func write(w io.Writer, first byte, body []byte) error {
	if len(body) > maxRemaining {
		return fmt.Errorf("packet of %d bytes is too large for MQTT", len(body))
	}
	packet := append([]byte{first}, remainingLength(len(body))...)
	_, err := w.Write(append(packet, body...))
	return err
}

// read reads one packet and returns its type and body.
func read(r *bufio.Reader) (byte, []byte, error) {
	first, err := r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	n, err := binary.ReadUvarint(r)
	if err != nil {
		return 0, nil, fmt.Errorf("remaining length: %w", err)
	}
	if n > maxRemaining {
		return 0, nil, errors.New("malformed remaining length")
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, err
	}
	return first >> 4, body, nil
}

// remainingLength encodes n as MQTT's variable length integer: 7 bits per byte, low first, the
// high bit saying another byte follows. That is the unsigned varint of encoding/binary.
func remainingLength(n int) []byte {
	return binary.AppendUvarint(nil, uint64(max(n, 0)))
}

// maxString is the longest string MQTT can encode: its length is two bytes.
const maxString = 0xffff

// appendString appends s with its two byte length; checkStrings makes sure it fits.
func appendString(b []byte, s string) []byte {
	n := min(len(s), maxString)
	b = append(b, byte(n>>8), byte(n&0xff))
	return append(b, s[:n]...)
}

// checkStrings fails for a string MQTT cannot encode, before anything is sent.
func checkStrings(opts Options, msgs []Message) error {
	for name, s := range map[string]string{"client ID": opts.ClientID, "user name": opts.Username, "password": opts.Password} {
		if len(s) > maxString {
			return fmt.Errorf("%s is longer than %d bytes", name, maxString)
		}
	}
	for _, m := range msgs {
		if m.Topic == "" || len(m.Topic) > maxString {
			return fmt.Errorf("topic %q is empty or longer than %d bytes", m.Topic, maxString)
		}
	}
	return nil
}
