//go:build integration || e2e

package main

import (
	"testing"
)

func setBaldaAdminPasswordGenerator(t *testing.T, password string) {
	t.Helper()
	previous := baldaGenerateAdminPassword
	t.Cleanup(func() { baldaGenerateAdminPassword = previous })
	baldaGenerateAdminPassword = func() ([]byte, error) { return []byte(password), nil }
}
