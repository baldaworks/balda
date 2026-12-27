//go:build integration

package session

import (
	"os"
	"testing"

	adksession "google.golang.org/adk/v2/session"
)

func TestCloseRunSessionCleansOldWorkspaceAfterModeDisabled(t *testing.T) {
	const sessionID = "sch-cccccccccccccccccccccccccccccccc"
	workingDir := t.TempDir()
	initGitRepo(t, t.Context(), workingDir)
	workspaces := &cleanupWorkspaceFixture{root: t.TempDir()}
	path := workspaces.CanonicalWorkspaceDir(sessionID)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	service := adksession.InMemoryService()
	if _, err := service.Create(t.Context(), &adksession.CreateRequest{
		AppName: baldaRuntimeAppName, UserID: "schedule-user", SessionID: sessionID,
	}); err != nil {
		t.Fatal(err)
	}
	manager := &Manager{
		agentBuilder: &archiveBuilder{service: service}, workspaces: workspaces, workingDir: workingDir,
	}
	if err := manager.CloseRunSession(t.Context(), sessionID, "schedule-user"); err != nil {
		t.Fatal(err)
	}
	if workspaces.deleted != "norma/balda/"+sessionID {
		t.Fatalf("old workspace branch was not deleted: %q", workspaces.deleted)
	}
	if workspaces.cleaned != path {
		t.Fatalf("old workspace was not cleaned: %q", workspaces.cleaned)
	}
}
