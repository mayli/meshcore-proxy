// meshcore-bot is an independent MeshCore TCP client.
package main

import (
	"bytes"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mayli/meshcore-proxy/internal/protocol"
)

type bot struct {
	location                *point
	advertTTL               time.Duration
	adverts                 map[[32]byte]advert
	distanceSuffix          string
	from                    string
	channels, direct, reply bool
	channel                 string
	cooldown, delay         time.Duration
	nextReply               time.Time
}

type session struct {
	*bot
	net.Conn
	pending bool
	self    string
	watch   string
	expiry  *time.Timer
}

// Pushes may arrive during any transaction, including the final empty sync.
func (s *session) request(p ...byte) ([]byte, error) {
	if err := protocol.WriteFrame(s.Conn, '<', p); err != nil {
		return nil, err
	}
	s.SetReadDeadline(time.Now().Add(30 * time.Second))
	defer s.SetReadDeadline(time.Time{})
	for {
		r, err := protocol.ReadFrame(s.Conn, '>')
		if err != nil {
			return nil, err
		}
		s.push(r)
		if r[0] < 0x80 {
			return r, nil
		}
	}
}

func (b *bot) testReply(m protocol.Message, received time.Time, distance string) string {
	text := "📡 Copy @[" + strings.TrimSpace(m.Sender) + "]"
	if b.from != "" {
		text += " from " + b.from
	}
	text += "! 🔁 " + m.Route()
	if distance != "" {
		text += " 📍 " + distance
	}
	if m.SNR != nil {
		text += fmt.Sprintf(" 📶 %+g dB", *m.SNR)
	}
	// Sender clocks have whole-second resolution and may be ahead of ours.
	age := received.Sub(m.Time)
	if m.Time.Unix() <= 0 || age < 0 {
		return text
	}
	if age >= time.Minute {
		return text + " ⏱️ ~" + age.Round(time.Second).String()
	}
	return fmt.Sprintf("%s ⏱️ ~%.1fs", text, age.Seconds())
}

func channelName(r []byte, slot byte) string {
	if len(r) < 34 || r[0] != 0x12 || r[1] != slot {
		return ""
	}
	name, _, _ := strings.Cut(string(r[2:34]), "\x00")
	return name
}

func (s *session) handle(m protocol.Message) error {
	received := time.Now()
	if m.Direct {
		if s.direct {
			log.Printf("RX DM from=%q time=%s type=%d %s text=%q", m.Sender, m.Time.Format(time.RFC3339), m.Type, m.Signal(), m.Text)
		}
		return nil
	}
	sender := strings.TrimSpace(m.Sender)
	validSender := sender != "" && len(sender) <= 32 && utf8.ValidString(sender) &&
		strings.IndexFunc(sender, unicode.IsControl) < 0 && !strings.ContainsAny(sender, "]\u2028\u2029")
	distance, isTest := s.testDistance(m.Text, sender, received)
	candidate := s.reply && m.Type == 0 && validSender && !strings.EqualFold(sender, strings.TrimSpace(s.self)) &&
		isTest && !received.Before(s.nextReply)
	if !s.channels && !candidate {
		return nil
	}
	r, err := s.request(0x1f, m.Slot)
	if err != nil {
		return err
	}
	name := channelName(r, m.Slot)
	if s.channels {
		log.Printf("RX channel=%q slot=%d from=%q time=%s type=%d %s text=%q", name, m.Slot, m.Sender, m.Time.Format(time.RFC3339), m.Type, m.Signal(), m.Text)
	}
	if !candidate || name != s.channel {
		return nil
	}
	// Other bots and repeaters may be transmitting immediately after a test.
	if s.delay > 0 {
		time.Sleep(s.delay + rand.N(s.delay))
		check, err := s.request(0x1f, m.Slot)
		if err != nil {
			return err
		}
		if channelName(check, m.Slot) != name || !bytes.Equal(check[34:], r[34:]) {
			log.Printf("skipping test reply: channel slot %d changed", m.Slot)
			return nil
		}
	}
	now := time.Now()
	s.nextReply = now.Add(s.cooldown)
	text := s.testReply(m, received, distance)
	cmd := protocol.ChannelText(m.Slot, text, now)
	id := replyID(r, cmd, s.self)
	r, err = s.request(cmd...)
	if err != nil {
		return err
	}
	if r[0] != 0 {
		log.Printf("reply failed: response 0x%02x", r[0])
	} else {
		log.Printf("radio accepted test reply on %q hash=%s", name, id)
		s.track(id)
	}
	return nil
}

func (b *bot) run(c net.Conn) error {
	defer c.Close()
	s := session{bot: b, Conn: c, pending: true}
	defer func() {
		if s.expiry != nil {
			s.expiry.Stop()
		}
	}()
	r, err := s.request(0x16, 3) // request V3 messages with SNR
	if err != nil {
		return err
	}
	if r[0] != 0x0d {
		return fmt.Errorf("device query failed: 0x%02x", r[0])
	}
	if b.reply {
		r, err = s.request(append([]byte{1, 0, 0, 0, 0, 0, 0, 0}, "meshcore-bot"...)...)
		if err != nil {
			return err
		}
		if len(r) <= 58 || r[0] != 5 {
			return fmt.Errorf("missing radio identity")
		}
		s.self = strings.TrimRight(string(r[58:]), "\x00")
		if strings.TrimSpace(s.self) == "" {
			return fmt.Errorf("empty radio name")
		}
	}
	for {
		if !s.pending {
			r, err = protocol.ReadFrame(c, '>')
			if err != nil {
				return err
			}
			s.push(r)
			continue
		}
		s.pending = false
		r, err = s.request(0x0a)
		if err != nil {
			return err
		}
		if r[0] == 0x0a {
			continue
		}
		if r[0] == 1 {
			return fmt.Errorf("message sync failed")
		}
		s.pending = true
		if m, ok := protocol.Decode(r); ok {
			if err := s.handle(m); err != nil {
				return err
			}
		}
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func enabled(key string) bool {
	v, err := strconv.ParseBool(env(key, "false"))
	if err != nil {
		log.Fatalf("invalid %s: %v", key, err)
	}
	return v
}

func main() {
	b := bot{
		channels:       enabled("LOG_MESSAGES"),
		direct:         enabled("LOG_DIRECT_MESSAGES"),
		reply:          enabled("TEST_BOT"),
		channel:        env("TEST_BOT_CHANNEL", "#test"),
		from:           strings.Join(strings.Fields(os.Getenv("TEST_BOT_FROM")), " "),
		distanceSuffix: strings.Join(strings.Fields(os.Getenv("TEST_BOT_DISTANCE_SUFFIX")), " "),
	}
	if !b.channels && !b.direct && !b.reply {
		log.Print("no features enabled")
		return
	}
	if value := os.Getenv("TEST_BOT_LOCATION"); value != "" {
		b.location = parsePoint(value)
		if b.location == nil {
			log.Fatal("TEST_BOT_LOCATION must be a valid latitude,longitude pair")
		}
	}
	var err error
	b.cooldown, err = time.ParseDuration(env("TEST_BOT_COOLDOWN", "30s"))
	if err != nil || b.cooldown <= 0 {
		log.Fatal("TEST_BOT_COOLDOWN must be a positive duration")
	}
	b.delay, err = time.ParseDuration(env("TEST_BOT_DELAY", "0s"))
	if err != nil || b.delay < 0 || b.delay > 10*time.Second {
		log.Fatal("TEST_BOT_DELAY must be between 0s and 10s")
	}
	b.advertTTL, err = time.ParseDuration(env("TEST_BOT_ADVERT_TTL", "0s"))
	if err != nil || b.advertTTL < 0 {
		log.Fatal("TEST_BOT_ADVERT_TTL must be a nonnegative duration")
	}
	if b.reply && b.location != nil && b.advertTTL > 0 {
		b.adverts = make(map[[32]byte]advert)
	}
	addr := env("UPSTREAM", "127.0.0.1:5000")
	for {
		c, err := net.DialTimeout("tcp", addr, 10*time.Second)
		if err == nil {
			log.Printf("connected to %s", addr)
			err = b.run(c)
		}
		log.Printf("%v, retrying in 5s", err)
		time.Sleep(5 * time.Second)
	}
}
