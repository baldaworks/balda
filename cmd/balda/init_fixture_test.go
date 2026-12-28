package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
)

func setWorkingDir(t *testing.T) string {
	t.Helper()
	workingDir := t.TempDir()
	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("get wd: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(prevWD)
	})
	if err := os.Chdir(workingDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	return workingDir
}

func setDetectedBinaries(t *testing.T, binaries ...string) {
	t.Helper()
	prevLookPath := baldaInitLookPath
	t.Cleanup(func() {
		baldaInitLookPath = prevLookPath
	})

	present := make(map[string]struct{}, len(binaries))
	for _, name := range binaries {
		present[strings.TrimSpace(name)] = struct{}{}
	}
	baldaInitLookPath = func(file string) (string, error) {
		if _, ok := present[file]; ok {
			return "/usr/bin/" + file, nil
		}
		return "", fmt.Errorf("%s not found", file)
	}
}

func setDetectedBaseBranch(t *testing.T, branch string, branchErr error) {
	t.Helper()
	prev := baldaInitCurrentBranch
	t.Cleanup(func() {
		baldaInitCurrentBranch = prev
	})
	baldaInitCurrentBranch = func(string) (string, error) {
		return branch, branchErr
	}
}

func setBaldaInitBotIdentityLoader(t *testing.T, loader func(context.Context, string) (botIdentity, error)) {
	t.Helper()
	prev := baldaInitLoadBotIdentity
	t.Cleanup(func() {
		baldaInitLoadBotIdentity = prev
	})
	baldaInitLoadBotIdentity = loader
}
