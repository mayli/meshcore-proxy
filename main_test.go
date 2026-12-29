package main

import (
	"bytes"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

type wire struct {
	net.Conn
	t  *testing.T
	tx byte
}

func (w wire) send(p ...byte) {
	w.t.Helper()
	if err := writeFrame(w, w.tx, p); err != nil {
		w.t.Fatal(err)
	}
}

func (w wire) want(expected ...byte) {
	w.t.Helper()
	w.SetReadDeadline(time.Now().Add(2 * time.Second))
	got, err := readFrame(w, '<'+'>'-w.tx)
	if err != nil || !bytes.Equal(got, expected) {
		w.t.Fatalf("want %x, got %x (%v)", expected, got, err)
	}
}

func setup(t *testing.T, timeout time.Duration) (wire, wire, wire, <-chan error) {
	t.Helper()
	pair := func(tx byte) (wire, net.Conn) {
		a, b := net.Pipe()
		t.Cleanup(func() { a.Close() })
		return wire{a, t, tx}, b
	}
	r, server := pair('>')
	in := make(chan net.Conn)
	end := make(chan error, 1)
	go func() { end <- session(server, in, timeout) }()
	join := func() wire {
		c, conn := pair('<')
		select {
		case in <- conn:
		case <-time.After(time.Second):
			t.Fatal("accept timed out")
		}
		return c
	}
	return r, join(), join(), end
}

func TestRouting(t *testing.T) {
	r, a, b, _ := setup(t, time.Second)
	a.send(contacts)
	r.want(contacts)
	b.send(0x14)
	r.send(2)
	r.send(3, 42)
	r.send(0x80, 9)
	a.want(2)
	a.want(3, 42)
	a.want(0x80, 9)
	b.want(0x80, 9)
	r.send(4)
	a.want(4)
	r.want(0x14)
	r.send(0x0c, 1)
	b.want(0x0c, 1)
	a.send(telemetry, 0, 0, 0)
	r.want(telemetry, 0, 0, 0)
	r.send(selfTelemetry, 7)
	a.want(selfTelemetry, 7)
	r.send(0x81)
	b.want(0x81)
}

func TestInbox(t *testing.T) {
	r, a, b, _ := setup(t, time.Second)
	r.send(waiting)
	for _, code := range []byte{7, 8, 0x10, 0x11, 0x1b, syncNext} {
		r.want(syncNext)
		r.send(code)
	}
	for _, c := range []wire{a, b} {
		c.want(waiting)
		for _, code := range []byte{7, 8, 0x10, 0x11, 0x1b, syncNext} {
			c.send(syncNext)
			c.want(code)
		}
	}
}

func TestBacklog(t *testing.T) {
	r, a, b, _ := setup(t, time.Second)
	a.send(syncNext)
	r.want(syncNext)
	r.send(8, 42)
	r.want(syncNext)
	r.send(syncNext)
	a.want(8, 42)
	b.want(waiting)
	b.send(syncNext)
	b.want(8, 42)
	a.send(syncNext)
	a.want(syncNext)
}

func TestDisconnect(t *testing.T) {
	r, a, b, end := setup(t, time.Second)
	a.send(1)
	r.want(1)
	a.Close()
	b.send(2)
	r.send(5)
	r.want(2)
	r.send(0)
	b.want(0)
	r.Close()
	if err := <-end; err != io.EOF {
		t.Fatal(err)
	}
	b.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := b.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal(err)
	}
}

func TestTimeout(t *testing.T) {
	r, a, _, end := setup(t, 50*time.Millisecond)
	a.send(1)
	r.want(1)
	if err := <-end; !strings.Contains(err.Error(), "timeout") {
		t.Fatal(err)
	}
}

func TestFraming(t *testing.T) {
	for _, data := range []string{">\x01\x00a", "<\x00\x00", "<\x02\x00a"} {
		if _, err := readFrame(strings.NewReader(data), '<'); err == nil {
			t.Fatalf("accepted %q", data)
		}
	}
}
