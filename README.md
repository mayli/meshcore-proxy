# MeshCore TCP multiplexer

Share one WiFi companion radio among TCP clients. This branch uses Go 1.23+
and the standard library. The Python proxy on `main` also supports serial,
BLE, channel virtualization and decoded event logs.

```sh
go build -o meshcore-mux .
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
go build -o meshcore-mux .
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
