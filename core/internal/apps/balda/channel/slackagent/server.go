package slackagent

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/authpayload"
	"github.com/baldaworks/balda/core/internal/apps/balda/commandcmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/turncmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/usercmd"
	"github.com/rs/zerolog"
)

const (
	webhookMaxBodyBytes       = 1 << 20
	webhookReadHeaderTimeout  = 5 * time.Second
	webhookReadTimeout        = 10 * time.Second
	webhookWriteTimeout       = 10 * time.Second
	webhookIdleTimeout        = 30 * time.Second
	webhookProcessingTimeout  = 5 * time.Minute
	commandProcessingTimeout  = 2500 * time.Millisecond
	webhookMaxConcurrentTasks = 16
	signatureVersion          = "v0"
)

// HTTPCallbackReadTimeout preserves the standalone Slack request read limit.
const HTTPCallbackReadTimeout = webhookReadTimeout

// HTTPCallbackWriteTimeout preserves the standalone Slack response write limit.
const HTTPCallbackWriteTimeout = webhookWriteTimeout

type Config struct {
	Enabled       bool
	ListenAddr    string
	EventsPath    string
	CommandsPath  string
	SigningSecret string
	Scope         *ConnectionScope
}

type Server struct {
	inboundProcessor InboundProcessor
	turnCanceller    TurnCanceller
	commandHandler   commandcmd.Ingress
	commands         *commandcmd.Registry
	bindings         BindingAdmitter
	bindingClient    *Client
	config           Config
	logger           zerolog.Logger

	server     *http.Server
	ln         net.Listener
	processSem chan struct{}
	processWG  sync.WaitGroup
}

// HTTPCallbacks exposes the existing checked handlers to a shared listener.
type HTTPCallbacks struct {
	Events             http.Handler
	Commands           http.Handler
	EventsLegacyPath   string
	CommandsLegacyPath string
}

type InboundProcessor interface {
	ProcessInbound(ctx context.Context, envelope IngressEnvelope) (turncmd.InboundSettlement, error)
}

type TurnCanceller interface {
	CancelTurn(ctx context.Context, stopped SessionStopped) error
}

func NewServer(processor InboundProcessor, canceller TurnCanceller, commandHandler commandcmd.Ingress, commands *commandcmd.Registry, config Config, logger zerolog.Logger) *Server {
	return &Server{
		inboundProcessor: processor,
		turnCanceller:    canceller,
		commandHandler:   commandHandler,
		commands:         commands,
		config:           config,
		logger:           logger.With().Str("component", "balda.channel.slackagent").Logger(),
		processSem:       make(chan struct{}, webhookMaxConcurrentTasks),
	}
}

func (h *Server) Start(ctx context.Context) error { return h.onStart(ctx) }
func (h *Server) Stop(ctx context.Context) error  { return h.onStop(ctx) }

func (h *Server) onStart(context.Context) error {
	if !h.config.Enabled {
		h.logger.Debug().Msg("slackagent disabled; skipping server start")
		return nil
	}
	handler, eventsPath, commandsPath, err := h.httpHandler()
	if err != nil {
		return err
	}
	listenAddr := strings.TrimSpace(h.config.ListenAddr)
	if listenAddr == "" {
		listenAddr = ":8092"
	}
	h.server = &http.Server{
		Addr:              listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: webhookReadHeaderTimeout,
		ReadTimeout:       webhookReadTimeout,
		WriteTimeout:      webhookWriteTimeout,
		IdleTimeout:       webhookIdleTimeout,
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return fmt.Errorf("listen slackagent endpoint on %q: %w", listenAddr, err)
	}
	h.ln = ln
	go func() {
		h.logger.Info().Str("addr", listenAddr).Str("events_path", eventsPath).Str("commands_path", commandsPath).Msg("slackagent http server starting")
		if err := h.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			h.logger.Error().Err(err).Msg("slackagent http server error")
		}
	}()
	return nil
}

func (h *Server) httpHandler() (http.Handler, string, string, error) {
	callbacks, err := h.callbackHandlers()
	if err != nil {
		return nil, "", "", err
	}
	mux := http.NewServeMux()
	mux.Handle(callbacks.EventsLegacyPath, callbacks.Events)
	mux.Handle(callbacks.CommandsLegacyPath, callbacks.Commands)
	return mux, callbacks.EventsLegacyPath, callbacks.CommandsLegacyPath, nil
}

// HTTPCallbacks returns no handlers when Slack Agent HTTP ingress is disabled.
func (h *Server) HTTPCallbacks() (HTTPCallbacks, error) {
	if !h.config.Enabled {
		return HTTPCallbacks{}, nil
	}
	return h.callbackHandlers()
}

func (h *Server) callbackHandlers() (HTTPCallbacks, error) {
	eventsPath, err := normalizePath(h.config.EventsPath, "/slack/agent/events")
	if err != nil {
		return HTTPCallbacks{}, err
	}
	commandsPath, err := normalizePath(h.config.CommandsPath, "/slack/commands")
	if err != nil {
		return HTTPCallbacks{}, err
	}
	if eventsPath == commandsPath {
		return HTTPCallbacks{}, fmt.Errorf("slack agent events and commands paths must differ")
	}
	return HTTPCallbacks{
		Events:             http.HandlerFunc(h.handleEvents),
		Commands:           http.HandlerFunc(h.handleCommands),
		EventsLegacyPath:   eventsPath,
		CommandsLegacyPath: commandsPath,
	}, nil
}

func (h *Server) onStop(ctx context.Context) error {
	if h.server == nil {
		return nil
	}
	if err := h.server.Shutdown(ctx); err != nil {
		return fmt.Errorf("shutdown slackagent server: %w", err)
	}
	done := make(chan struct{})
	go func() {
		h.processWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for slackagent processing: %w", ctx.Err())
	}
}

func (h *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	body, ok := h.readAndVerifyRequest(w, r)
	if !ok {
		return
	}
	env, err := DecodeIngressEnvelope(body, time.Now())
	if err != nil {
		h.logger.Warn().Err(err).Msg("failed to decode slackagent event payload")
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if env.Type == "url_verification" {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(env.Challenge))
		return
	}
	release, ok := h.acquireProcessSlot()
	if !ok {
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	defer release()
	if !env.IgnoreEvent && h.config.Scope != nil {
		if !h.config.Scope.admit(w, r.Context(), &env.Locator) {
			return
		}
		if env.Stopped != nil || !authpayload.Contains(env.Chat.Text) {
			if _, allowed := h.config.Scope.access(w, r.Context(), env.Locator, env.Subject); !allowed {
				return
			}
		}
		env.Chat.Locator = env.Locator
		if env.Chat.QuestionReply != nil {
			env.Chat.QuestionReply.SessionID = env.Locator.SessionID
		}
		if env.Stopped != nil {
			env.Stopped.Locator = env.Locator
		}
	}
	settlement, err := h.processEvent(context.WithoutCancel(r.Context()), env)
	if err != nil && settlement.Outcome == turncmd.InboundRetry {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (h *Server) handleCommands(w http.ResponseWriter, r *http.Request) {
	body, ok := h.readAndVerifyRequest(w, r)
	if !ok {
		return
	}
	request, err := decodeCommandRequestWithRegistry(body, h.commands)
	if err != nil {
		if errors.Is(err, errUnsupportedCommand) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(commandUsage()))
			return
		}
		h.logger.Warn().Err(err).Msg("failed to decode slack command payload")
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	release, ok := h.acquireProcessSlot()
	if !ok {
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	defer release()
	deadline := time.Now().Add(commandProcessingTimeout)
	checkCtx, cancelCheck := context.WithDeadline(r.Context(), deadline)
	defer cancelCheck()
	if h.config.Scope != nil && !h.config.Scope.admit(w, checkCtx, &request.Payload.Locator) {
		return
	}
	if request.Payload.Name == "start" || authpayload.Contains(request.Payload.Args) {
		response := "Open Backoffice Access to generate an account invitation for this Slack workspace."
		if request.Payload.Name == "start" && authpayload.Contains(request.Payload.Args) {
			response = h.consumeBinding(checkCtx, usercmd.BindingProof{Payload: request.Payload.Args, Principal: request.Payload.Principal, Direct: request.Payload.Conversation.Direct, Locator: request.Payload.Locator, Provenance: "slack-signed-command"})
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(response))
		return
	}
	if h.config.Scope != nil {
		access, allowed := h.config.Scope.access(w, checkCtx, request.Payload.Locator, request.Payload.Principal)
		if !allowed {
			return
		}
		request.Payload.Access = access
	}
	if h.commandHandler == nil {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithDeadline(context.WithoutCancel(r.Context()), deadline)
	defer cancel()
	request.InvocationID = slackCommandInvocationID(r.Header.Get("X-Slack-Request-Timestamp"), body)
	if err := h.commandHandler.PublishCommand(ctx, request); err != nil {
		h.logger.Warn().Err(err).Str("command", request.Payload.Name).Msg("failed to publish slack command")
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func slackCommandInvocationID(timestamp string, body []byte) string {
	material := append([]byte("slackagent/slash/v1\x00"+strings.TrimSpace(timestamp)+"\x00"), body...)
	sum := sha256.Sum256(material)
	return "slackagent:command:" + hex.EncodeToString(sum[:])
}

func (h *Server) readAndVerifyRequest(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return nil, false
	}
	defer func() { _ = r.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(r.Body, webhookMaxBodyBytes+1))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return nil, false
	}
	if len(body) > webhookMaxBodyBytes {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	if err := verifySignature(strings.TrimSpace(h.config.SigningSecret), r.Header.Get("X-Slack-Request-Timestamp"), r.Header.Get("X-Slack-Signature"), body, time.Now()); err != nil {
		h.logger.Warn().Err(err).Msg("slackagent signature verification failed")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return nil, false
	}
	return body, true
}

func (h *Server) acquireProcessSlot() (func(), bool) {
	if h.processSem == nil {
		return func() {}, true
	}
	select {
	case h.processSem <- struct{}{}:
		return func() { <-h.processSem }, true
	default:
		return nil, false
	}
}

func (h *Server) processEvent(requestCtx context.Context, env IngressEnvelope) (turncmd.InboundSettlement, error) {
	ctx, cancel := context.WithTimeout(requestCtx, webhookProcessingTimeout)
	defer cancel()
	if env.IgnoreEvent {
		return terminalInbound(), nil
	}
	if env.Stopped != nil {
		if h.turnCanceller == nil {
			return retryInbound(), fmt.Errorf("slackagent turn canceller is required")
		}
		if err := h.turnCanceller.CancelTurn(ctx, *env.Stopped); err != nil {
			h.logger.Warn().Err(err).Str("address_key", env.Stopped.Locator.AddressKey).Msg("failed to cancel slackagent turn")
			return retryInbound(), err
		}
		return terminalInbound(), nil
	}
	if authpayload.Contains(env.Chat.Text) {
		response := h.consumeBinding(ctx, usercmd.BindingProof{Payload: env.Chat.Text, Principal: env.Subject, DisplayName: env.InitiatorUserID, Direct: env.Chat.Direct, Locator: env.Locator, Provenance: "slack-signed-event"})
		if env.Chat.Direct && h.bindingClient != nil {
			address, _, err := DecodeLocator(env.Locator)
			if err != nil {
				return terminalInbound(), nil
			}
			if _, err := h.bindingClient.PostMessage(ctx, address.ConversationID, "", response, false); err != nil {
				return retryInbound(), fmt.Errorf("send binding outcome: %w", err)
			}
		}
		return terminalInbound(), nil
	}
	if h.inboundProcessor == nil {
		return retryInbound(), fmt.Errorf("slackagent inbound processor is required")
	}
	settlement, err := h.inboundProcessor.ProcessInbound(ctx, env)
	if err != nil {
		h.logger.Warn().Err(err).Str("session_id", env.Locator.SessionID).Msg("failed to process slackagent inbound event")
	}
	return settlement, err
}

func normalizePath(path string, fallback string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return fallback, nil
	}
	if !strings.HasPrefix(trimmed, "/") {
		return "", fmt.Errorf("slack path %q must start with /", path)
	}
	return trimmed, nil
}

func verifySignature(secret, timestamp, signature string, body []byte, now time.Time) error {
	trimmedSecret := strings.TrimSpace(secret)
	if trimmedSecret == "" {
		return fmt.Errorf("slack signing secret is required")
	}
	ts, err := strconv.ParseInt(strings.TrimSpace(timestamp), 10, 64)
	if err != nil {
		return fmt.Errorf("invalid slack request timestamp")
	}
	requestTime := time.Unix(ts, 0)
	if now.Sub(requestTime) > 5*time.Minute || requestTime.Sub(now) > 5*time.Minute {
		return fmt.Errorf("stale slack request timestamp")
	}
	base := signatureVersion + ":" + strings.TrimSpace(timestamp) + ":" + string(body)
	mac := hmac.New(sha256.New, []byte(trimmedSecret))
	_, _ = mac.Write([]byte(base))
	expected := signatureVersion + "=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(strings.TrimSpace(signature))) {
		return fmt.Errorf("slack request signature mismatch")
	}
	return nil
}

func terminalInbound() turncmd.InboundSettlement {
	return turncmd.InboundSettlement{Outcome: turncmd.InboundTerminal}
}

func retryInbound() turncmd.InboundSettlement {
	return turncmd.InboundSettlement{Outcome: turncmd.InboundRetry}
}
