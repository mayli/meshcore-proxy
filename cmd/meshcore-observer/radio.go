package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	"github.com/mayli/meshcore-proxy/internal/protocol"
)

const agent = "mayli/meshcore-proxy:observer-1"

type capture struct {
	frame []byte
	at    time.Time
}

type radio struct {
	protocolVersion byte
	net.Conn
	replies                             chan []byte
	packets                             chan capture
	done                                chan struct{}
	key                                 ed25519.PublicKey
	id, name, model, firmware, settings string
}

func newRadio(c net.Conn) *radio {
	r := &radio{Conn: c, replies: make(chan []byte, 1), packets: make(chan capture, 256), done: make(chan struct{})}
	go r.read()
	return r
}

// Never let an MQTT outage stall the mux or a pending signing command.
func (r *radio) read() {
	defer close(r.done)
	var dropped int
	for {
		p, err := protocol.ReadFrame(r.Conn, '>')
		if err != nil {
			return
		}
		switch {
		case p[0] == 0x88:
			select {
			case r.packets <- capture{p, time.Now().UTC()}:
			default:
				dropped++
				if dropped%256 == 1 {
					log.Printf("packet queue full, dropped %d", dropped)
				}
			}
		case p[0] < 0x80:
			select {
			case r.replies <- p:
			default:
				return
			}
		}
	}
}

func (r *radio) request(cmd []byte, want byte, size int) ([]byte, error) {
	if err := protocol.WriteFrame(r.Conn, '<', cmd); err != nil {
		return nil, err
	}
	select {
	case p := <-r.replies:
		if p[0] != want || len(p) < size {
			return nil, fmt.Errorf("command %02x: unexpected reply %02x (%d bytes)", cmd[0], p[0], len(p))
		}
		return p, nil
	case <-r.done:
		return nil, net.ErrClosed
	case <-time.After(30 * time.Second):
		return nil, fmt.Errorf("command %02x timed out", cmd[0])
	}
}

func field(b []byte) string {
	s, _, _ := strings.Cut(string(b), "\x00")
	return strings.TrimSpace(s)
}

func (r *radio) identify(name string) error {
	d, err := r.request([]byte{0x16, 3}, 0x0d, 2)
	if err != nil {
		return err
	}
	r.protocolVersion = d[1]
	if len(d) >= 80 {
		r.model, r.firmware = field(d[20:60]), field(d[60:80])
	}
	p, err := r.request(append([]byte{1, 0, 0, 0, 0, 0, 0, 0}, "meshcore-observer"...), 5, 58)
	if err != nil {
		return err
	}
	r.key = ed25519.PublicKey(p[4:36])
	r.id = fmt.Sprintf("%X", []byte(r.key))
	r.name = name
	if name == "" {
		r.name = field(p[58:])
	}
	r.settings = fmt.Sprintf("%.3f,%.1f,%d,%d", float64(binary.LittleEndian.Uint32(p[48:]))/1000, float64(binary.LittleEndian.Uint32(p[52:]))/1000, p[56], p[57])
	return nil
}

// LetsMesh uses two base64url segments followed by a hex signature.
// Only the companion holds the private key.
func (r *radio) token(audience string, now time.Time) (string, error) {
	claims, _ := json.Marshal(map[string]any{"publicKey": r.id, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "aud": audience, "client": agent})
	enc := base64.RawURLEncoding.EncodeToString
	input := enc([]byte(`{"alg":"Ed25519","typ":"JWT"}`)) + "." + enc(claims)
	start, err := r.request([]byte{0x21}, 0x13, 6)
	if err != nil {
		return "", err
	}
	if uint32(len(input)) > binary.LittleEndian.Uint32(start[2:]) {
		return "", fmt.Errorf("radio signing buffer too small")
	}
	for rest := input; len(rest) > 0; {
		n := min(128, len(rest))
		if _, err := r.request(append([]byte{0x22}, rest[:n]...), 0, 1); err != nil {
			return "", err
		}
		rest = rest[n:]
	}
	reply, err := r.request([]byte{0x23}, 0x14, 65)
	if err != nil {
		return "", err
	}
	if !ed25519.Verify(r.key, []byte(input), reply[1:]) {
		return "", fmt.Errorf("invalid radio signature")
	}
	return input + "." + hex.EncodeToString(reply[1:]), nil
}
