//go:build e2e

package natsbus

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/execution"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

// TestGatewayJetStreamRoundTrip exercises the broker assumptions in ADR 0006.
// The server is local to this test, but the gateway has an independent connection.
func TestGatewayJetStreamRoundTrip(t *testing.T) {
	core := StartTestRuntime(t, execution.Config{}).Bus
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	connect := func() (*nats.Conn, jetstream.JetStream) {
		t.Helper()
		client, err := nats.Connect(core.embedded.Server.ClientURL(), nats.Name("gateway"))
		require.NoError(t, err)
		t.Cleanup(client.Close)
		js, err := jetstream.New(client)
		require.NoError(t, err)
		return client, js
	}
	conn, gateway := connect()
	inbound := gatewayTestStream(t, core.js, "BALDA_GATEWAY_IN", "balda.gateway.in.v1.*.*")
	outbound := gatewayTestStream(t, core.js, "BALDA_GATEWAY_OUT", "balda.gateway.out.v1.*.*")
	results := gatewayTestStream(t, core.js, "BALDA_GATEWAY_RESULT", "balda.gateway.result.v1.*.*")

	// The same provider update ID is independent across two integrations.
	const first = "842efdf7-b88d-47bf-8c06-26d215d70665"
	const second = "968f125d-6a94-4ac8-b4ca-5a1ef0019261"
	for _, id := range []string{first, second} {
		subject := "balda.gateway.in.v1.telegram." + id
		update := []byte(`{"revision":1,"update_id":42,"text":"hello"}`)
		for _, duplicate := range []bool{false, true} {
			ack, err := gateway.Publish(ctx, subject, update, jetstream.WithExpectStream("BALDA_GATEWAY_IN"),
				jetstream.WithMsgID("telegram/"+id+"/update/42"))
			require.NoError(t, err)
			require.Equal(t, duplicate, ack.Duplicate)
		}
		event, err := inbound.Next(jetstream.FetchMaxWait(2 * time.Second))
		require.NoError(t, err)
		require.Equal(t, subject, event.Subject())
		require.JSONEq(t, string(update), string(event.Data()))
		require.NoError(t, event.DoubleAck(ctx))
	}

	// A publisher acknowledgement is not evidence of a provider delivery.
	key := "telegram/" + first + "/answer/42"
	command := []byte(`{"revision":1,"text":"reply"}`)
	_, err := core.js.Publish(ctx, "balda.gateway.out.v1.telegram."+first, command,
		jetstream.WithExpectStream("BALDA_GATEWAY_OUT"), jetstream.WithMsgID(key))
	require.NoError(t, err)
	info, err := results.Info(ctx)
	require.NoError(t, err)
	require.Zero(t, info.NumPending)

	openOutbox := func(js jetstream.JetStream) jetstream.Consumer {
		t.Helper()
		consumer, err := js.Consumer(ctx, "BALDA_GATEWAY_OUT", "BALDA_GATEWAY_OUT_WORKER")
		require.NoError(t, err)
		return consumer
	}
	pending, err := openOutbox(gateway).Next(jetstream.FetchMaxWait(2 * time.Second))
	require.NoError(t, err)
	require.Equal(t, key, pending.Headers().Get(nats.MsgIdHdr))
	conn.Close() // crash before the provider call and before the consumer ack

	_, replacement := connect()
	retry, err := openOutbox(replacement).Next(jetstream.FetchMaxWait(4 * time.Second))
	require.NoError(t, err)
	meta, err := retry.Metadata()
	require.NoError(t, err)
	require.Greater(t, meta.NumDelivered, uint64(1))
	require.Equal(t, key, retry.Headers().Get(nats.MsgIdHdr))
	require.JSONEq(t, string(command), string(retry.Data()))

	// The gateway must publish the receipt before settling the command.
	type receipt struct {
		DeliveryKey string             `json:"delivery_key"`
		Revision    uint64             `json:"revision"`
		Result      deliverycmd.Result `json:"result"`
	}
	sent := receipt{DeliveryKey: key, Revision: 1, Result: deliverycmd.Result{ProviderMessageID: "1001"}}
	data, err := json.Marshal(sent)
	require.NoError(t, err)
	_, err = replacement.Publish(ctx, "balda.gateway.result.v1.telegram."+first, data,
		jetstream.WithExpectStream("BALDA_GATEWAY_RESULT"), jetstream.WithMsgID(key+"/sent"))
	require.NoError(t, err)
	require.NoError(t, retry.DoubleAck(ctx))
	result, err := results.Next(jetstream.FetchMaxWait(2 * time.Second))
	require.NoError(t, err)
	var got receipt
	require.NoError(t, json.Unmarshal(result.Data(), &got))
	require.Equal(t, sent, got)
	require.NoError(t, result.DoubleAck(ctx))
	for _, consumer := range []jetstream.Consumer{inbound, outbound, results} {
		state, err := consumer.Info(ctx)
		require.NoError(t, err)
		require.Zero(t, state.NumPending)
		require.Zero(t, state.NumAckPending)
	}
}

func gatewayTestStream(t *testing.T, js jetstream.JetStream, name, subject string) jetstream.Consumer {
	t.Helper()
	stream, err := js.CreateStream(t.Context(), jetstream.StreamConfig{
		Name: name, Subjects: []string{subject}, Retention: jetstream.WorkQueuePolicy,
		Storage: jetstream.FileStorage, Discard: jetstream.DiscardNew, MaxBytes: 1 << 20,
	})
	require.NoError(t, err)
	consumer, err := stream.CreateConsumer(t.Context(), jetstream.ConsumerConfig{
		Durable: name + "_WORKER", AckPolicy: jetstream.AckExplicitPolicy, AckWait: time.Second,
	})
	require.NoError(t, err)
	return consumer
}
