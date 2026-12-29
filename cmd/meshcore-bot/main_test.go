package main

import (
	"bytes"
	"encoding/hex"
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
	b := bot{location: &point{0, 0}, from: "SJC", delay: time.Millisecond, channel: "#test", reply: true, channels: true, cooldown: time.Minute}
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
			want(0x1f, 7)
			channel[31] = 42 // unused bytes after the NUL may differ
			send(channel...)
			p := want(3, 0, 7)
			if len(p) < 7 || string(p[7:]) != "📡 Copy @[Alice] from SJC! 🔁 2 hops 📍 69.1 mi 📶 +2.5 dB" {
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
		{0x42, 2200 * time.Millisecond, "2 hops ⏱️ ~2.2s"},
		{1, -time.Second, "1 hop"},
		{0xff, 65 * time.Second, "direct ⏱️ ~1m5s"},
	} {
		m := protocol.Message{Sender: "Pollo Farmer", Path: tc.path, Time: sent}
		b := bot{}
		if got := b.testReply(m, sent.Add(tc.delay), ""); got != "📡 Copy @[Pollo Farmer]! 🔁 "+tc.want {
			t.Error(got)
		}
		b.from = "SJC"
		if got := b.testReply(m, sent.Add(tc.delay), ""); got != "📡 Copy @[Pollo Farmer] from SJC! 🔁 "+tc.want {
			t.Error(got)
		}
	}
}

func TestDistance(t *testing.T) {
	b := bot{location: parsePoint("0, 179.5")}
	for _, tc := range []struct{ body, want string }{
		{"test 0,-179.5", "69.1 mi"},
		{"TEST\n📍 0, 179.5", "0.0 mi"},
		{"test geo:0,179.5", "0.0 mi"},
		{"testing 0,0", ""},
		{"test 0,0 extra", ""},
	} {
		got, ok := b.testDistance(tc.body, "Alice", time.Now())
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%q got %q %v", tc.body, got, ok)
		}
	}
	b.distanceSuffix = "to SJC"
	b.location = nil
	for _, text := range []string{" Test ", "test GPS: 91,0", "test 45,-90"} {
		if got, ok := b.testDistance(text, "Alice", time.Now()); !ok || got != "" {
			t.Fatal(text, got)
		}
	}
	for _, bad := range []string{"NaN,0", "0,181", "-91,2", "0", "1,2,3"} {
		if parsePoint(bad) != nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestRelay(t *testing.T) {
	info := make([]byte, 50)
	for i := range 16 {
		info[34+i] = byte(i)
	}
	id := replyID(info, protocol.ChannelText(2, "Hello world!", time.Unix(1, 0)), "Station")
	if id != "139A9E1031693E97" {
		t.Fatal(id)
	}
	s := session{bot: &bot{}}
	s.track(id)
	defer s.expiry.Stop()
	payload, _ := hex.DecodeString("be19599e48001f9c1303d0bfc74dd75f0044a95da783a8792711558f3ce7b440adabe9")
	s.push(append([]byte{0x88, 0, 0, 0x15, 0}, payload...))
	s.push([]byte{0x88, 0, 0, 0x15, 1, 0xaa, 0xff})
	s.push([]byte{0x83})
	if s.watch == "" || !s.pending {
		t.Fatal("unrelated push affected tracking")
	}
	s.push(append([]byte{0x88, 0, 0, 0x14, 1, 2, 3, 4, 0x41, 0xaa, 0xbb}, payload...))
	if s.watch != "" {
		t.Fatal("missed relayed packet")
	}
}
