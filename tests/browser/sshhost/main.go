// Command sshhost supplies an authentication-only loopback endpoint for browser:ssh.
package main

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"os"
	"time"

	"golang.org/x/crypto/ssh"
)

func main() {
	input := bufio.NewScanner(os.Stdin)
	if !input.Scan() {
		return
	}
	der, err := base64.StdEncoding.DecodeString(input.Text())
	check(err)
	public, err := x509.ParsePKIXPublicKey(der)
	check(err)
	allowed, err := ssh.NewPublicKey(public)
	check(err)
	_, key, err := ed25519.GenerateKey(nil)
	check(err)
	host, err := ssh.NewSignerFromKey(key)
	check(err)
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(meta ssh.ConnMetadata, candidate ssh.PublicKey) (*ssh.Permissions, error) {
			if meta.User() != "fixture" || !bytes.Equal(candidate.Marshal(), allowed.Marshal()) {
				return nil, errors.New("denied")
			}
			return nil, nil
		},
	}
	cfg.AddHostKey(host)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	check(err)
	defer listener.Close()
	check(json.NewEncoder(os.Stdout).Encode(map[string]any{
		"port": listener.Addr().(*net.TCPAddr).Port, "fingerprint": ssh.FingerprintSHA256(host.PublicKey()),
	}))
	go func() {
		input.Scan()
		_ = listener.Close()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		server, channels, requests, err := ssh.NewServerConn(conn, cfg)
		if err == nil {
			go ssh.DiscardRequests(requests)
			for channel := range channels {
				_ = channel.Reject(ssh.Prohibited, "login only")
			}
			_ = server.Close()
		}
		_ = conn.Close()
	}
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
