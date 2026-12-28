package session

import (
	"context"
	"os"
	"path/filepath"
)

type cleanupWorkspaceFixture struct {
	root         string
	ensureResult EnsureWorkspaceResult
	cleaned      string
	deleted      string
}

func (w *cleanupWorkspaceFixture) CanonicalWorkspaceDir(key string) string {
	return filepath.Join(w.root, key)
}

func (w *cleanupWorkspaceFixture) ForceRemountCanonicalWorkspace(context.Context, string, string) (EnsureWorkspaceResult, error) {
	return w.ensureResult, nil
}

func (w *cleanupWorkspaceFixture) EnsureWorkspace(context.Context, string, string, string) (EnsureWorkspaceResult, error) {
	return w.ensureResult, nil
}

func (*cleanupWorkspaceFixture) Import(context.Context, string) error                 { return nil }
func (*cleanupWorkspaceFixture) Export(context.Context, string, string, string) error { return nil }

func (w *cleanupWorkspaceFixture) CleanupWorkspace(_ context.Context, path string) error {
	w.cleaned = path
	return os.RemoveAll(path)
}

func (w *cleanupWorkspaceFixture) DeleteBranch(_ context.Context, branchName string) error {
	w.deleted = branchName
	return nil
}
