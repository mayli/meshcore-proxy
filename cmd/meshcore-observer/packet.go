package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

func (r *radio) status(state string) []byte {
	p, _ := json.Marshal(map[string]string{
		"timestamp": time.Now().UTC().Format(time.RFC3339Nano), "status": state,
		"origin": r.name, "origin_id": r.id, "model": r.model, "firmware_version": r.firmware,
		"radio": r.settings, "client_version": agent, "source": "meshcore-observer",
	})
	return p
}

// Only raw RF logs go to the broker. Never forward companion responses or
// decoded messages. Transport routes have two additional 16-bit codes.
func (r *radio) packet(c capture) []byte {
	p := c.frame
	if len(p) < 5 || p[0] != 0x88 {
		return nil
	}
	raw := p[3:]
	kind, route := (raw[0]>>2)&15, raw[0]&3
	i := 1
	if route == 0 || route == 3 {
		i += 4
	}
	if i >= len(raw) {
		return nil
	}
	hops, width := int(raw[i]&63), int(raw[i]>>6)+1
	i++
	end := i + hops*width
	if width > 3 || end > len(raw) {
		return nil
	}
	payload := raw[end:]
	h := sha256.New()
	h.Write([]byte{kind})
	if kind == 9 {
		h.Write([]byte{byte(hops), 0})
	}
	h.Write(payload)
	at := c.at.UTC()
	data := map[string]string{
		"origin": r.name, "origin_id": r.id, "timestamp": at.Format(time.RFC3339Nano),
		"date": at.Format("2/1/2006"), "time": at.Format("15:04:05"), "type": "PACKET", "direction": "rx",
		"len": strconv.Itoa(len(raw)), "packet_type": strconv.Itoa(int(kind)), "payload_len": strconv.Itoa(len(payload)),
		"route": "F", "raw": fmt.Sprintf("%X", raw), "hash": fmt.Sprintf("%X", h.Sum(nil)[:8]),
		"SNR": strconv.FormatFloat(float64(int8(p[1]))/4, 'f', -1, 64), "RSSI": strconv.Itoa(int(int8(p[2]))),
	}
	if route >= 2 {
		data["route"] = "D"
		data["path"] = fmt.Sprintf("%X", raw[i:end])
	}
	out, _ := json.Marshal(data)
	return out
}
