// MeshCore TCP multiplexer for a single WiFi companion radio.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"time"

	"github.com/mayli/meshcore-proxy/internal/protocol"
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

type client struct {
	net.Conn
	out      chan []byte
	cursor   uint64
	notified bool
}

type command struct {
	from *client
	data []byte
}

func (c *client) read(commands chan<- command, left chan<- *client, done <-chan struct{}) {
	for {
		p, err := protocol.ReadFrame(c, '<')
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
		if protocol.WriteFrame(c, '>', p) != nil {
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

const capacity = 128

type inbox struct {
	slots      [capacity][]byte
	head, tail uint64 // absolute sequence numbers, tail is exclusive
}

func (q *inbox) trim(clients peers) {
	if q.head == q.tail {
		return
	}
	first := q.tail
	for c := range clients {
		first = min(first, c.cursor)
	}
	for q.head < first {
		q.slots[q.head%capacity] = nil
		q.head++
	}
}

func (q *inbox) add(clients peers, owner *client, p []byte) {
	if q.tail-q.head == capacity {
		q.head++
	}
	q.slots[q.tail%capacity] = p
	q.tail++
	owner.cursor = q.tail
	for c := range clients {
		c.cursor = max(c.cursor, q.head)
		if c != owner && !c.notified {
			clients.send(c, []byte{waiting})
			c.notified = true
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
			p, err := protocol.ReadFrame(radio, '>')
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
	// The firmware has one signing buffer across START/DATA/FINISH.
	var signer *client
	var signUntil time.Time
	var deadline <-chan time.Time
	var messages inbox
	mayHaveMail := true // first sync checks for pre-existing mail
	for {
		messages.trim(clients)
		var next <-chan command
		if active.data == nil {
			next = commands
		}
		select {
		case conn := <-incoming:
			c := &client{Conn: conn, cursor: messages.tail, out: make(chan []byte, 512)}
			clients[c] = true
			go c.read(commands, left, done)
			go c.write()
		case c := <-left:
			clients.drop(c)
		case err := <-failed:
			return err
		case <-deadline:
			return fmt.Errorf("timeout waiting for command 0x%02x", active.data[0])
		case req := <-next:
			c := req.from
			if !clients[c] {
				continue
			}
			if op := req.data[0]; op >= 0x21 && op <= 0x23 {
				if !clients[signer] || time.Now().After(signUntil) {
					signer = nil
				}
				if (signer != nil && signer != c) || (op != 0x21 && signer == nil) {
					clients.send(c, []byte{1, 4}) // ERR_BAD_STATE
					continue
				}
				signer, signUntil = c, time.Now().Add(30*time.Second)
				if op == 0x23 {
					signer = nil
				}
			}
			if req.data[0] == syncNext {
				if c.cursor < messages.tail {
					clients.send(c, messages.slots[c.cursor%capacity])
					c.cursor++
					continue
				}
				if !mayHaveMail {
					clients.send(c, []byte{syncNext}) // NO_MORE_MSGS
					c.notified = false
					continue
				}
				mayHaveMail = false // a push during sync must survive an empty reply
			}
			active = req
			if err := protocol.WriteFrame(radio, '<', active.data); err != nil {
				return err
			}
			if active.data[0] == reboot {
				active = command{}
			} else {
				deadline = time.After(replyTimeout)
			}
		case p := <-frames:
			code := p[0]
			cmd := active.data
			if code == waiting {
				mayHaveMail = true
				for c := range clients {
					c.notified = true
				}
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
					mayHaveMail = true
					messages.add(clients, active.from, p)
				case syncNext:
					active.from.notified = false
				default:
					mayHaveMail = true
				}
			}
			active, deadline = command{}, nil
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
