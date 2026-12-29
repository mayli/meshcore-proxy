// MeshCore TCP multiplexer for a single WiFi companion radio.
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"time"
)

const (
	contacts      = 0x04
	syncNext      = 0x0a
	reboot        = 0x13
	telemetry     = 0x27
	waiting       = 0x83
	selfTelemetry = 0x8b
	timeout       = 10 * time.Second
)

func readFrame(r io.Reader, direction byte) ([]byte, error) {
	var h [3]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint16(h[1:])
	if h[0] != direction || n == 0 {
		return nil, fmt.Errorf("invalid frame header %x", h)
	}
	p := make([]byte, n)
	_, err := io.ReadFull(r, p)
	return p, err
}

func writeFrame(c net.Conn, direction byte, p []byte) error {
	c.SetWriteDeadline(time.Now().Add(timeout))
	frame := append([]byte{direction, byte(len(p)), byte(len(p) >> 8)}, p...)
	_, err := c.Write(frame)
	return err
}

type client struct {
	net.Conn
	out   chan []byte
	inbox [][]byte
}

type command struct {
	from *client // nil for a background inbox drain
	data []byte
}

func (c *client) read(commands chan<- command, left chan<- *client, done <-chan struct{}) {
	for {
		p, err := readFrame(c, '<')
		if err != nil {
			break
		}
		select {
		case commands <- command{c, p}:
		case <-done:
			return
		}
	}
	select {
	case left <- c:
	case <-done:
	}
}

func (c *client) write() {
	defer c.Close()
	for p := range c.out {
		if writeFrame(c, '>', p) != nil {
			return
		}
	}
}

type peers map[*client]bool

func (clients peers) drop(c *client) {
	if clients[c] {
		delete(clients, c)
		c.Close()
		close(c.out)
	}
}

func (clients peers) send(c *client, p []byte) {
	if !clients[c] {
		return
	}
	select {
	case c.out <- p:
	default:
		log.Printf("disconnecting slow client %s", c.RemoteAddr())
		clients.drop(c)
	}
}

func (clients peers) enqueue(owner *client, p []byte) {
	for c := range clients {
		if c == owner {
			continue // requester already received this message
		}
		if len(c.inbox) == 512 {
			c.inbox[0] = nil
			c.inbox = c.inbox[1:]
			log.Printf("dropped oldest message for %s", c.RemoteAddr())
		}
		c.inbox = append(c.inbox, p)
		if len(c.inbox) == 1 {
			clients.send(c, []byte{waiting})
		}
	}
}

// A session owns all routing state. End it on timeout because a late reply
// on this connection could otherwise be delivered to the next requester.
func session(radio net.Conn, incoming <-chan net.Conn, replyTimeout time.Duration) error {
	clients := make(peers)
	done := make(chan struct{})
	defer func() {
		close(done)
		radio.Close()
		for c := range clients {
			clients.drop(c)
		}
	}()

	frames := make(chan []byte)
	failed := make(chan error, 1)
	go func() {
		for {
			p, err := readFrame(radio, '>')
			if err != nil {
				failed <- err
				return
			}
			select {
			case frames <- p:
			case <-done:
				return
			}
		}
	}()

	commands := make(chan command, 64)
	left := make(chan *client)
	var active command
	var deadline <-chan time.Time
	// A closed channel makes a pending drain selectable alongside commands.
	ready := make(chan struct{})
	close(ready)
	drain := false
	unknown := true // check for pre-existing mail on first sync
	for {
		var next <-chan command
		var poll <-chan struct{}
		if active.data == nil {
			next = commands
			if drain && len(clients) > 0 {
				poll = ready
			}
		}
		select {
		case conn := <-incoming:
			c := &client{Conn: conn, out: make(chan []byte, 512)}
			clients[c] = true
			go c.read(commands, left, done)
			go c.write()
		case c := <-left:
			clients.drop(c)
			if len(clients) == 0 {
				drain = false
			}
		case err := <-failed:
			return err
		case <-deadline:
			return fmt.Errorf("timeout waiting for command 0x%02x", active.data[0])
		case <-poll:
			drain = false
			active = command{nil, []byte{syncNext}}
		case req := <-next:
			c := req.from
			if !clients[c] {
				continue
			}
			if req.data[0] == syncNext {
				if len(c.inbox) > 0 {
					clients.send(c, c.inbox[0])
					c.inbox[0] = nil
					c.inbox = c.inbox[1:]
					continue
				}
				if !unknown {
					clients.send(c, []byte{syncNext}) // NO_MORE_MSGS
					continue
				}
				drain = false
			}
			active = req
		case p := <-frames:
			code := p[0]
			cmd := active.data
			if code == waiting {
				unknown = true
				drain = len(clients) > 0
				continue
			}
			if code >= 0x80 && !(code == selfTelemetry && len(cmd) == 4 && cmd[0] == telemetry) {
				for c := range clients {
					clients.send(c, p)
				}
				continue
			}
			if cmd == nil {
				continue // unsolicited reply has no owner
			}
			clients.send(active.from, p)
			switch cmd[0] {
			case contacts:
				if code != 0x04 && code != 0x01 { // END_OF_CONTACTS or ERR
					deadline = time.After(replyTimeout)
					continue
				}
			case syncNext:
				switch code {
				case 0x07, 0x08, 0x10, 0x11, 0x1b:
					drain = len(clients) > 0
					clients.enqueue(active.from, p)
				case syncNext:
					unknown = drain
				}
			}
			active, deadline = command{}, nil
		}
		if active.data != nil && deadline == nil {
			if err := writeFrame(radio, '<', active.data); err != nil {
				return err
			}
			if active.data[0] == reboot {
				active = command{}
			} else {
				deadline = time.After(replyTimeout)
			}
		}
	}
}

func main() {
	listen := flag.String("listen", "127.0.0.1:5000", "client listen address")
	upstream := flag.String("upstream", "", "radio host:port (required)")
	flag.Parse()
	if *upstream == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("listening on %s", ln.Addr())
	incoming := make(chan net.Conn)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				log.Fatal(err)
			}
			incoming <- c
		}
	}()
	dialer := net.Dialer{Timeout: timeout, KeepAlive: 15 * time.Second}
	for {
		radio, err := dialer.Dial("tcp", *upstream)
		if err == nil {
			log.Printf("connected to %s", *upstream)
			err = session(radio, incoming, timeout)
		}
		log.Printf("radio: %v, retrying in 2s", err)
		time.Sleep(2 * time.Second)
	}
}
