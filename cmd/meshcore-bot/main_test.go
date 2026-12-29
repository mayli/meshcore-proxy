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
	b := bot{channel: "#test", reply: true, channels: true, cooldown: time.Minute}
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
		{"#test", "Alice:  tEsT ", true},
		{"#test", "Bob: test", false},
	} {
		want(10)
		send(append([]byte{0x11, 10, 0, 0, 7, 2, 0, 1, 0, 0, 0}, tc.text...)...)
		want(0x1f, 7)
		channel := make([]byte, 50)
		channel[0], channel[1] = 0x12, 7
		copy(channel[2:], tc.channel)
		send(channel...)
		if tc.reply {
			p := want(3, 0, 7)
			if len(p) < 7 || string(p[7:]) != "@Alice received! SNR 2.50dB, 2 hops" {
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
