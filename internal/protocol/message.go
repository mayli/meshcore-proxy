package protocol

import (
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

type Message struct {
	Direct           bool
	Slot, Type, Path byte
	Sender, Text     string
	Time             time.Time
	SNR              *float64
}

// Decode legacy and V3 text frames. Channel senders are display names,
// whereas direct messages carry a six-byte public key prefix.
func Decode(p []byte) (Message, bool) {
	var m Message
	if len(p) < 8 {
		return m, false
	}
	code := p[0]
	p = p[1:]
	switch code {
	case 7, 8:
	case 0x10, 0x11:
		snr := float64(int8(p[0])) / 4
		m.SNR = &snr
		p = p[3:]
	default:
		return m, false
	}
	m.Direct = code == 7 || code == 0x10
	if m.Direct {
		if len(p) < 12 {
			return m, false
		}
		m.Sender = fmt.Sprintf("%x", p[:6])
		p = p[6:]
	} else {
		if len(p) < 7 {
			return m, false
		}
		m.Slot = p[0]
		p = p[1:]
	}
	m.Path, m.Type = p[0], p[1]
	m.Time = time.Unix(int64(binary.LittleEndian.Uint32(p[2:6])), 0).UTC()
	p = p[6:]
	if m.Direct && m.Type == 2 {
		if len(p) < 4 {
			return m, false
		}
		p = p[4:] // signed message prefix
	}
	m.Text = strings.TrimRight(string(p), "\x00")
	if !m.Direct {
		if name, body, ok := strings.Cut(m.Text, ": "); ok {
			m.Sender, m.Text = name, body
		}
	}
	return m, true
}

func (m Message) Route() string {
	if m.Path == 0xff {
		return "direct"
	}
	hops := m.Path & 63
	if hops == 1 {
		return "1 hop"
	}
	return fmt.Sprintf("%d hops", hops)
}

func (m Message) Signal() string {
	path := m.Route()
	if m.SNR != nil {
		return fmt.Sprintf("SNR %.2fdB, %s", *m.SNR, path)
	}
	return path
}

func ChannelText(slot byte, text string, now time.Time) []byte {
	p := binary.LittleEndian.AppendUint32([]byte{3, 0, slot}, uint32(now.Unix()))
	return append(p, text...)
}
