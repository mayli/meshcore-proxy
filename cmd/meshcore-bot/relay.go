package main

import (
	"crypto/aes"
	"crypto/hmac"
	"crypto/sha256"
	"log"
	"time"

	"github.com/mayli/meshcore-proxy/internal/protocol"
)

// Predict only our own packet's Observer ID. Mirror the companion's group
// text framing, zero padding and truncated MAC. Never log the channel key.
func replyID(info, cmd []byte, self string) string {
	if len(info) < 50 || len(cmd) < 7 {
		return ""
	}
	key := info[34:50]
	block, err := aes.NewCipher(key)
	if err != nil {
		return ""
	}
	body := append([]byte(self+": "), cmd[7:]...)
	body = body[:min(len(body), 160)]
	data := make([]byte, (5+len(body)+15)/16*16)
	copy(data, cmd[3:7])
	copy(data[5:], body)
	for i := 0; i < len(data); i += aes.BlockSize {
		block.Encrypt(data[i:], data[i:])
	}
	channel := sha256.Sum256(key)
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	payload := append([]byte{channel[0]}, mac.Sum(nil)[:2]...)
	return (protocol.RFPacket{Kind: 5, Payload: append(payload, data...)}).ID()
}

func (s *session) track(id string) {
	if s.expiry != nil {
		s.expiry.Stop()
	}
	s.watch = id
	if id != "" {
		s.expiry = time.AfterFunc(30*time.Second, func() {
			log.Printf("no relay heard locally within 30s hash=%s", id)
		})
	}
}

func (s *session) push(p []byte) {
	if p[0] == 0x83 {
		s.pending = true
	}
	if p[0] != 0x88 || (s.watch == "" && s.adverts == nil) {
		return
	}
	pkt, ok := protocol.ParseRF(p)
	if ok && pkt.Kind == 4 && s.adverts != nil {
		s.remember(pkt.Payload, time.Now())
	}
	if s.watch != "" && ok && pkt.Kind == 5 && pkt.Route <= 1 && pkt.Hops > 0 && pkt.ID() == s.watch {
		if s.expiry.Stop() {
			log.Printf("heard test reply relayed hash=%s hops=%d path=%X", s.watch, pkt.Hops, pkt.Path)
		}
		s.watch = ""
	}
}
