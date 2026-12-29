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
| `TEST_BOT_FROM` | unset | Origin label on every reply, e.g. `SJC` gives `📡 Copy @[Alice] from SJC!` even without GPS. |
| `TEST_BOT_DISTANCE_SUFFIX` | unset | Text after a measured distance, e.g. `"to SJC"` gives `📍 4.3 mi to SJC`. Omitted for `N/A`. |
| `TEST_BOT_COOLDOWN` | `30s` | Minimum time between reply attempts across all senders |

The bot accepts plain channel messages such as `Alice: tEsT`, ignoring
case and surrounding whitespace in the body. It checks the channel slot
before sending and skips its own display name. Sender names are unauthenticated.
A typical reply is `📡 Copy @[Pollo Farmer]! 🔁 2 hops 📍 N/A ⏱️ ~2.2s`.
Include GPS in the message body, e.g. `test 40.7128,-74.0060`. The pair can
also follow a newline or a `📍`, `GPS:` or `geo:` marker after `test`. With
both locations available, the bot replaces `📍 N/A` with the great-circle
distance in miles rounded to one decimal. It never sends its coordinates,
but repeated distance queries can reveal its approximate location. Channel
logging includes the sender's original text, including any GPS coordinates.
The channel frame supplies a hop count but no repeater IDs.
The estimate measures message age at the bot, including queue delay and
clock differences. Sender timestamps have one-second resolution. Missing
or future timestamps omit the timer. SNR remains in the logs. The bot requests
V3 frames for SNR and also understands legacy text frames. The radio's
protocol version setting is shared with other clients.

```sh
systemctl --user enable --now meshcore-bot.service
journalctl --user -u meshcore-bot.service -f
```

Use `systemctl --user restart meshcore-bot.service` after editing the config.
For foreground channel logging only, run `LOG_MESSAGES=true ./meshcore-bot`
with the default mux address.
