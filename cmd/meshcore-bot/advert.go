package main

import (
	"crypto/ed25519"
	"encoding/binary"
	"math"
	"strings"
	"time"
)

// Keep only the rendered distance, never the advertised coordinates.
type advert struct {
	name, distance string
	at             time.Time
}

const maxAdverts = 2048

// MeshCore signs the public key, timestamp and application data together.
// Raw RF pushes arrive before the companion validates the signature.
func (b *bot) remember(p []byte, now time.Time) {
	if len(p) < 101 || len(p) > 184 {
		return
	}
	at := time.Unix(int64(binary.LittleEndian.Uint32(p[32:36])), 0)
	key := [32]byte(p[:32])
	if now.Sub(at) >= b.advertTTL || at.After(now.Add(5*time.Minute)) || !at.After(b.adverts[key].at) {
		return
	}
	if !ed25519.Verify(p[:32], append(p[:36:36], p[100:]...), p[36:100]) {
		return
	}
	flags, data := p[100], p[101:]
	a := advert{at: at}
	if flags&0x10 != 0 {
		if len(data) < 8 {
			return
		}
		degrees := func(v []byte) float64 { return float64(int32(binary.LittleEndian.Uint32(v))) / 1e6 }
		q := point{degrees(data), degrees(data[4:])}
		if math.Abs(q.lat) <= 90 && math.Abs(q.lon) <= 180 && q != (point{}) {
			a.distance = b.distance(q)
		}
		data = data[8:]
	}
	for _, mask := range []byte{0x20, 0x40} {
		if flags&mask != 0 {
			if len(data) < 2 {
				return
			}
			data = data[2:]
		}
	}
	if flags&0x80 != 0 {
		a.name = strings.TrimSpace(string(data))
	}
	// A newer advert without GPS supersedes an older location.
	if len(b.adverts) >= maxAdverts {
		oldest := key
		for k, old := range b.adverts {
			if now.Sub(old.at) >= b.advertTTL {
				delete(b.adverts, k)
				continue
			}
			if b.adverts[oldest].at.IsZero() || old.at.Before(b.adverts[oldest].at) {
				oldest = k
			}
		}
		if _, known := b.adverts[key]; !known && len(b.adverts) >= maxAdverts {
			delete(b.adverts, oldest)
		}
	}
	b.adverts[key] = a
}

func (b *bot) advertDistance(sender string, now time.Time) string {
	found := false
	distance := ""
	for _, a := range b.adverts {
		if a.name != sender || now.Sub(a.at) >= b.advertTTL {
			continue
		}
		// Channel text has no sender key to resolve duplicates.
		if found {
			return ""
		}
		found, distance = true, a.distance
	}
	return distance
}
