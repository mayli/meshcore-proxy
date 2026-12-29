package main

import (
	"bytes"
	"log"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/mayli/meshcore-proxy/internal/protocol"
)

func TestBot(t *testing.T) {
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	radio, conn := net.Pipe()
	done := make(chan error, 1)
	b := bot{location: &point{0, 0}, from: "SJC", channel: "#test", reply: true, channels: true, cooldown: time.Minute}
	go func() { done <- b.run(conn) }()
	defer func() { radio.Close(); <-done }()
	want := func(prefix ...byte) []byte {
		t.Helper()
		radio.SetReadDeadline(time.Now().Add(time.Second))
		p, err := protocol.ReadFrame(radio, '<')
		if err != nil || !bytes.HasPrefix(p, prefix) {
			t.Fatalf("want %x got %x %v", prefix, p, err)
		}
		return p
	}
	send := func(p ...byte) {
		t.Helper()
		if err := protocol.WriteFrame(radio, '>', p); err != nil {
			t.Fatal(err)
		}
	}
	want(0x16, 3)
	send(0x0d)
	want(1)
	self := make([]byte, 58)
	self[0] = 5
	send(append(self, "Station"...)...)
	want(10)
	send(0x83) // notification races the empty reply
	send(10)
	want(10)
	send(append([]byte{7, 1, 2, 3, 4, 5, 6, 255, 0, 0, 0, 0, 0}, "private"...)...)
	for _, tc := range []struct {
		channel, text string
		reply         bool
	}{
		{"#other", "Alice: test", false},
		{"#test", "Station: TEST", false},
		{"#test", "Alice: testing\nline", false},
		{"#test", "Alice:  tEsT 0, 1 ", true},
		{"#test", "Bob: test", false},
	} {
		want(10)
		send(append([]byte{0x11, 10, 0, 0, 7, 2, 0, 0, 0, 0, 0}, tc.text...)...)
		want(0x1f, 7)
		channel := make([]byte, 50)
		channel[0], channel[1] = 0x12, 7
		copy(channel[2:], tc.channel)
		send(channel...)
		if tc.reply {
			p := want(3, 0, 7)
			if len(p) < 7 || string(p[7:]) != "📡 Copy @[Alice] from SJC! 🔁 2 hops 📍 69.1 mi" {
				t.Fatal(p)
			}
			send(0)
		}
	}
	want(10)
	send(10)
	if strings.Contains(logs.String(), "private") || !strings.Contains(logs.String(), `testing\nline`) {
		t.Fatal(logs.String())
	}
}

func TestReply(t *testing.T) {
	sent := time.Unix(1700000000, 0)
	for _, tc := range []struct {
		path  byte
		delay time.Duration
		want  string
	}{
		{0x42, 2200 * time.Millisecond, "2 hops 📍 N/A ⏱️ ~2.2s"},
		{1, -time.Second, "1 hop 📍 N/A"},
		{0xff, 65 * time.Second, "direct 📍 N/A ⏱️ ~1m5s"},
	} {
		m := protocol.Message{Sender: "Pollo Farmer", Path: tc.path, Time: sent}
		b := bot{}
		if got := b.testReply(m, sent.Add(tc.delay), "N/A"); got != "📡 Copy @[Pollo Farmer]! 🔁 "+tc.want {
			t.Error(got)
		}
		b.from = "SJC"
		if got := b.testReply(m, sent.Add(tc.delay), "N/A"); got != "📡 Copy @[Pollo Farmer] from SJC! 🔁 "+tc.want {
			t.Error(got)
		}
	}
}

func TestDistance(t *testing.T) {
	b := bot{location: parsePoint("0, 179.5")}
	for _, tc := range []struct{ body, want string }{
		{" Test ", "N/A"},
		{"test 0,-179.5", "69.1 mi"},
		{"TEST\n📍 0, 179.5", "0.0 mi"},
		{"test geo:0,179.5", "0.0 mi"},
		{"test GPS: 91,0", "N/A"},
		{"testing 0,0", ""},
		{"test 0,0 extra", ""},
	} {
		got, ok := b.testDistance(tc.body)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%q got %q %v", tc.body, got, ok)
		}
	}
	b.distanceSuffix = "to SJC"
	b.location = nil
	if got, ok := b.testDistance("test 45,-90"); !ok || got != "N/A" {
		t.Fatal(got)
	}
	for _, bad := range []string{"NaN,0", "0,181", "-91,2", "0", "1,2,3"} {
		if parsePoint(bad) != nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
