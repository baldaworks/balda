//go:build integration

package session

import adksession "google.golang.org/adk/v2/session"

func testRuntimeService(ts testRuntimeValueProvider) adksession.Service {
	value, _ := ts.runtimeValue()
	return value.runtime.SessionSvc
}
