//go:build unit || (!integration && !e2e)

package session

import (
	"reflect"
	"testing"

	"github.com/baldaworks/runtime/v2/agentproduct"
)

func TestColdGetSessionInfoDoesNotOpenRuntimeOrInspectModelControl(t *testing.T) {
	f := newInspectModelFixture(t, agentproduct.SessionControlSnapshot{
		Status: agentproduct.ControlReady, CurrentModel: "model-1",
		Models: []agentproduct.ModelDescriptor{{ID: "model-1"}},
	})
	info, err := f.manager.GetSessionInfo(t.Context(), f.record.SessionID)
	if err != nil {
		t.Fatalf("GetSessionInfo() error = %v", err)
	}
	if info.SessionID != f.record.SessionID || info.ProviderID != "provider" ||
		info.Status != sessionStatusPersisted || info.Recovery != runtimeRecoveryReady ||
		info.ActiveModel != "" || info.ActiveModelKind != "" ||
		info.RequestedModel == nil || *info.RequestedModel != publicationOriginalModel {
		t.Fatalf("cold session info = %+v", info)
	}
	inspect, validate, change := f.control.counts()
	if inspect != 0 || validate != 0 || change != 0 {
		t.Fatalf("cold metadata read called model control: inspect=%d validate=%d change=%d", inspect, validate, change)
	}
	if len(f.runtimeManager.unpublishedRequests) != 0 || f.builder.openRuntimeSessionCalls != 0 ||
		len(f.hooks.events) != 0 || f.manager.activeTopicSession(f.record.SessionID) != nil {
		t.Fatalf("cold metadata read opened runtime: requests=%d opens=%d hooks=%d",
			len(f.runtimeManager.unpublishedRequests), f.builder.openRuntimeSessionCalls, len(f.hooks.events))
	}
	if calls := f.operations.callOrder(); len(calls) != 0 {
		t.Fatalf("cold metadata read mutated runtime journal: %v", calls)
	}
	if stored := f.storedRecord(); !reflect.DeepEqual(stored, f.record) {
		t.Fatalf("cold metadata read changed durable record: %+v", stored)
	}
}
