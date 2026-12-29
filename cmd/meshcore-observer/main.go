// meshcore-observer publishes MeshCore RF logs to a LetsMesh-compatible broker.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"log"
	"net"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

const defaultBroker = "wss://mqtt-us-v1.letsmesh.net:443/ws"

type config struct {
	metrics                            bool
	addr, name, iata, broker, audience string
	roots                              *x509.CertPool
}

func settings(check bool) (config, error) {
	c := config{
		metrics:  os.Getenv("OBSERVER_METRICS") != "false",
		addr:     os.Getenv("UPSTREAM"),
		name:     os.Getenv("OBSERVER_NAME"),
		iata:     strings.ToUpper(os.Getenv("OBSERVER_IATA")),
		broker:   os.Getenv("MQTT_BROKER"),
		audience: os.Getenv("MQTT_AUDIENCE"),
	}
	if c.addr == "" {
		c.addr = "127.0.0.1:5000"
	}
	if check {
		return c, nil
	}
	if c.broker == "" {
		c.broker = defaultBroker
	}
	u, err := url.Parse(c.broker)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "wss" && u.Scheme != "tls") {
		return c, errors.New("MQTT_BROKER must be a wss:// or tls:// URL without credentials")
	}
	if c.audience == "" {
		c.audience = u.Hostname()
	}
	if !regexp.MustCompile("^[A-Z]{3}$").MatchString(c.iata) || c.iata == "XYZ" {
		return c, errors.New("set OBSERVER_IATA to a three-letter airport code")
	}
	return c, nil
}

func wait(t mqtt.Token) error {
	if !t.WaitTimeout(20 * time.Second) {
		return errors.New("MQTT timeout")
	}
	return t.Error()
}

func (r *radio) publish(ctx context.Context, c config, token string) error {
	base := "meshcore/" + c.iata + "/" + r.id + "/"
	lost := make(chan error, 1)
	opts := mqtt.NewClientOptions().AddBroker(c.broker).SetProtocolVersion(4).
		SetClientID("mcobs_"+r.id[:16]).SetUsername("v1_"+r.id).SetPassword(token).
		SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: c.roots}).
		SetAutoReconnect(false).SetKeepAlive(time.Minute).
		SetConnectTimeout(12*time.Second).SetWriteTimeout(10*time.Second).
		SetBinaryWill(base+"status", r.status("offline", nil), 0, true).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) { lost <- err })
	client := mqtt.NewClient(opts)
	if err := wait(client.Connect()); err != nil {
		return err
	}
	defer client.Disconnect(500)
	log.Printf("MQTT connected, region %s", c.iata)
	status := func(state string) error {
		var stats map[string]int64
		if state == "online" && c.metrics {
			stats = r.metrics()
		}
		if err := wait(client.Publish(base+"status", 0, true, r.status(state, stats))); err != nil {
			return err
		}
		if len(stats) > 0 {
			log.Printf("published observer metrics: %v", stats)
		}
		return nil
	}
	if err := status("online"); err != nil {
		return err
	}
	defer func() {
		if client.IsConnectionOpen() {
			_ = status("offline")
		}
	}()
	heartbeat := time.NewTicker(5 * time.Minute)
	defer heartbeat.Stop()
	refresh := time.NewTimer(55 * time.Minute)
	defer refresh.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-r.done:
			return net.ErrClosed
		case err := <-lost:
			return err
		case <-refresh.C:
			return nil
		case <-heartbeat.C:
			if err := status("online"); err != nil {
				return err
			}
		case sample := <-r.packets:
			if data := r.packet(sample); data != nil {
				if err := wait(client.Publish(base+"packets", 0, false, data)); err != nil {
					return err
				}
			}
		}
	}
}

func run(ctx context.Context, c config, check bool) error {
	conn, err := net.DialTimeout("tcp", c.addr, 10*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	r := newRadio(conn)
	if err := r.identify(c.name); err != nil {
		return err
	}
	if check {
		if c.metrics {
			log.Printf("observer metrics: %v", r.metrics())
		}
		if _, err := r.token("localhost", time.Now()); err != nil {
			return err
		}
		log.Print("radio signature verified, waiting for RF reception")
		timeout := time.After(time.Minute)
		for {
			select {
			case sample := <-r.packets:
				if r.packet(sample) != nil {
					log.Print("valid raw packet received, MQTT disabled")
					return nil
				}
			case <-timeout:
				return errors.New("no valid packet in one minute")
			case <-r.done:
				return net.ErrClosed
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	for ctx.Err() == nil {
		token, err := r.token(c.audience, time.Now())
		if err != nil {
			return err
		}
		if err := r.publish(ctx, c, token); err != nil {
			log.Printf("MQTT: %v, retrying in 30s", err)
			select {
			case <-ctx.Done():
				return nil
			case <-r.done:
				return net.ErrClosed
			case <-time.After(30 * time.Second):
			}
		}
	}
	return nil
}

func main() {
	check := flag.Bool("check", false, "check radio metrics, signing and RF reception locally without MQTT")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if !*check && os.Getenv("OBSERVER_ENABLED") != "true" {
		log.Print("reporting disabled")
		return
	}
	c, err := settings(*check)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	for {
		err = run(ctx, c, *check)
		if ctx.Err() != nil {
			return
		}
		if *check {
			if err != nil {
				log.Fatal(err)
			}
			return
		}
		log.Printf("radio: %v, retrying in 10s", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}
