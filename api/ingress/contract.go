// Package ingress defines the Gateway-to-Core protocol.
package ingress

import (
	"net/http"
	"time"

	"github.com/baldaworks/balda/api/webhook"
)

type Operation string

const (
	Ready    Operation = "ready"
	Prepare  Operation = "prepare"
	Admit    Operation = "admit"
	Callback Operation = "callback"
	History  Operation = "history"
)

type Request struct {
	ID                            string
	Deadline                      time.Time
	Op                            Operation
	Path, Query, JobID, RequestID string
	Headers                       http.Header
	Body                          []byte
	Version                       uint64
}

type Response struct {
	Status        int
	AuthHeader    string
	AckOnDelivery bool
	Version       uint64
	Result        webhook.Result
	Delivered     bool
	ProviderID    string
	ContentType   string
	Body          []byte
}

type Job struct {
	ID        string    `json:"job_id"`
	State     string    `json:"state"`
	Delivery  string    `json:"delivery_state"`
	Requested time.Time `json:"requested"`
}
