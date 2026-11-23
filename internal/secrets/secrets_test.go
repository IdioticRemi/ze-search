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

func TestKeyringDerivationSeparationAndAAD(t *testing.T) {
	master := "k9xQ2mP7vL4nR8wT1yB6cF3hJ5dS0aZ9uE4iO7pW2qX"
	kr, err := NewKeyring(master)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewKeyring("too-short-secret-20c"); err == nil {
		t.Fatal("expected short master key to fail")
	}
	if _, err := NewKeyring("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); err == nil {
		t.Fatal("expected low-entropy master key to fail")
	}

	key, err := GenerateBearerKey()
	if err != nil || len(key) != BearerKeyLen || !ValidBearerKey(key) {
		t.Fatalf("generated key=%q len=%d valid=%v err=%v", key, len(key), ValidBearerKey(key), err)
	}
	if ValidBearerKey(key+"=") || ValidBearerKey(key[:42]) {
		t.Fatal("non-canonical bearer keys must fail validation")
	}

	// Domain separation: the same raw token produces distinct verifiers per class.
	vProfile := kr.ProfileKeyVerifier(key)
	vMgmt := kr.ManagementKeyVerifier(key)
	vPSess := kr.ProfileSessionVerifier(key)
	vMSess := kr.ManagementSessionVerifier(key)
	vOwner, _ := kr.ClaimVerifier(ClaimKindOwner, key)
	vInvite, _ := kr.ClaimVerifier(ClaimKindInvite, key)
	vRecover, _ := kr.ClaimVerifier(ClaimKindRecovery, key)
	all := []string{vProfile, vMgmt, vPSess, vMSess, vOwner, vInvite, vRecover}
	seen := map[string]bool{}
	for _, v := range all {
		if seen[v] || v == "" || v == key {
			t.Fatalf("verifier collision or leak: %q", v)
		}
		seen[v] = true
	}

	// Per-profile sealing binds profileID, recordKind and recordID.
	pidA, err := GenerateProfileID()
	if err != nil || !ValidProfileID(pidA) {
		t.Fatalf("pidA=%q err=%v", pidA, err)
	}
	// Non-canonical trailing base32 bits (last char 'b' has bit 0 set in unused 2-bit tail) must be rejected.
	if ValidProfileID("prf_aaaaaaaaaaaaaaaaaaaaaaaaab") {
		t.Fatal("non-canonical trailing bits in profile ID must be rejected")
	}
	pidB, _ := GenerateProfileID()
	ct, err := kr.ProfileSeal(pidA, "lens", "42", []byte("secret-domains"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ct, "secret-domains") {
		t.Fatal("plaintext leaked in ciphertext")
	}
	if pt, err := kr.ProfileOpen(pidA, "lens", "42", ct); err != nil || string(pt) != "secret-domains" {
		t.Fatalf("open=%q err=%v", pt, err)
	}
	if _, err := kr.ProfileOpen(pidB, "lens", "42", ct); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("other profile must fail decrypt, got %v", err)
	}
	if _, err := kr.ProfileOpen(pidA, "bang", "42", ct); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong record kind must fail decrypt, got %v", err)
	}
	if _, err := kr.ProfileOpen(pidA, "lens", "43", ct); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong record id must fail decrypt, got %v", err)
	}

	// Sentinel verification fails with a different master key.
	sentinel, err := kr.SealSentinel()
	if err != nil {
		t.Fatal(err)
	}
	if err := kr.VerifySentinel(sentinel); err != nil {
		t.Fatalf("verify sentinel: %v", err)
	}
	other, _ := NewKeyring("Z8yW7vU6tS5rQ4pO3nM2lK1jI0hG9fE8dC7bA6zY5xW")
	if err := other.VerifySentinel(sentinel); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong master key should fail sentinel, got %v", err)
	}
}
