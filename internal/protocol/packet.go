package protocol

import (
	"crypto/sha256"
	"fmt"
)

// RFPacket describes a LOG_RX_DATA frame. Only TRACE includes the hop
// count in its ID, so a relayed group message keeps the same ID.
type RFPacket struct {
	Kind, Route, Hops byte
	Path, Payload     []byte
}

func ParseRF(p []byte) (RFPacket, bool) {
	var pkt RFPacket
	if len(p) < 5 || p[0] != 0x88 {
		return pkt, false
	}
	pkt.Kind, pkt.Route = (p[3]>>2)&15, p[3]&3
	i := 4
	if pkt.Route == 0 || pkt.Route == 3 {
		i += 4
	}
	if i >= len(p) {
		return pkt, false
	}
	pkt.Hops = p[i] & 63
	width := int(p[i]>>6) + 1
	i++
	end := i + int(pkt.Hops)*width
	if width > 3 || end > len(p) {
		return pkt, false
	}
	pkt.Path, pkt.Payload = p[i:end], p[end:]
	return pkt, true
}

func (pkt RFPacket) ID() string {
	h := sha256.New()
	h.Write([]byte{pkt.Kind})
	if pkt.Kind == 9 {
		h.Write([]byte{pkt.Hops, 0})
	}
	h.Write(pkt.Payload)
	return fmt.Sprintf("%X", h.Sum(nil)[:8])
}
