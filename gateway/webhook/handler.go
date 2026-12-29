// Package webhook handles incoming webhook HTTP requests and delivery receipts.
package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	webhookapi "github.com/baldaworks/balda/api/webhook"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

const ReadTimeout = 10 * time.Second

// Route binds admission to the route authorized before reading the body.
type Route struct {
	Name, Path, AuthHeader string
	AckOnDelivery          bool
	Admit                  func(ctx context.Context, requestID, body string) (webhookapi.Result, error)
}

// DeliveryReceipts reads provider receipts from the durable delivery outbox.
type DeliveryReceipts interface {
	SentFinalDelivery(ctx context.Context, jobID string) (string, bool, error)
}

type Handler struct {
	Prepare  func(context.Context, string, map[string]string) (Route, error)
	Receipts DeliveryReceipts
	Logger   zerolog.Logger
	metrics  metrics
}

const (
	statusAccepted  = "accepted"
	statusDelivered = "delivered"
	statusError     = "error"

	codeInvalidMethod       = "invalid_method"
	codeRouteNotFound       = "route_not_found"
	codeUnauthorized        = "unauthorized"
	codeInvalidPayload      = "invalid_payload"
	codeDestinationNotFound = "destination_not_found"
	codeQueueFull           = "queue_full"
	codeDispatchFailed      = "dispatch_failed"

	messageCouldNotAccept  = "could not accept request"
	messageTemporarilyBusy = "temporarily busy"
)

func (r *Handler) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(ReadTimeout))
	requestID := "inbound-" + uuid.NewString()
	if req.Method != http.MethodPost {
		r.writeError(w, requestID, &httpError{
			status:  http.StatusMethodNotAllowed,
			code:    codeInvalidMethod,
			message: messageCouldNotAccept,
		})
		return
	}

	headers := make(map[string]string, len(req.Header))
	for name, values := range req.Header {
		if len(values) > 0 {
			headers[name] = values[0]
		}
	}
	rt, err := r.Prepare(req.Context(), req.URL.Path, headers)
	if err != nil {
		r.writeIngressError(w, requestID, err)
		return
	}
	// A route may use X-Request-Id as its credential. Its value must never
	// become a response ID, template input, log field, or durable admission ID.
	if !strings.EqualFold(rt.AuthHeader, "X-Request-Id") {
		if supplied := strings.TrimSpace(req.Header.Get("X-Request-Id")); supplied != "" {
			requestID = supplied
		}
	}
	defer func() { _ = req.Body.Close() }()
	bodyBytes, err := io.ReadAll(io.LimitReader(req.Body, webhookapi.MaxBodyBytes+1))
	if err == nil && len(bodyBytes) > webhookapi.MaxBodyBytes {
		err = fmt.Errorf("request body exceeds %d bytes", webhookapi.MaxBodyBytes)
	}
	if err != nil {
		r.metrics.invalid.Add(1)
		r.writeError(w, requestID, &httpError{status: http.StatusBadRequest,
			code: codeInvalidPayload, message: messageCouldNotAccept, cause: err})
		return
	}
	result, err := rt.Admit(req.Context(), requestID, string(bodyBytes))
	if err != nil {
		r.writeIngressError(w, requestID, err)
		return
	}
	r.metrics.accepted.Add(1)
	r.Logger.Info().
		Str("request_id", requestID).
		Str("route", rt.Name).
		Str("path", rt.Path).
		Str("stream", result.Stream).
		Uint64("sequence", result.Sequence).
		Str("job_id", result.JobID).
		Msg("inbound webhook accepted")

	statusCode := http.StatusAccepted
	status := statusAccepted
	providerMessageID := ""
	if rt.AckOnDelivery {
		if r.Receipts == nil || result.JobID == "" {
			r.writeError(w, requestID, &httpError{status: http.StatusServiceUnavailable, code: codeDispatchFailed, message: messageTemporarilyBusy,
				cause: fmt.Errorf("delivery receipt lookup unavailable")})
			return
		}
		var sent bool
		providerMessageID, sent, err = r.Receipts.SentFinalDelivery(req.Context(), result.JobID)
		if err != nil {
			r.writeError(w, requestID, &httpError{status: http.StatusServiceUnavailable, code: codeDispatchFailed, message: messageTemporarilyBusy, cause: err})
			return
		}
		if sent {
			statusCode = http.StatusOK
			status = statusDelivered
		}
	}
	writeJSON(w, statusCode, AcceptedResponse{
		Status:             status,
		Accepted:           true,
		RequestID:          requestID,
		MessageID:          result.MessageID,
		Duplicate:          result.Duplicate,
		JobID:              result.JobID,
		ProviderMessageID:  providerMessageID,
		DeliveryAckEnabled: rt.AckOnDelivery,
	})
}

func (r *Handler) writeIngressError(w http.ResponseWriter, requestID string, err error) {
	var response *httpError
	switch {
	case errors.Is(err, webhookapi.ErrRouteNotFound):
		r.metrics.notFound.Add(1)
		response = &httpError{status: http.StatusNotFound, code: codeRouteNotFound, message: messageCouldNotAccept, cause: err}
	case errors.Is(err, webhookapi.ErrUnauthorized):
		r.metrics.unauthorized.Add(1)
		response = &httpError{status: http.StatusUnauthorized, code: codeUnauthorized, message: messageCouldNotAccept, cause: err}
	case webhookapi.IsInvalidRequest(err):
		r.metrics.invalid.Add(1)
		response = &httpError{status: http.StatusBadRequest, code: codeInvalidPayload, message: messageCouldNotAccept, cause: err}
	case webhookapi.IsTargetNotFound(err):
		r.metrics.notFound.Add(1)
		response = &httpError{status: http.StatusNotFound, code: codeDestinationNotFound, message: messageCouldNotAccept, cause: err}
	case webhookapi.IsQueueFull(err):
		r.metrics.queueFull.Add(1)
		response = &httpError{status: http.StatusTooManyRequests, code: codeQueueFull, message: messageTemporarilyBusy, cause: err}
	default:
		r.metrics.dispatchErr.Add(1)
		response = &httpError{status: http.StatusServiceUnavailable, code: codeDispatchFailed, message: messageTemporarilyBusy, cause: err}
	}
	r.writeError(w, requestID, response)
}

type metrics struct {
	accepted     atomic.Uint64
	invalid      atomic.Uint64
	notFound     atomic.Uint64
	unauthorized atomic.Uint64
	queueFull    atomic.Uint64
	dispatchErr  atomic.Uint64
}

type AcceptedResponse struct {
	Status             string `json:"status"`
	Accepted           bool   `json:"accepted"`
	RequestID          string `json:"request_id"`
	MessageID          string `json:"message_id"`
	Duplicate          bool   `json:"duplicate,omitempty"`
	JobID              string `json:"job_id,omitempty"`
	ProviderMessageID  string `json:"provider_message_id,omitempty"`
	DeliveryAckEnabled bool   `json:"delivery_ack_enabled,omitempty"`
}

type ErrorResponse struct {
	Status    string      `json:"status"`
	RequestID string      `json:"request_id"`
	Error     ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type httpError struct {
	status  int
	code    string
	message string
	cause   error
}

func (e *httpError) Error() string {
	if e == nil {
		return ""
	}
	if e.cause != nil {
		return e.cause.Error()
	}
	return e.message
}

func (r *Handler) writeError(w http.ResponseWriter, requestID string, httpErr *httpError) {
	if httpErr == nil {
		httpErr = &httpError{
			status:  http.StatusInternalServerError,
			code:    codeDispatchFailed,
			message: messageTemporarilyBusy,
		}
	}
	if httpErr.status >= http.StatusInternalServerError {
		r.Logger.Error().
			Str("request_id", requestID).
			Str("code", httpErr.code).
			Err(httpErr.cause).
			Msg("inbound webhook request failed")
	} else if httpErr.status >= http.StatusBadRequest {
		r.Logger.Warn().
			Str("request_id", requestID).
			Str("code", httpErr.code).
			Err(httpErr.cause).
			Msg("inbound webhook request rejected")
	}

	writeJSON(w, httpErr.status, ErrorResponse{
		Status:    statusError,
		RequestID: requestID,
		Error: ErrorDetail{
			Code:    httpErr.code,
			Message: httpErr.message,
		},
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
