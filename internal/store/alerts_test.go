package store

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/secrets"
)

const (
	canaryWatchQuery = "canary-watched-topic-4417"
	canaryItemURL    = "https://canary-found-link.example/article"
	canaryItemTitle  = "CanaryFoundTitle"
)

func openAlertStore(t *testing.T, dir, secret string) *Store {
	t.Helper()
	st := open(t, dir)
	box, err := secrets.New(secret)
	if err != nil {
		t.Fatal(err)
	}
	st.SetSecretBox(box)
	return st
}

// assertNoPlaintext scans every file in dir (DB, WAL, SHM) for the canaries.
func assertNoPlaintext(t *testing.T, dir string, canaries ...string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, c := range canaries {
			if bytes.Contains(b, []byte(c)) {
				t.Errorf("%s contains plaintext %q", filepath.Base(path), c)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func seedAlert(t *testing.T, st *Store, userID int64) api.Watch {
	t.Helper()
	ctx := context.Background()
	w, err := st.CreateWatch(ctx, userID, WatchDef{Query: canaryWatchQuery, Vertical: api.VerticalNews})
	if err != nil {
		t.Fatal(err)
	}
	recs, err := st.DueWatches(ctx, time.Now().Add(time.Minute), 10, 10)
	if err != nil || len(recs) != 1 {
		t.Fatalf("due = %d, %v", len(recs), err)
	}
	ok, err := st.CommitWatchRun(ctx, recs[0], WatchRunResult{
		State:     WatchState{Seen: []string{"seen-id-1"}, Baselined: []int64{7}},
		Status:    api.WatchStatusOK,
		RanAt:     time.Now(),
		NextRunAt: time.Now().Add(24 * time.Hour),
		NewItems:  []WatchItemPayload{{Title: canaryItemTitle, URL: canaryItemURL, Host: "canary-found-link.example"}},
	})
	if err != nil || !ok {
		t.Fatalf("commit = %v, %v", ok, err)
	}
	return w
}

func TestAlertsAreSealedAtRestInNoneMode(t *testing.T) {
	dir := t.TempDir()
	st := openAlertStore(t, dir, testMasterKey)
	seedAlert(t, st, OwnerID)
	st.Close()
	assertNoPlaintext(t, dir, canaryWatchQuery, canaryItemURL, canaryItemTitle, "seen-id-1")

	// A different ZE_SECRET_KEY can't read them (and says so instead of
	// returning garbage).
	other := openAlertStore(t, dir, "a-completely-different-secret-key")
	defer other.Close()
	if _, err := other.Watches(context.Background(), OwnerID); !errors.Is(err, secrets.ErrDecrypt) {
		t.Fatalf("wrong key read = %v", err)
	}
}

func TestAlertsSurviveKeyModeCutover(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	legacy := openAlertStore(t, dir, testMasterKey)
	w := seedAlert(t, legacy, OwnerID)
	paused, err := legacy.CreateWatch(ctx, OwnerID, WatchDef{Query: "second topic", Vertical: api.VerticalWeb})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.SetWatchPaused(ctx, OwnerID, paused.ID, true); err != nil {
		t.Fatal(err)
	}
	legacy.Close()

	st, boot, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey})
	if err != nil {
		t.Fatal(err)
	}
	if !boot.MigratedFromLegacy {
		t.Fatalf("not migrated: %+v", boot)
	}
	got, err := st.Watches(ctx, OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != w.ID || got[0].Query != canaryWatchQuery || got[0].Vertical != api.VerticalNews || !got[1].Paused {
		t.Fatalf("migrated watches = %+v", got)
	}
	items, err := st.AlertItems(ctx, OwnerID, 0, false, 0, 10)
	if err != nil || len(items.Items) != 1 || items.Items[0].URL != canaryItemURL || items.Unread != 1 {
		t.Fatalf("migrated items = %+v, %v", items, err)
	}
	// Dedup state is carried too, so the first key-mode run doesn't re-baseline.
	if _, err := st.RequestWatchCheck(ctx, OwnerID, w.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE profiles SET key_verifier = 'claimed' WHERE user_id = ?`, OwnerID); err != nil {
		t.Fatal(err)
	}
	recs, err := st.DueWatches(ctx, time.Now().Add(time.Minute), 10, 10)
	if err != nil || len(recs) != 1 || len(recs[0].State.Seen) != 1 || recs[0].State.Baselined[0] != 7 {
		t.Fatalf("migrated state = %+v, %v", recs, err)
	}
	st.Close()
	assertNoPlaintext(t, dir, canaryWatchQuery, canaryItemURL, canaryItemTitle)
}

func TestAlertsCutoverFailsClosedOnWrongLegacyKey(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	legacy := openAlertStore(t, dir, "legacy-secret-that-was-rotated-away")
	seedAlert(t, legacy, OwnerID)
	legacy.Close()
	if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey}); !errors.Is(err, ErrWrongSecretKey) {
		t.Fatalf("cutover with undecryptable alerts = %v, want ErrWrongSecretKey", err)
	}
	// Still a usable none-mode store afterwards.
	again := openAlertStore(t, dir, "legacy-secret-that-was-rotated-away")
	defer again.Close()
	if got, err := again.Watches(ctx, OwnerID); err != nil || len(got) != 1 {
		t.Fatalf("legacy store after failed cutover: %d, %v", len(got), err)
	}
}
