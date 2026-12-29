package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
	"github.com/gorilla/websocket"
	"github.com/mayli/meshcore-proxy/internal/protocol"
)

func TestSettings(t *testing.T) {
	t.Setenv("OBSERVER_IATA", "sjc")
	t.Setenv("MQTT_BROKER", "")
	t.Setenv("MQTT_AUDIENCE", "")
	c, err := settings(false)
	if err != nil || c.iata != "SJC" || c.audience != "mqtt-us-v1.letsmesh.net" {
		t.Fatal(c, err)
	}
	for _, u := range []string{"tcp://localhost:1883", "ws://localhost/", "wss://me:pass@example.org/"} {
		t.Setenv("MQTT_BROKER", u)
		if _, err := settings(false); err == nil {
			t.Fatal("accepted", u)
		}
	}
}

func TestToken(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	a.SetDeadline(time.Now().Add(3 * time.Second))
	r := newRadio(a)
	go func() {
		var data []byte
		for {
			cmd, err := protocol.ReadFrame(b, '<')
			if err != nil {
				return
			}
			var response []byte
			switch cmd[0] {
			case 0x16:
				response = []byte{13, 3}
			case 1:
				response = make([]byte, 58)
				response[0] = 5
				copy(response[4:], pub)
				response = append(response, "Radio"...)
			case 0x21:
				response = []byte{19, 0, 0, 32, 0, 0}
			case 0x22:
				data = append(data, cmd[1:]...)
				response = []byte{0}
			case 0x23:
				response = append([]byte{20}, ed25519.Sign(priv, data)...)
			default:
				t.Errorf("unexpected command %x", cmd[0])
				return
			}
			protocol.WriteFrame(b, '>', []byte{0x83})
			protocol.WriteFrame(b, '>', response)
		}
	}()
	if err := r.identify(""); err != nil {
		t.Fatal(err)
	}
	token, err := r.token("localhost", time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || r.name != "Radio" {
		t.Fatal("bad token or name")
	}
	claims, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if json.Unmarshal(claims, &fields) != nil || fields["aud"] != "localhost" || fields["exp"] != float64(4600) || fields["publicKey"] != strings.ToUpper(hex.EncodeToString(pub)) {
		t.Fatal("wrong claims")
	}
	sig, err := hex.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		t.Fatal("invalid signature")
	}
}

func TestPacket(t *testing.T) {
	r := radio{}
	for _, p := range [][]byte{{}, {0x11, 1, 2, 3, 4}, {0x88, 1, 2, 0, 0}, {0x88, 1, 2, 1, 0x42, 1}} {
		if r.packet(capture{frame: p}) != nil {
			t.Fatalf("accepted %x", p)
		}
	}
	p := []byte{0x88, 0xf9, 0xa4, 0x13, 1, 2, 3, 4, 0x42, 0x63, 0x62, 0x11, 0x45, 7, 8}
	var data map[string]string
	if err := json.Unmarshal(r.packet(capture{frame: p}), &data); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"path": "63621145", "route": "D", "payload_len": "2", "packet_type": "4", "SNR": "-1.75", "RSSI": "-92", "hash": "5F4C7E3BCFA8C6AC"} {
		if data[key] != want {
			t.Errorf("%s: %s", key, data[key])
		}
	}
}

// Serve one round of core, radio and packet statistics, in command order.
func statsRadio(t *testing.T, frames ...[]byte) *radio {
	t.Helper()
	a, b := net.Pipe()
	r := newRadio(a)
	r.protocolVersion = 8
	t.Cleanup(func() { a.Close(); b.Close() })
	a.SetDeadline(time.Now().Add(8 * time.Second))
	go func() {
		for i, frame := range frames {
			cmd, err := protocol.ReadFrame(b, '<')
			if err != nil {
				return
			}
			if !bytes.Equal(cmd, []byte{0x38, byte(i % 3)}) {
				t.Errorf("unexpected metric request %x", cmd)
				b.Close()
				return
			}
			if err := protocol.WriteFrame(b, '>', frame); err != nil {
				return
			}
		}
	}()
	return r
}

func TestMetrics(t *testing.T) {
	if got := (&radio{protocolVersion: 7}).metrics(); len(got) != 0 {
		t.Fatal(got)
	}
	core := []byte{24, 0, 0x40, 0x10, 0, 1, 0, 0, 1, 2, 0}
	rf := []byte{24, 1, 0x8a, 0xff, 0xbb, 20, 12, 0, 0, 0, 42, 0, 0, 0}
	counts := make([]byte, 30)
	counts[0], counts[1], counts[29] = 24, 2, 0x80
	r := statsRadio(t, core, rf, counts, []byte{1, 1}, rf[:9], append([]byte{24, 0}, counts[2:]...))
	want := map[string]int64{"battery_mv": 4160, "uptime_secs": 256, "debug_flags": 513, "queue_len": 0, "noise_floor": -118, "tx_air_secs": 12, "rx_air_secs": 42, "recv_errors": 2147483648}
	if got := r.metrics(); !maps.Equal(got, want) {
		t.Fatal(got)
	}
	if got := r.metrics(); len(got) != 0 || bytes.Contains(r.status("online", got), []byte("stats")) {
		t.Fatal("stale metrics", got)
	}
}

// Exercise the production MQTT client against a loopback WSS broker.
func TestPublish(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := statsRadio(t, []byte{24, 0, 0x40, 0x10, 0, 1, 0, 0, 0, 0, 0}, []byte{1, 1}, []byte{1, 1})
	r.id, r.name = strings.Repeat("A", 64), "Test"
	r.packets <- capture{[]byte{0x88, 12, 0x99, 0x11, 0, 1}, time.Now()}
	base := "meshcore/SJC/" + r.id + "/"
	finished := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer close(finished)
		up := websocket.Upgrader{Subprotocols: []string{"mqtt"}}
		ws, err := up.Upgrade(w, req, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.Close()
		ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		for i := 0; i < 4; i++ {
			_, data, err := ws.ReadMessage()
			if err != nil {
				t.Error(err)
				return
			}
			msg, err := packets.ReadPacket(bytes.NewReader(data))
			if err != nil {
				t.Error(err)
				return
			}
			if i == 0 {
				p, ok := msg.(*packets.ConnectPacket)
				if !ok || p.Username != "v1_"+r.id || string(p.Password) != "test-token" || !p.WillRetain || p.WillTopic != base+"status" || !bytes.Contains(p.WillMessage, []byte("offline")) {
					t.Error("wrong MQTT login or will")
					return
				}
				if err := ws.WriteMessage(websocket.BinaryMessage, []byte{0x20, 2, 0, 0}); err != nil {
					t.Error(err)
					return
				}
				continue
			}
			p, ok := msg.(*packets.PublishPacket)
			if !ok {
				t.Error("expected publish")
				return
			}
			if i == 2 {
				if p.TopicName != base+"packets" || p.Retain || !bytes.Contains(p.Payload, []byte(`"raw":"110001"`)) {
					t.Error("incorrect packet")
				}
				cancel()
			} else {
				state := "online"
				if i == 3 {
					state = "offline"
				}
				var data struct {
					Stats map[string]int64 `json:"stats"`
				}
				if json.Unmarshal(p.Payload, &data) != nil || (i == 1 && (len(data.Stats) != 4 || data.Stats["battery_mv"] != 4160)) || (i == 3 && data.Stats != nil) {
					t.Error("wrong status metrics")
				}
				if p.TopicName != base+"status" || !p.Retain || !bytes.Contains(p.Payload, []byte(state)) {
					t.Error("incorrect status")
				}
			}
		}
	}))
	defer server.Close()
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	c := config{metrics: true, broker: "wss" + strings.TrimPrefix(server.URL, "https") + "/", iata: "SJC", roots: pool}
	if err := r.publish(ctx, c, "test-token"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("no offline status")
	}
}
