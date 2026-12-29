package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/mayli/meshcore-proxy/internal/protocol"
)

func (r *radio) status(state string, stats map[string]int64) []byte {
	data := map[string]any{
		"timestamp": time.Now().UTC().Format(time.RFC3339Nano), "status": state,
		"origin": r.name, "origin_id": r.id, "model": r.model, "firmware_version": r.firmware,
		"radio": r.settings, "client_version": agent, "source": "meshcore-observer",
	}
	if state == "online" && len(stats) > 0 {
		data["stats"] = stats
	}
	p, _ := json.Marshal(data)
	return p
}

// Only raw RF logs go to the broker. Never forward companion responses or
// decoded messages. Transport routes have two additional 16-bit codes.
func (r *radio) packet(c capture) []byte {
	p := c.frame
	pkt, ok := protocol.ParseRF(p)
	if !ok {
		return nil
	}
	raw := p[3:]
	at := c.at.UTC()
	data := map[string]string{
		"origin": r.name, "origin_id": r.id, "timestamp": at.Format(time.RFC3339Nano),
		"date": at.Format("2/1/2006"), "time": at.Format("15:04:05"), "type": "PACKET", "direction": "rx",
		"len": strconv.Itoa(len(raw)), "packet_type": strconv.Itoa(int(pkt.Kind)), "payload_len": strconv.Itoa(len(pkt.Payload)),
		"route": "F", "raw": fmt.Sprintf("%X", raw), "hash": pkt.ID(),
		"SNR": strconv.FormatFloat(float64(int8(p[1]))/4, 'f', -1, 64), "RSSI": strconv.Itoa(int(int8(p[2]))),
	}
	if pkt.Route >= 2 {
		data["route"] = "D"
		data["path"] = fmt.Sprintf("%X", pkt.Path)
	}
	out, _ := json.Marshal(data)
	return out
}
