//go:build integration

package userpassword

import (
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestHashAndVerify(t *testing.T) {
	t.Parallel()
	password := []byte("correct horse battery staple")
	hash, err := Hash(password)
	if err != nil {
		t.Fatalf("Hash() error = %v", err)
	}
	if string(password) == hash {
		t.Fatal("Hash() returned plaintext")
	}
	if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost != Cost {
		t.Fatalf("Hash() bcrypt cost = %d, %v; want %d", cost, err, Cost)
	}
	if !Verify(hash, password) {
		t.Fatal("Verify(correct) = false")
	}
	if Verify(hash, []byte("incorrect password")) {
		t.Fatal("Verify(incorrect) = true")
	}
}
