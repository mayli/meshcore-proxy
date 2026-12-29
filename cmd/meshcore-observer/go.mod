module github.com/mayli/meshcore-proxy/cmd/meshcore-observer

go 1.25.0

require (
	github.com/eclipse/paho.mqtt.golang v1.5.2
	github.com/gorilla/websocket v1.5.3
	github.com/mayli/meshcore-proxy v0.0.0
)

require (
	golang.org/x/net v0.55.0 // indirect
	golang.org/x/sync v0.19.0 // indirect
)

replace github.com/mayli/meshcore-proxy => ../..
