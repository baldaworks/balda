//go:build unit || (!integration && !e2e)

package mcpfx

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/baldaworks/balda/core/internal/apps/balda/mcpruntime"
	"github.com/baldaworks/balda/core/internal/apps/balda/runtimecatalogcmd"
	"github.com/baldaworks/runtime/v2/mcpregistry"
)

func TestStdioLaunchResolvesHostPATHAndRelativeChildPaths(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	t.Chdir(root)
	directory := filepath.Join(root, "tools")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	name, err := filepath.Rel(directory, executable)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(executable))
	for _, command := range []string{filepath.Base(executable), name, executable} {
		gotDir, gotExecutable, err := resolveStdioLaunch(command, "tools")
		if err != nil || gotDir != directory || gotExecutable != executable {
			t.Fatalf("launch resolution drifted from direct os/exec: %q -> %q, %q, %v", command, gotDir, gotExecutable, err)
		}
	}
}

func TestStdioProjectionRejectsInvalidDirectoryAndEmptyCommand(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	file := filepath.Join(directory, "not-directory")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ command, directory string }{
		{executable, filepath.Join(directory, "missing")},
		{executable, file},
		{"", directory},
	} {
		registry := mcpregistry.New(nil)
		projector, err := NewRegistryProjector(registry)
		if err != nil {
			t.Fatal(err)
		}
		key := mcpruntime.InstanceKey{Source: runtimecatalogcmd.SourceID{Kind: runtimecatalogcmd.SourceKindManagedMCP}, Name: "bad-launch"}
		if _, err := projector.Project(t.Context(), key, mcpruntime.LaunchConfig{Transport: transportStdio, Command: test.command, WorkingDir: test.directory}); err == nil {
			t.Fatal("invalid native launch silently projected or fell back")
		}
		if _, found := registry.Get(RegistryID(key)); found {
			t.Fatal("failed launch changed the provider registry")
		}
	}
}
