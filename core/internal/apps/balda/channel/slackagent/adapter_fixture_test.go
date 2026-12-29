package slackagent

import (
	"github.com/baldaworks/balda/core/internal/apps/balda/attachment"
	"github.com/rs/zerolog"
)

func newTestAdapter(client MessageClient, cfg AdapterConfig) *Adapter {
	return NewAdapter(client, nil, attachment.Limits{}, zerolog.Nop(), cfg)
}

const (
	testChatPostMessagePath = "/chat.postMessage"
	testHelloText           = "hello"
	testStreamMessageTS     = "1782234987.693923"
	testThreadTS            = "1782234671.392669"
)
