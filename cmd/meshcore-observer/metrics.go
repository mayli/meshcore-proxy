package main

import (
	"encoding/binary"
	"log"
)

// The LetsMesh status schema uses cumulative device counters. Read a fresh
// snapshot so an unavailable group never reappears as stale or zero data.
func (r *radio) metrics() map[string]int64 {
	if r.protocolVersion < 8 {
		return nil // GET_STATS was introduced in companion protocol v8
	}
	stats := make(map[string]int64, 8)
	le := binary.LittleEndian
	for group, size := range []int{11, 14, 30} {
		p, err := r.request([]byte{0x38, byte(group)}, 0x18, size)
		if err != nil {
			log.Printf("metrics group %d unavailable: %v", group, err)
			continue
		}
		if p[1] != byte(group) {
			log.Printf("metrics group %d: received group %d", group, p[1])
			continue
		}
		switch group {
		case 0: // core
			stats["battery_mv"] = int64(le.Uint16(p[2:]))
			stats["uptime_secs"] = int64(le.Uint32(p[4:]))
			stats["debug_flags"] = int64(le.Uint16(p[8:]))
			stats["queue_len"] = int64(p[10])
		case 1: // radio
			stats["noise_floor"] = int64(int16(le.Uint16(p[2:])))
			stats["tx_air_secs"] = int64(le.Uint32(p[6:]))
			stats["rx_air_secs"] = int64(le.Uint32(p[10:]))
		case 2: // packets
			stats["recv_errors"] = int64(le.Uint32(p[26:]))
		}
	}
	return stats
}
