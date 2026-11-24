package secrets

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const (
	// MinMasterKeyLen is the minimum length of ZE_SECRET_KEY in key mode.
	MinMasterKeyLen = 32
	// MinMasterKeyDistinctBytes rejects trivially repetitive secrets.
	MinMasterKeyDistinctBytes = 10

	// BearerKeyBytes is the byte length of generated account, management,
	// session and claim tokens (32 bytes = 43 base64url chars without padding).
	BearerKeyBytes = 32
	// BearerKeyLen is the exact canonical encoded length of a 32-byte key.
	BearerKeyLen = 43

	prefixV2 = "v2."
	hkdfSalt = "ze-search-hkdf-v2"

	sentinelPurpose = "v2|meta|master-sentinel"
	sentinelValue   = "ze-search-master-key-v2-ok"
)

// ClaimKind identifies the domain separation label for one-time claims.
const (
	ClaimKindOwner    = "owner_claim"
	ClaimKindInvite   = "invite"
	ClaimKindRecovery = "recovery"
)

var (
	ErrWeakMasterKey = errors.New("ZE_SECRET_KEY must be a high-entropy secret of at least 32 characters (e.g. `openssl rand -base64 32`)")
	ErrUnknownClaim  = errors.New("unknown claim kind")
)

var profileIDEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// ValidateMasterKey checks that secret meets the minimum length and entropy
// requirements for ZE_AUTH=key mode.
func ValidateMasterKey(secret string) error {
	if secret == "" {
		return ErrNoKey
	}
	if len(secret) < MinMasterKeyLen {
		return ErrWeakMasterKey
	}
	var seen [256]bool
	distinct := 0
	for i := 0; i < len(secret); i++ {
		if !seen[secret[i]] {
			seen[secret[i]] = true
			distinct++
		}
	}
	if distinct < MinMasterKeyDistinctBytes {
		return ErrWeakMasterKey
	}
	return nil
}

// Keyring holds HKDF-SHA-256 derived subkeys for ZE_AUTH=key mode. Every
// credential class and encryption domain uses its own purpose-separated subkey.
type Keyring struct {
	profileKeyMAC        []byte
	managementKeyMAC     []byte
	profileSessionMAC    []byte
	managementSessionMAC []byte
	ownerClaimMAC        []byte
	inviteClaimMAC       []byte
	recoveryClaimMAC     []byte
	installBox           *Box
	mgmtDeliveryBox      *Box
	sentinelBox          *Box
	profileRootKey       []byte
}

// NewKeyring validates masterSecret and derives all versioned subkeys via HKDF-SHA-256.
func NewKeyring(masterSecret string) (*Keyring, error) {
	if err := ValidateMasterKey(masterSecret); err != nil {
		return nil, err
	}
	ikm := []byte(masterSecret)
	salt := []byte(hkdfSalt)
	derive := func(info string) ([]byte, error) {
		return hkdf.Key(sha256.New, ikm, salt, info, 32)
	}

	var err error
	k := &Keyring{}
	if k.profileKeyMAC, err = derive("ze-search/v2/auth/profile-key-verifier"); err != nil {
		return nil, err
	}
	if k.managementKeyMAC, err = derive("ze-search/v2/auth/management-key-verifier"); err != nil {
		return nil, err
	}
	if k.profileSessionMAC, err = derive("ze-search/v2/auth/profile-session-verifier"); err != nil {
		return nil, err
	}
	if k.managementSessionMAC, err = derive("ze-search/v2/auth/management-session-verifier"); err != nil {
		return nil, err
	}
	if k.ownerClaimMAC, err = derive("ze-search/v2/auth/claim/owner"); err != nil {
		return nil, err
	}
	if k.inviteClaimMAC, err = derive("ze-search/v2/auth/claim/invite"); err != nil {
		return nil, err
	}
	if k.recoveryClaimMAC, err = derive("ze-search/v2/auth/claim/recovery"); err != nil {
		return nil, err
	}
	installKey, err := derive("ze-search/v2/seal/install-config")
	if err != nil {
		return nil, err
	}
	if k.installBox, err = newBoxWithPrefix(installKey, prefixV2); err != nil {
		return nil, err
	}
	deliveryKey, err := derive("ze-search/v2/seal/management-delivery")
	if err != nil {
		return nil, err
	}
	if k.mgmtDeliveryBox, err = newBoxWithPrefix(deliveryKey, prefixV2); err != nil {
		return nil, err
	}
	sentinelKey, err := derive("ze-search/v2/seal/master-sentinel")
	if err != nil {
		return nil, err
	}
	if k.sentinelBox, err = newBoxWithPrefix(sentinelKey, prefixV2); err != nil {
		return nil, err
	}
	if k.profileRootKey, err = derive("ze-search/v2/seal/profile-root"); err != nil {
		return nil, err
	}
	return k, nil
}

// GenerateBearerKey returns 32 cryptographically random bytes encoded as
// unpadded base64url (43 case-sensitive characters).
func GenerateBearerKey() (string, error) {
	var buf [BearerKeyBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

// ValidBearerKey reports whether s is a canonical 43-character unpadded
// base64url encoding of 32 bytes.
func ValidBearerKey(s string) bool {
	if len(s) != BearerKeyLen {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(raw) != BearerKeyBytes {
		return false
	}
	return base64.RawURLEncoding.EncodeToString(raw) == s
}

// GenerateProfileID returns an independent random, non-secret management handle
// (`prf_` followed by 26 lowercase base32 characters = 128 bits of entropy).
func GenerateProfileID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return "prf_" + profileIDEncoding.EncodeToString(buf[:]), nil
}

// ValidProfileID reports whether id has the expected canonical non-secret profile handle format.
func ValidProfileID(id string) bool {
	rest, ok := strings.CutPrefix(id, "prf_")
	if !ok || len(rest) != 26 {
		return false
	}
	raw, err := profileIDEncoding.DecodeString(rest)
	if err != nil || len(raw) != 16 {
		return false
	}
	return profileIDEncoding.EncodeToString(raw) == rest
}

func macVerifier(key []byte, value string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(value))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (k *Keyring) ProfileKeyVerifier(rawKey string) string {
	return macVerifier(k.profileKeyMAC, rawKey)
}

func (k *Keyring) ManagementKeyVerifier(rawKey string) string {
	return macVerifier(k.managementKeyMAC, rawKey)
}

func (k *Keyring) ProfileSessionVerifier(rawToken string) string {
	return macVerifier(k.profileSessionMAC, rawToken)
}

func (k *Keyring) ManagementSessionVerifier(rawToken string) string {
	return macVerifier(k.managementSessionMAC, rawToken)
}

func (k *Keyring) ClaimVerifier(kind, rawToken string) (string, error) {
	switch kind {
	case ClaimKindOwner:
		return macVerifier(k.ownerClaimMAC, rawToken), nil
	case ClaimKindInvite:
		return macVerifier(k.inviteClaimMAC, rawToken), nil
	case ClaimKindRecovery:
		return macVerifier(k.recoveryClaimMAC, rawToken), nil
	default:
		return "", fmt.Errorf("%w: %q", ErrUnknownClaim, kind)
	}
}

// SealSentinel creates the master-key verification sentinel stored in store_meta.
func (k *Keyring) SealSentinel() (string, error) {
	return k.sentinelBox.Seal(sentinelPurpose, []byte(sentinelValue))
}

// VerifySentinel checks that the database's sentinel matches this Keyring's master key.
func (k *Keyring) VerifySentinel(sealed string) error {
	pt, err := k.sentinelBox.Open(sentinelPurpose, sealed)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(pt, []byte(sentinelValue)) != 1 {
		return ErrDecrypt
	}
	return nil
}

// SealManagementDelivery seals the pending one-time pickup copy of the install
// management key under its dedicated delivery subkey.
func (k *Keyring) SealManagementDelivery(rawKey string) (string, error) {
	return k.mgmtDeliveryBox.Seal("v2|management|delivery", []byte(rawKey))
}

// OpenManagementDelivery decrypts the pending one-time pickup copy of the
// install management key.
func (k *Keyring) OpenManagementDelivery(sealed string) (string, error) {
	pt, err := k.mgmtDeliveryBox.Open("v2|management|delivery", sealed)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}

// InstallBox returns the v2 Box used for installation-owned secrets (e.g. AI API key).
func (k *Keyring) InstallBox() *Box { return k.installBox }

// InstallSeal encrypts installation-owned mutable configuration bound to recordKind and recordID.
func (k *Keyring) InstallSeal(recordKind, recordID string, plaintext []byte) (string, error) {
	aad := "v2|install|" + recordKind + "|" + recordID
	return k.installBox.Seal(aad, plaintext)
}

// InstallOpen decrypts installation-owned mutable configuration.
func (k *Keyring) InstallOpen(recordKind, recordID, sealed string) ([]byte, error) {
	aad := "v2|install|" + recordKind + "|" + recordID
	return k.installBox.Open(aad, sealed)
}

func (k *Keyring) profileBox(profileID string) (*Box, error) {
	if !ValidProfileID(profileID) {
		return nil, fmt.Errorf("invalid profile id")
	}
	key, err := hkdf.Key(sha256.New, k.profileRootKey, []byte("ze-search-profile-v2"), "ze-search/v2/profile/"+profileID, 32)
	if err != nil {
		return nil, err
	}
	return newBoxWithPrefix(key, prefixV2)
}

// ProfileSeal encrypts a personal record under a key derived from the master
// secret and the non-secret profileID (independent of the login key), binding
// format version, profileID, recordKind and stable recordID as associated data.
func (k *Keyring) ProfileSeal(profileID, recordKind, recordID string, plaintext []byte) (string, error) {
	b, err := k.profileBox(profileID)
	if err != nil {
		return "", err
	}
	aad := "v2|profile|" + profileID + "|" + recordKind + "|" + recordID
	return b.Seal(aad, plaintext)
}

// ProfileOpen decrypts a personal record produced by ProfileSeal.
func (k *Keyring) ProfileOpen(profileID, recordKind, recordID, sealed string) ([]byte, error) {
	b, err := k.profileBox(profileID)
	if err != nil {
		return nil, err
	}
	aad := "v2|profile|" + profileID + "|" + recordKind + "|" + recordID
	return b.Open(aad, sealed)
}
