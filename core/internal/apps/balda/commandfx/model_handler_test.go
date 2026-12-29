//go:build unit || (!integration && !e2e)

package commandfx

import (
	"context"
	"reflect"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/modelapp"
	"github.com/baldaworks/go-actorlayer"
	actortransport "github.com/baldaworks/go-actorlayer/transport"
)

type noopModelDispatcher struct{}

func (*noopModelDispatcher) Dispatch(context.Context, actorlayer.Envelope) (*actortransport.DispatchReceipt, error) {
	return &actortransport.DispatchReceipt{}, nil
}

func TestNewModelHandlerRegistersCanonicalName(t *testing.T) {
	handler := newModelHandler(modelParams{})
	if handler == nil || handler.Name() != "model" {
		t.Fatalf("newModelHandler() = %#v", handler)
	}
}

func TestNewModelHandlerWiresServiceRegistryAndDispatcher(t *testing.T) {
	service := modelapp.New(nil, nil)
	registry := deliveryfmt.NewStructuredRegistry()
	dispatcher := &noopModelDispatcher{}
	handler := newModelHandler(modelParams{Models: service, Registry: registry, Dispatcher: dispatcher})
	if handler == nil || handler.Name() != "model" {
		t.Fatalf("newModelHandler() = %#v", handler)
	}
	value := reflect.ValueOf(handler).Elem()
	for _, fieldName := range []string{"inspector", "models", "registry", "dispatcher"} {
		field := value.FieldByName(fieldName)
		if !field.IsValid() || field.IsNil() {
			t.Fatalf("model handler field %q is not wired", fieldName)
		}
	}
}
