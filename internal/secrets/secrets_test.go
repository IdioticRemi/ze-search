package secrets

import (
	"errors"
	"strings"
	"testing"
)

func TestRoundTripAndTamperDetection(t *testing.T) {
	b, err := New("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := b.Seal("ai.apiKey", []byte("sk-123"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "sk-123") {
		t.Fatal("plaintext visible in sealed value")
	}
	if pt, err := b.Open("ai.apiKey", sealed); err != nil || string(pt) != "sk-123" {
		t.Fatalf("open = %q, %v", pt, err)
	}
	if _, err := b.Open("other.field", sealed); !errors.Is(err, ErrDecrypt) {
		t.Errorf("purpose must be authenticated, got %v", err)
	}
	other, _ := New("a different secret key!!")
	if _, err := other.Open("ai.apiKey", sealed); !errors.Is(err, ErrDecrypt) {
		t.Errorf("wrong key must fail, got %v", err)
	}
	if _, err := b.Open("ai.apiKey", "v1.AAAA"); !errors.Is(err, ErrMalformed) {
		t.Errorf("truncated value: %v", err)
	}
	again, _ := b.Seal("ai.apiKey", []byte("sk-123"))
	if again == sealed {
		t.Error("nonces must differ between seals")
	}
}

func TestNoKey(t *testing.T) {
	b, err := New("")
	if err != nil || b != nil {
		t.Fatalf("empty secret should mean no box: %v %v", b, err)
	}
	if _, err := b.Seal("x", []byte("y")); !errors.Is(err, ErrNoKey) {
		t.Errorf("nil box seal: %v", err)
	}
	if _, err := New("short"); err == nil {
		t.Error("short secrets must be rejected")
	}
}
