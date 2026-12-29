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
