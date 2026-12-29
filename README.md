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

- The radio has no request IDs. One command runs at a time. Only the sender
  gets the reply, including the full contact stream and self telemetry.
  Other pushes go to everyone. Reboot expects no reply.
- The radio has one destructive message queue. A waiting notification triggers
  a drain for connected clients. Each client syncs independently from its own
  inbox. With nobody connected, messages stay on the radio until a later sync
  or waiting notification.
- Each inbox retains the newest 512 messages in memory. A client that falls
  behind by 512 outbound frames is disconnected. Disconnecting discards its
  inbox. There is no replay.
- On radio failure or 10 seconds without an expected reply frame, the proxy
  closes all active clients and retries the radio every two seconds. Clients
  must reconnect. This prevents late replies from crossing sessions.

Run `go test -race ./...` for simulated radio and client tests.
