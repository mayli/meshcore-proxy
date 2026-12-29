package main

import (
	"crypto/ed25519"
	"encoding/binary"
	"testing"
	"time"

	"github.com/mayli/meshcore-proxy/internal/protocol"
)

func signedAdvert(seed byte, at time.Time, name string, gps bool) []byte {
	key := ed25519.NewKeyFromSeed(append([]byte{seed}, make([]byte, 31)...))
	p := binary.LittleEndian.AppendUint32(key.Public().(ed25519.PublicKey), uint32(at.Unix()))
	p = append(p, make([]byte, 64)...)
	if gps {
		p = append(p, 0xf1)
		p = binary.LittleEndian.AppendUint32(p, 0)
		p = binary.LittleEndian.AppendUint32(p, 1_000_000)
		p = append(p, 1, 2, 3, 4)
	} else {
		p = append(p, 0x81)
	}
	p = append(p, name...)
	copy(p[36:100], ed25519.Sign(key, append(p[:36:36], p[100:]...)))
	return p
}

func TestAdvertDistance(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	b := bot{location: &point{}, advertTTL: time.Hour, adverts: make(map[[32]byte]advert)}
	s := session{bot: &b}
	check := func(body, want string) {
		t.Helper()
		got, ok := b.testDistance(body, "Alice", now)
		if !ok || got != want {
			t.Fatalf("%q got %q want %q", body, got, want)
		}
	}
	a := signedAdvert(1, now.Add(-time.Minute), "Alice", true)
	a[36] ^= 1
	b.remember(a, now)
	check("test", "")
	a[36] ^= 1
	s.push(append([]byte{0x88, 1, 2, 0x11, 0}, a...))
	check("TEST", "69.1 mi")
	check("test 0,0", "0.0 mi")
	check("test 91,0", "")
	if b.advertDistance("Alice", now.Add(time.Hour)) != "" {
		t.Fatal("stale location")
	}
	b.remember(signedAdvert(2, now, "Alice", false), now)
	check("test", "")
	b.remember(signedAdvert(2, now.Add(time.Second), "Bob", false), now)
	check("test", "69.1 mi")
	b.remember(signedAdvert(1, now, "Alice", false), now)
	b.remember(a, now)
	check("test", "")
}

func TestReplySignal(t *testing.T) {
	for _, tc := range []struct {
		snr  float64
		want string
	}{{11.5, "+11.5"}, {-1.75, "-1.75"}, {0, "+0"}} {
		m := protocol.Message{Sender: "Alice", SNR: &tc.snr, Path: 3}
		got := (&bot{from: "SJC"}).testReply(m, time.Now(), "")
		if got != "📡 Copy @[Alice] from SJC! 🔁 3 hops 📶 "+tc.want+" dB" {
			t.Error(got)
		}
	}
}

func TestAdvertCapacity(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	b := bot{location: &point{}, advertTTL: time.Hour, adverts: make(map[[32]byte]advert)}
	for i := range maxAdverts {
		var key [32]byte
		binary.LittleEndian.PutUint32(key[:], uint32(i))
		b.adverts[key] = advert{at: now.Add(time.Duration(i-maxAdverts) * time.Second)}
	}
	for _, p := range [][]byte{nil, make([]byte, 100), signedAdvert(3, now.Add(-time.Hour), "Alice", true), signedAdvert(3, now.Add(time.Hour), "Alice", true)} {
		b.remember(p, now)
	}
	if len(b.adverts) != maxAdverts || b.adverts[[32]byte{}].at.IsZero() {
		t.Fatal("invalid advert evicted a record")
	}
	b.remember(signedAdvert(3, now, "Alice", true), now)
	if len(b.adverts) != maxAdverts || !b.adverts[[32]byte{}].at.IsZero() || b.advertDistance("Alice", now) == "" {
		t.Fatal("did not replace oldest advert")
	}
}
