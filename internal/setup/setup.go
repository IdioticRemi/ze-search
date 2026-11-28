// Package setup manages first-run setup links and sessions.
//
// Setup is pending while the setup file exists in the data directory. The
// server creates it on a fresh data directory before the database exists and
// deletes it when setup completes, so existing installs never enter setup.
//
// A printed link token works once: opening it swaps it for a session token,
// which the browser keeps in a cookie and which survives restarts. Only
// SHA-256 hashes of either token are stored.
package setup

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/IdioticRemi/ze-search/internal/secrets"
)

// Filename is the setup marker and token verifier inside ZE_DATA_DIR.
const Filename = "ze-search.setup"

const (
	// LinkTTL bounds how long a printed setup link can be opened.
	LinkTTL = time.Hour
	// SessionTTL bounds a browser setup session. It outlives a restart to add
	// ZE_SECRET_KEY / ZE_PUBLIC_URL, so the open tab keeps working.
	SessionTTL = 24 * time.Hour
)

var (
	ErrNotPending   = errors.New("setup is not in progress")
	ErrInvalidToken = errors.New("invalid setup token")
	ErrExpiredToken = errors.New("setup token expired")
)

type file struct {
	LinkHash         string `json:"linkHash,omitempty"`
	LinkExpiresAt    int64  `json:"linkExpiresAt,omitempty"`
	SessionHash      string `json:"sessionHash,omitempty"`
	SessionExpiresAt int64  `json:"sessionExpiresAt,omitempty"`
	// PublicURL is the origin the link was printed for; a different one on
	// restart means the open tab can't continue, so a new link is printed.
	PublicURL string `json:"publicUrl,omitempty"`
}

func path(dataDir string) string { return filepath.Join(dataDir, Filename) }

// Pending reports whether the setup file exists.
func Pending(dataDir string) (bool, error) {
	_, err := os.Stat(path(dataDir))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func read(dataDir string) (file, error) {
	b, err := os.ReadFile(path(dataDir))
	if errors.Is(err, fs.ErrNotExist) {
		return file{}, ErrNotPending
	}
	if err != nil {
		return file{}, err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return file{}, fmt.Errorf("read %s: %w", Filename, err)
	}
	return f, nil
}

func write(dataDir string, f file) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dataDir, Filename+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path(dataDir))
}

// Status describes the current setup file for startup messages.
type Status struct {
	LinkValid        bool // an unopened, unexpired link exists
	SessionValid     bool // a browser session exists and hasn't expired
	PublicURL        string
	LinkExpiresAt    time.Time
	SessionExpiresAt time.Time
}

// Current reports the setup file's state at now.
func Current(dataDir string, now time.Time) (Status, error) {
	f, err := read(dataDir)
	if err != nil {
		return Status{}, err
	}
	return Status{
		LinkValid:        f.LinkHash != "" && now.Before(time.Unix(f.LinkExpiresAt, 0)),
		SessionValid:     f.SessionHash != "" && now.Before(time.Unix(f.SessionExpiresAt, 0)),
		PublicURL:        f.PublicURL,
		LinkExpiresAt:    time.Unix(f.LinkExpiresAt, 0).UTC(),
		SessionExpiresAt: time.Unix(f.SessionExpiresAt, 0).UTC(),
	}, nil
}

// IssueLink creates or replaces the setup link for publicURL and ends any
// browser session. The caller decides whether setup may start.
func IssueLink(dataDir, publicURL string, now time.Time) (string, time.Time, error) {
	token, err := secrets.GenerateBearerKey()
	if err != nil {
		return "", time.Time{}, err
	}
	exp := now.Add(LinkTTL).UTC().Truncate(time.Second)
	if err := write(dataDir, file{LinkHash: hash(token), LinkExpiresAt: exp.Unix(), PublicURL: publicURL}); err != nil {
		return "", time.Time{}, err
	}
	return token, exp, nil
}

// OpenLink consumes a link token and returns a new session token. A second
// use of the same link fails, as does any earlier session.
func OpenLink(dataDir, linkToken string, now time.Time) (string, time.Time, error) {
	f, err := read(dataDir)
	if err != nil {
		return "", time.Time{}, err
	}
	if err := check(f.LinkHash, f.LinkExpiresAt, linkToken, now); err != nil {
		return "", time.Time{}, err
	}
	session, err := secrets.GenerateBearerKey()
	if err != nil {
		return "", time.Time{}, err
	}
	exp := now.Add(SessionTTL).UTC().Truncate(time.Second)
	f.LinkHash, f.LinkExpiresAt = "", 0
	f.SessionHash, f.SessionExpiresAt = hash(session), exp.Unix()
	if err := write(dataDir, f); err != nil {
		return "", time.Time{}, err
	}
	return session, exp, nil
}

// VerifySession checks a session token. It reads the file every time, so
// `ze-search setup link` ends open sessions immediately.
func VerifySession(dataDir, sessionToken string, now time.Time) error {
	f, err := read(dataDir)
	if err != nil {
		return err
	}
	return check(f.SessionHash, f.SessionExpiresAt, sessionToken, now)
}

func check(wantHash string, expiresAt int64, token string, now time.Time) error {
	if wantHash == "" || !secrets.ValidBearerKey(token) ||
		subtle.ConstantTimeCompare([]byte(hash(token)), []byte(wantHash)) != 1 {
		return ErrInvalidToken
	}
	if !now.Before(time.Unix(expiresAt, 0)) {
		return ErrExpiredToken
	}
	return nil
}

// Finish ends setup by removing the setup file.
func Finish(dataDir string) error {
	err := os.Remove(path(dataDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func hash(token string) string {
	sum := sha256.Sum256([]byte("ze-search setup token v1:" + token))
	return hex.EncodeToString(sum[:])
}
