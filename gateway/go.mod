module github.com/baldaworks/balda/gateway

go 1.27.5

require (
	github.com/mattn/go-colorable v0.1.16 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

require (
	github.com/baldaworks/balda/api v0.0.0
	github.com/google/uuid v1.6.0
	github.com/rs/zerolog v1.35.1
)

replace github.com/baldaworks/balda/api => ../api
