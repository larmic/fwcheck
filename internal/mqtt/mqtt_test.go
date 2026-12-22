package mqtt

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// received is what the fake broker saw in one session.
type received struct {
	connect  []byte
	publish  [][2]any // topic, retain
	payloads []string
	closed   bool // the client sent DISCONNECT
}

// broker is a fake MQTT broker on a local port. connackCode is what it answers to CONNECT;
// ackPublish false makes it never acknowledge a message.
func broker(t *testing.T, connackCode byte, ackPublish bool, tlsConfig *tls.Config) (string, chan received) {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if tlsConfig != nil {
		ln = tls.NewListener(ln, tlsConfig)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got := make(chan received, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		var rec received
		defer func() { got <- rec }()
		r := bufio.NewReader(conn)
		for {
			typ, body, err := read(r)
			if err != nil {
				return
			}
			switch typ {
			case connect:
				rec.connect = body
				_ = write(conn, connack<<4, []byte{0, connackCode})
				if connackCode != 0 {
					return
				}
			case publish:
				n := int(binary.BigEndian.Uint16(body))
				topic := string(body[2 : 2+n])
				id := body[2+n : 4+n]
				rec.publish = append(rec.publish, [2]any{topic, false})
				rec.payloads = append(rec.payloads, string(body[4+n:]))
				if ackPublish {
					_ = write(conn, 0xd0, nil) // a PINGRESP the client must skip
					_ = write(conn, puback<<4, id)
				}
			case disconnect:
				rec.closed = true
				return
			}
		}
	}()
	return ln.Addr().String(), got
}

func TestPublish(t *testing.T) {
	addr, got := broker(t, 0, true, nil)
	err := Publish(context.Background(), Options{Addr: addr, Username: "fwcheck", Password: "secret", ClientID: "fwcheck-test", Timeout: 2 * time.Second},
		[]Message{{Topic: "fwcheck/state", Payload: []byte(`{"failed":0}`), Retain: true}, {Topic: "a/b", Payload: []byte(strings.Repeat("x", 300))}})
	if err != nil {
		t.Fatal(err)
	}
	rec := <-got
	if !rec.closed {
		t.Error("no DISCONNECT")
	}
	// protocol MQTT level 4, flags user name + password + clean session, keep alive 60, client ID, user, password
	want := "\x00\x04MQTT\x04\xc2\x00\x3c\x00\x0cfwcheck-test\x00\x07fwcheck\x00\x06secret"
	if string(rec.connect) != want {
		t.Errorf("CONNECT = %q, want %q", rec.connect, want)
	}
	if len(rec.payloads) != 2 || rec.payloads[0] != `{"failed":0}` || len(rec.payloads[1]) != 300 || rec.publish[1][0] != "a/b" {
		t.Errorf("published %v %v", rec.publish, rec.payloads)
	}
}

func TestPublishFlags(t *testing.T) {
	// a PUBLISH with QoS 1, retained or not, and a body longer than 127 bytes (two length bytes)
	var b strings.Builder
	if err := write(&b, publish<<4|1<<1|1, make([]byte, 200)); err != nil {
		t.Fatal(err)
	}
	if got := []byte(b.String())[:3]; got[0] != 0x33 || got[1] != 0xc8 || got[2] != 0x01 {
		t.Errorf("header = % x, want 33 c8 01", got)
	}
	opts := Options{ClientID: "c"}
	if got := connectPacket(opts); got[7] != 0x02 {
		t.Errorf("flags without user = %#x, want only clean session", got[7])
	}
	opts.Username = "u"
	if got := connectPacket(opts); got[7] != 0x82 {
		t.Errorf("flags with user, without password = %#x", got[7])
	}
}

func TestPublishErrors(t *testing.T) {
	msg := []Message{{Topic: "fwcheck/state", Payload: []byte("{}")}}
	tests := []struct {
		name    string
		code    byte
		ack     bool
		addr    string
		msgs    []Message
		opts    Options
		wantErr string
	}{
		{name: "bad password", code: 4, ack: true, msgs: msg, wantErr: "broker refused the connection: bad user name or password"},
		{name: "unknown refusal", code: 9, ack: true, msgs: msg, wantErr: "broker refused the connection: code 9"},
		{name: "no acknowledgement", ack: false, msgs: msg, wantErr: "publish fwcheck/state: read PUBACK"},
		{name: "nobody listens", addr: "127.0.0.1:1", msgs: msg, wantErr: "connect to 127.0.0.1:1"},
		{name: "empty topic", msgs: []Message{{}}, wantErr: `topic "" is empty`},
		{name: "user name too long", msgs: msg, opts: Options{Username: strings.Repeat("u", maxString+1)}, wantErr: "user name is longer than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr, _ := broker(t, tt.code, tt.ack, nil)
			if tt.addr != "" {
				addr = tt.addr
			}
			opts := tt.opts
			opts.Addr, opts.ClientID, opts.Timeout = addr, "c", 500*time.Millisecond
			err := Publish(context.Background(), opts, tt.msgs)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestPublishTLS(t *testing.T) {
	ts := httptest.NewUnstartedServer(nil) // only for its test certificate
	ts.StartTLS()
	cert := ts.TLS.Certificates[0]
	ts.Close()
	addr, got := broker(t, 0, true, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})

	pool := x509.NewCertPool()
	pool.AddCert(cert.Leaf)
	err := Publish(context.Background(), Options{
		Addr: addr, ClientID: "c", Timeout: 2 * time.Second,
		TLS: &tls.Config{RootCAs: pool, ServerName: "example.com", MinVersion: tls.VersionTLS12},
	}, []Message{{Topic: "t", Payload: []byte("p")}})
	if err != nil {
		t.Fatal(err)
	}
	if rec := <-got; len(rec.payloads) != 1 {
		t.Errorf("published %v", rec.payloads)
	}

	addr, _ = broker(t, 0, true, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	err = Publish(context.Background(), Options{Addr: addr, ClientID: "c", Timeout: time.Second, TLS: &tls.Config{MinVersion: tls.VersionTLS12}},
		[]Message{{Topic: "t"}})
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("an untrusted certificate must fail: %v", err)
	}
}
