package session

import (
	"context"
)

const (
	ensureTestUserID = "tg-101"
	ensureTestAuthor = "user"
)

type mutationRecordingWorkspace struct {
	mutations int
	result    EnsureWorkspaceResult
}

func (m *mutationRecordingWorkspace) CanonicalWorkspaceDir(string) string { return "workspace" }
func (m *mutationRecordingWorkspace) ForceRemountCanonicalWorkspace(context.Context, string, string) (EnsureWorkspaceResult, error) {
	m.mutations++
	return EnsureWorkspaceResult{}, nil
}
func (m *mutationRecordingWorkspace) EnsureWorkspace(context.Context, string, string, string) (EnsureWorkspaceResult, error) {
	m.mutations++
	return m.result, nil
}

func (m *mutationRecordingWorkspace) Import(context.Context, string) error { m.mutations++; return nil }
func (m *mutationRecordingWorkspace) Export(context.Context, string, string, string) error {
	m.mutations++
	return nil
}
func (m *mutationRecordingWorkspace) CleanupWorkspace(context.Context, string) error {
	m.mutations++
	return nil
}
func (m *mutationRecordingWorkspace) DeleteBranch(context.Context, string) error {
	m.mutations++
	return nil
}
