package deliveryworkflow

import (
	"context"
	"errors"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/deliverycmd"
	"github.com/baldaworks/balda/core/internal/apps/balda/deliveryfmt"
	"github.com/baldaworks/balda/core/internal/apps/balda/questioncmd"
	"github.com/baldaworks/go-actorlayer"
)

const testProviderMessageID = "message-42"

type recordingFormattedDispatcher struct {
	deliveries []Delivery
}

func (d *recordingFormattedDispatcher) Dispatch(_ context.Context, delivery Delivery) (deliverycmd.Result, error) {
	d.deliveries = append(d.deliveries, delivery)
	return deliverycmd.Result{ProviderMessageID: testProviderMessageID}, nil
}

type workflowTestFormatter struct {
	name       deliveryfmt.Name
	resultName deliveryfmt.Name
	err        error
}

func (f workflowTestFormatter) Name() deliveryfmt.Name { return f.name }

func (f workflowTestFormatter) Format(text string) (deliveryfmt.Message, error) {
	if f.err != nil {
		return deliveryfmt.Message{}, f.err
	}
	name := f.resultName
	if name == "" {
		name = f.name
	}
	return deliveryfmt.Message{Name: name, Text: "formatted:" + text, PlainFallback: text}, nil
}

func workflowTestRegistry(t *testing.T, formatter workflowTestFormatter, registerRoute bool) *deliveryfmt.Registry {
	t.Helper()
	routes := []deliveryfmt.Route{}
	if registerRoute {
		routes = append(routes, deliveryfmt.Route{Transport: deliveryfmt.TransportTelegram, DeliveryFormat: deliveryfmt.DeliveryFormatRichMarkdown, RegisteredName: deliveryfmt.NameTelegramRichMarkdown})
	}
	registry, err := deliveryfmt.NewRegistry(
		[]deliveryfmt.Format{{Name: deliveryfmt.NameTelegramRichMarkdown, Instructions: "Use rich Markdown.", Example: "**Hello**"}},
		[]deliveryfmt.FormatterRegistration{{Name: deliveryfmt.NameTelegramRichMarkdown, Formatter: formatter}},
		routes,
	)
	if err != nil {
		t.Fatalf("NewRegistry() error = %v", err)
	}
	return registry
}

type failingDeliveryDispatcher struct {
	calls int
	err   error
}

func (d *failingDeliveryDispatcher) Dispatch(context.Context, Delivery) (deliverycmd.Result, error) {
	d.calls++
	if d.err != nil {
		return deliverycmd.Result{}, d.err
	}
	return deliverycmd.Result{}, errors.New("ephemeral delivery rejected")
}

type testQuestionBinder struct {
	questionID string
	ref        questioncmd.DeliveryRef
}

func (*testQuestionBinder) DeliveryState(context.Context, string) (string, bool, error) {
	return questioncmd.StatusPending, true, nil
}

func (*testQuestionBinder) FailedDeliveryContinuation(context.Context, string) (actorlayer.Envelope, bool, error) {
	return actorlayer.Envelope{}, false, nil
}

func (*testQuestionBinder) FailDelivery(context.Context, string, questioncmd.Failure) (actorlayer.Envelope, bool, error) {
	return actorlayer.Envelope{}, false, nil
}

func (b *testQuestionBinder) BindDelivery(_ context.Context, questionID string, ref questioncmd.DeliveryRef) error {
	b.questionID = questionID
	b.ref = ref
	return nil
}
