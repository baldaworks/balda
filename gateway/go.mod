module github.com/baldaworks/balda/gateway

go 1.27.5

require (
	github.com/klauspost/compress v1.18.5 // indirect
	github.com/mattn/go-colorable v0.1.16 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/nats-io/nkeys v0.4.15 // indirect
	github.com/nats-io/nuid v1.0.1 // indirect
	golang.org/x/crypto v0.49.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

require (
	github.com/baldaworks/balda/api v0.0.0
	github.com/google/uuid v1.6.0
	github.com/nats-io/nats.go v1.52.0
	github.com/rs/zerolog v1.35.1
	golang.org/x/time v0.16.0
)

replace github.com/baldaworks/balda/api => ../api
