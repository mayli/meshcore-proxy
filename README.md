# MeshCore TCP multiplexer

Share one WiFi companion radio among TCP clients. This branch uses Go 1.23+
and the standard library. The Python proxy on `main` also supports serial,
BLE, channel virtualization and decoded event logs.

```sh
go build -o meshcore-mux ./cmd/meshcore-mux
./meshcore-mux -upstream 192.168.1.100:5000
meshcore-cli --tcp 127.0.0.1:5000
```

Run the CLI in another terminal. Point all clients at the proxy because
another direct connection can evict the proxy from the radio. Use
`-listen 192.168.1.20:5000` to serve a trusted LAN. The default is loopback.
TCP traffic is unencrypted and anyone who can connect can control the radio.
Clients share the radio's settings and channel slots.

## Routing

- Waiting notifications go to everyone. The proxy pulls one message from
  the radio only when a client requests one and has no unread buffered
  messages. With no readers, messages remain subject to the radio's own
  queue limit.
- A shared in-memory ring holds up to 128 messages. Each client reads at
  its own pace. A client more than 128 messages behind skips the oldest
  messages. New connections start at the tail and cannot replay earlier
  buffered messages. Once all readers catch up, the ring releases the data.
- A client whose 512-frame outbound queue overflows is disconnected.
- On radio failure or 10 seconds without an expected reply frame, the proxy
  closes all active clients and retries the radio every two seconds. Clients
  must reconnect. This prevents late replies from crossing sessions.

Run `go test -race ./...` for simulated radio and client tests.

## systemd user service

Install or update from the repository root. These commands preserve an
existing configuration.

```sh
go build -o meshcore-mux ./cmd/meshcore-mux
install -Dm755 meshcore-mux ~/.local/bin/meshcore-mux
install -Dm644 systemd/meshcore-mux.service ~/.config/systemd/user/meshcore-mux.service
config=~/.config/meshcore-mux/meshcore-mux.env
test -e "$config" || install -Dm600 systemd/meshcore-mux.env.example "$config"
systemctl --user daemon-reload
```

Set `UPSTREAM` in `~/.config/meshcore-mux/meshcore-mux.env` to the radio's
`host:port`. Keep `LISTEN=127.0.0.1:5000` for local clients only. Then start
the service and enable it for future logins.

```sh
systemctl --user enable --now meshcore-mux.service
journalctl --user -u meshcore-mux.service -f
```

After changing the environment file or updating the binary, run
`systemctl --user restart meshcore-mux.service`.

## Optional logger and test bot

`meshcore-bot` runs as an independent TCP client. Point its `UPSTREAM` at
the mux listener. It syncs on connection and on waiting notifications,
even when no other client is online. This consumes queued messages on the
radio, including direct messages when DM logging is disabled. Only clients
connected at fetch time share those messages.

```sh
go build -o meshcore-bot ./cmd/meshcore-bot
install -Dm755 meshcore-bot ~/.local/bin/meshcore-bot
install -Dm644 systemd/meshcore-bot.service ~/.config/systemd/user/meshcore-bot.service
config=~/.config/meshcore-bot/meshcore-bot.env
test -e "$config" || install -Dm600 systemd/meshcore-bot.env.example "$config"
systemctl --user daemon-reload
```

Edit `~/.config/meshcore-bot/meshcore-bot.env`. All features default to off.
With none enabled the bot exits before opening a connection.

| Variable | Default | Meaning |
|---|---|---|
| `UPSTREAM` | `127.0.0.1:5000` | Mux TCP address |
| `LOG_MESSAGES` | `false` | Write channel text, sender, timestamp, path and available SNR to the journal |
| `LOG_DIRECT_MESSAGES` | `false` | Write private text and sender key prefixes to the journal |
| `TEST_BOT` | `false` | Transmit automatic replies, including for queued messages |
| `TEST_BOT_CHANNEL` | `#test` | Exact name of an existing radio channel |
| `TEST_BOT_LOCATION` | unset | Optional bot latitude,longitude in decimal degrees for distance replies |
| `TEST_BOT_ADVERT_TTL` | `0s` | Maximum signed advert age for distance lookup. Use `24h` to enable or `0s` to disable. |
| `TEST_BOT_FROM` | unset | Origin label on every reply, e.g. `SJC` gives `📡 Copy @[Alice] from SJC!` even without GPS. |
| `TEST_BOT_DISTANCE_SUFFIX` | unset | Text after a measured distance, e.g. `"to SJC"` gives `📍 4.3 mi to SJC`. Omitted when distance is unknown. |
| `TEST_BOT_DELAY` | `0s` | Randomize the delay between this duration and twice its value. For example, `2s` waits 2–4 seconds. Maximum setting is `10s`. |
| `TEST_BOT_COOLDOWN` | `30s` | Minimum time between reply attempts across all senders |

The bot accepts plain channel messages such as `Alice: tEsT`, ignoring
case and surrounding whitespace in the body. It checks the channel slot
before sending and skips its own display name. Sender names are unauthenticated.
A typical reply is `📡 Copy @[Pollo Farmer]! 🔁 2 hops 📶 +11.5 dB ⏱️ ~2.2s`.
Include GPS in the message body, e.g. `test 40.7128,-74.0060`. The pair can
also follow a newline or a `📍`, `GPS:` or `geo:` marker after `test`. With
both locations available, the bot includes the great-circle distance
rounded to one decimal, e.g. `📍 4.3 mi` before the signal reading. It never sends its coordinates,
but repeated distance queries can reveal its approximate location. Channel
logging includes the sender's original text, including any GPS coordinates.

With `TEST_BOT_ADVERT_TTL` enabled and a bot location set, a bare `test`
uses the last signed advert for a unique, exact sender name. This is an
estimate because the name in a channel message is unauthenticated and
the sender may have moved. Coordinates in a test take precedence.
A newer advert without GPS clears the previous distance. Unknown, expired
and ambiguous distances are omitted. The bot passively listens for adverts
without syncing contacts. It keeps up to 2,048 public keys, names, advert
timestamps and rounded distances in memory. Restarting clears the cache.

The channel frame supplies a hop count but no repeater IDs.
The estimate measures message age at the bot, including queue delay and
clock differences. Sender timestamps have one-second resolution. Missing
or future timestamps omit the timer. SNR describes the last RF hop and
appears only when the message includes it. The bot requests
V3 frames for SNR and also understands legacy text frames. The radio's
protocol version setting is shared with other clients.

```sh
systemctl --user enable --now meshcore-bot.service
journalctl --user -u meshcore-bot.service -f
```

Use `systemctl --user restart meshcore-bot.service` after editing the config.
For foreground channel logging only, run `LOG_MESSAGES=true ./meshcore-bot`
with the default mux address.

### Checking delivery

The radio accepts a send command before transmitting. The bot logs an
estimated Observer packet hash for each accepted reply using the channel
key already returned by the slot lookup. Search the hash in an independent
observer to check reception. For 30 seconds or until the next reply, the bot
also watches raw RF logs for a matching relay and logs the hop count and path.
Hearing a relay confirms forwarding. Delivery to the sender is still unknown.
No local relay can also mean the radio missed a repeat. There are no
automatic retransmissions. Other clients on the same mux do not receive
a copy of locally sent channel text.

**TODO** Consider one opt-in retry if the bot hears no matching relay.
Reuse the original message and timestamp so the packet hash stays the same.
Keep single-send replies as the default.

## Optional LetsMesh observer

`meshcore-observer` connects to the mux as an independent TCP client. It
collects raw RF logs (push 0x88), without syncing messages or decrypting
channels. The radio signs a short-lived login token and the observer verifies
it against the radio public key. No key export or broker password is needed.
The mux reserves the firmware signing buffer for one client at a time.
Unrelated commands and pushes can continue during signing.

The observer's separate Go module requires Go 1.25+ and Eclipse Paho.
From the repository root, build and test it separately from the mux and bot.

```sh
(cd cmd/meshcore-observer && go test -race ./... && go build -o ../../meshcore-observer .)
install -Dm755 meshcore-observer ~/.local/bin/meshcore-observer
install -Dm644 systemd/meshcore-observer.service ~/.config/systemd/user/meshcore-observer.service
config=~/.config/meshcore-observer/meshcore-observer.env
test -e "$config" || install -Dm600 systemd/meshcore-observer.env.example "$config"
systemctl --user daemon-reload
```

Check the local radio without contacting a broker. This reads device info,
requests V3 messages, reads enabled observer metrics, verifies a test signature and waits up to one minute
for a valid RF packet. The command reads the shell environment.

```sh
UPSTREAM=127.0.0.1:5000 ~/.local/bin/meshcore-observer -check
```

**Publishing is off by default.** Enabling it sends all received RF packets
to the configured broker, including encrypted traffic, advertisements and
any location information they contain. Treat these uploads as public.
Status includes the radio public key, name, model, firmware and RF settings.
The observer does not read the bot's location configuration.

Edit `~/.config/meshcore-observer/meshcore-observer.env`. Set `OBSERVER_IATA`
to your three-letter region, for example `SJC`. Optionally set `OBSERVER_NAME`
to override the radio name. The sample uses the US LetsMesh broker over
secure WebSockets. The token audience defaults to the broker hostname.
For a compatible broker, set `MQTT_BROKER` to its `wss://` or `tls://` URL
and override `MQTT_AUDIENCE` if required. See the
[MQTT setup guide](https://github.com/meshcore-dev/meshcore-ha/blob/main/docs/docs/mqtt.md)
and [device authentication details](https://github.com/Colorado-Mesh/mesh-client/blob/main/docs/letsmesh-mqtt-auth.md).

To publish, set `OBSERVER_ENABLED=true` and run the following commands.

```sh
systemctl --user enable --now meshcore-observer.service
journalctl --user -u meshcore-observer.service -f
```

The observer publishes QoS 0 packets under `meshcore/<IATA>/<PUBLIC_KEY>/packets`
and retained status under the sibling `status` topic every five minutes,
with an offline last will. It reconnects to refresh credentials every
55 minutes. While the broker is unavailable, the in-memory queue holds
256 frames and drops new arrivals when full. Restarting loses queued frames.
To stop uploads, use `systemctl --user disable --now meshcore-observer.service`.

### Observer metrics

With reporting enabled, the observer reads three statistics groups from
companion protocol v8 or later on MQTT connection and every five minutes.
The retained online status includes a numeric `stats` object using the
[meshcoretomqtt field names](https://github.com/Cisien/meshcoretomqtt/blob/main/bridge/serial_connection.py).

| Fields | Meaning |
|---|---|
| `battery_mv`, `uptime_secs` | Battery millivolts and device uptime in seconds |
| `debug_flags`, `queue_len` | Firmware error bits and pending outbound packets |
| `noise_floor` | Radio noise floor in dBm |
| `tx_air_secs`, `rx_air_secs` | Cumulative transmit and receive airtime in seconds |
| `recv_errors` | Cumulative receive errors |

The observer sends the counters as reported by the radio. It omits unavailable
groups and keeps forwarding packets. Offline status carries no metrics.
Set `OBSERVER_METRICS=false` in the observer environment file and restart
the observer to turn off statistics collection without disabling packet uploads.
