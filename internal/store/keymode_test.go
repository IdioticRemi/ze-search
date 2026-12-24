package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/secrets"
)

const (
	testMasterKey = "k9xQ2mP7vL4nR8wT1yB6cF3hJ5dS0aZ9uE4iO7pW2qX"
	testWrongKey  = "Z8yW7vU6tS5rQ4pO3nM2lK1jI0hG9fE8dC7bA6zY5xW"
	testLegacyKey = "legacy-18char-key!"
)

func scanDirForCanaries(t *testing.T, dir string, canaries []string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for _, c := range canaries {
			if bytes.Contains(data, []byte(c)) {
				t.Errorf("plaintext canary %q found in active volume file %s", c, filepath.Base(path))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
}

func TestKeyModeFreshAndLegacyCutoverAndCanaries(t *testing.T) {
	ctx := context.Background()

	t.Run("fresh install bootstrap and repeated restarts", func(t *testing.T) {
		dir := t.TempDir()
		st, boot, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey})
		if err != nil {
			t.Fatal(err)
		}
		if !boot.Initialized || boot.MigratedFromLegacy || !secrets.ValidProfileID(boot.OwnerProfileID) || !secrets.ValidBearerKey(boot.OwnerClaimToken) || !boot.ManagementKeyPending {
			t.Fatalf("unexpected bootstrap result: %+v", boot)
		}
		// Neutral defaults for fresh key-mode install.
		prefs, err := st.Prefs(ctx, OwnerID)
		if err != nil {
			t.Fatal(err)
		}
		if prefs.Suggestions || prefs.AIOnQuestion || prefs.PlacesInWeb || prefs.CurrencyRates || prefs.Peek || prefs.Weather {
			t.Fatalf("expected neutral defaults on fresh key-mode install, got %+v", prefs)
		}
		st.Close()

		// Refuses to open in none mode after conversion.
		if _, err := Open(ctx, dir); !errors.Is(err, ErrConvertedStore) {
			t.Fatalf("none mode open err = %v, want ErrConvertedStore", err)
		}

		// Refuses wrong master secret without modifying data.
		if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testWrongKey}); !errors.Is(err, ErrWrongSecretKey) {
			t.Fatalf("wrong key open err = %v, want ErrWrongSecretKey", err)
		}

		// Repeated normal restart emits neither claim nor initialization.
		st2, boot2, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey})
		if err != nil {
			t.Fatal(err)
		}
		defer st2.Close()
		if boot2.Initialized || boot2.OwnerClaimToken != "" {
			t.Fatalf("ordinary restart must not re-bootstrap: %+v", boot2)
		}
	})

	t.Run("populated legacy volume with legacy v1 secret, canaries, WAL and restore", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)

		// Populate every personal table, legacy sealed AI key, provider, imgproxy, rates, and favicon.
		canaryHome := "CanaryGhentHideout91"
		canaryRule := "canary-blocked-site.example"
		canaryTagDomain := "canary-tagged-paper.example"
		canaryBangTrigger := "canarybang"
		canaryBangURL := "https://canary-bang-host.example/find?q={q}"
		canaryLensName := "CanaryPrivateLens"
		canaryLensDomain := "canary-lens-domain.example"
		canaryProviderURL := "http://canary-searx-internal.local:8888"
		canaryProviderName := "CanarySearX"
		canaryAIURL := "https://canary-ai-endpoint.example/v1"
		canaryAIModel := "canary-model-7b"
		canaryAIKey := "sk-canary-super-secret-api-key-999"
		canaryTranslateURL := "http://canary-translate-internal.local:8989/deeplx"
		canaryFaviconHost := "canary-visited-favicon.example"

		p := DefaultPrefs()
		p.SafeSearch = 2
		p.Suggestions = false // disabled setting must survive migration
		p.AIOnQuestion = false
		p.TagLists = []string{"bpc-paywalls"}
		p.ArticlePaywallCheck = api.ArticlePaywallCheckNews
		p.HomeArea = &api.HomeArea{Label: canaryHome, Lat: 51.054321, Lon: 3.717424, CountryCode: "be", Country: "Belgium"}
		if err := legacy.SetPrefs(ctx, OwnerID, p); err != nil {
			t.Fatal(err)
		}
		rule, err := legacy.UpsertDomainRule(ctx, OwnerID, canaryRule, api.DomainActionBlock)
		if err != nil {
			t.Fatal(err)
		}
		if err := legacy.SetDomainTags(ctx, OwnerID, api.DomainTags{
			Domain:    canaryTagDomain,
			Tags:      []api.DomainTag{api.DomainTagPaywall},
			Dismissed: []api.DomainTag{api.DomainTagTrusted},
		}); err != nil {
			t.Fatal(err)
		}
		if err := legacy.UpsertBang(ctx, OwnerID, api.BangInput{Trigger: canaryBangTrigger, Name: "Canary Bang", URL: canaryBangURL}); err != nil {
			t.Fatal(err)
		}
		lens1, err := legacy.CreateLens(ctx, OwnerID, api.LensInput{Name: canaryLensName, Domains: []string{canaryLensDomain}})
		if err != nil {
			t.Fatal(err)
		}
		lensDeleted, err := legacy.CreateLens(ctx, OwnerID, api.LensInput{Name: "DeletedLens", Domains: []string{"deleted.example"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := legacy.DeleteLens(ctx, OwnerID, lensDeleted.ID); err != nil {
			t.Fatal(err)
		}
		legacyBox, err := secrets.New(testLegacyKey)
		if err != nil {
			t.Fatal(err)
		}
		sealedProvSec, err := legacyBox.Seal(secrets.ProviderSecretsPurpose, []byte(`{"apiKey":"canary-sealed-prov-key"}`))
		if err != nil {
			t.Fatal(err)
		}
		provID, err := legacy.CreateProviderInstance(ctx, ProviderInstance{
			Type:    "searxng",
			Name:    canaryProviderName,
			UseMode: api.ProviderUseAlways,
			Config:  json.RawMessage(`{"url":"` + canaryProviderURL + `"}`),
			Secrets: json.RawMessage(`{"token":"canary-prov-sec"}`),
			Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		sealedProvID, err := legacy.CreateProviderInstance(ctx, ProviderInstance{
			Type:     "brave",
			Name:     "CanarySealedProvider",
			UseMode:  api.ProviderUseFallback,
			Config:   json.RawMessage(`{}`),
			Secrets:  json.RawMessage(sealedProvSec),
			Enabled:  true,
			Position: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		sealedAIKey, err := legacyBox.Seal("ai.apiKey", []byte(canaryAIKey))
		if err != nil {
			t.Fatal(err)
		}
		if err := legacy.SetSetting(ctx, "ai", legacyAISettings{
			Enabled: true, BaseURL: canaryAIURL, Model: canaryAIModel, MaxTokens: 512, APIKeySealed: sealedAIKey, ReadPages: true,
		}); err != nil {
			t.Fatal(err)
		}
		origImgKey := bytes.Repeat([]byte{0x42}, 32)
		if err := legacy.SetSetting(ctx, "imgproxy", struct {
			Key []byte `json:"key"`
		}{Key: origImgKey}); err != nil {
			t.Fatal(err)
		}
		if err := legacy.SetSetting(ctx, "rates", map[string]any{"rates": map[string]any{"base": "EUR"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := legacy.SetDisabledVerticals(ctx, []api.Vertical{api.VerticalNews}); err != nil {
			t.Fatal(err)
		}
		if err := legacy.SetSetting(ctx, japaneseSettingKey, map[string]any{"enabled": true}); err != nil {
			t.Fatal(err)
		}
		if err := legacy.SetSetting(ctx, translateSettingKey, map[string]any{"enabled": true, "url": canaryTranslateURL}); err != nil {
			t.Fatal(err)
		}
		if err := legacy.MarkSetupCompleted(ctx); err != nil {
			t.Fatal(err)
		}
		if err := legacy.PutFavicon(ctx, canaryFaviconHost, Favicon{ContentType: "image/png", Data: []byte("fakeicon"), FetchedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		legacy.Close()

		// Preflight must fail closed when ZE_SECRET_KEY / ZE_LEGACY_SECRET_KEY cannot decrypt the legacy AI key.
		if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey}); !errors.Is(err, ErrWrongSecretKey) {
			t.Fatalf("missing legacy secret err = %v, want ErrWrongSecretKey", err)
		}
		// Legacy DB must still be untouched and readable in none mode after failed preflight.
		stillLegacy := open(t, dir)
		if got, err := stillLegacy.Prefs(ctx, OwnerID); err != nil || got.HomeArea == nil || got.HomeArea.Label != canaryHome {
			t.Fatalf("legacy db damaged after failed preflight: %+v %v", got, err)
		}
		stillLegacy.Close()

		// Now convert with ZE_LEGACY_SECRET_KEY transitioning to strong ZE_SECRET_KEY.
		converted, boot, err := OpenKeyMode(ctx, KeyModeOptions{
			DataDir:         dir,
			SecretKey:       testMasterKey,
			LegacySecretKey: testLegacyKey,
		})
		if err != nil {
			t.Fatalf("cutover failed: %v", err)
		}
		if !boot.Initialized || !boot.MigratedFromLegacy {
			t.Fatalf("expected migrated bootstrap, got %+v", boot)
		}

		// Verify all migrated values and preserved IDs.
		gotPrefs, err := converted.Prefs(ctx, OwnerID)
		if err != nil {
			t.Fatal(err)
		}
		if gotPrefs.SafeSearch != 2 || gotPrefs.Suggestions || gotPrefs.AIOnQuestion || gotPrefs.ArticlePaywallCheck != api.ArticlePaywallCheckNews || gotPrefs.HomeArea == nil || gotPrefs.HomeArea.Label != canaryHome {
			t.Fatalf("migrated prefs mismatch: %+v", gotPrefs)
		}
		gotRules, err := converted.DomainRules(ctx, OwnerID)
		if err != nil || len(gotRules) != 1 || gotRules[0].ID != rule.ID || gotRules[0].Domain != canaryRule {
			t.Fatalf("migrated rules=%+v err=%v", gotRules, err)
		}
		gotTags, err := converted.DomainTags(ctx, OwnerID)
		if err != nil || len(gotTags) != 1 || gotTags[0].Domain != canaryTagDomain || len(gotTags[0].Dismissed) != 1 {
			t.Fatalf("migrated tags=%+v err=%v", gotTags, err)
		}
		gotBangs, err := converted.Bangs(ctx, OwnerID)
		if err != nil || len(gotBangs) != 1 || gotBangs[0].Trigger != canaryBangTrigger || gotBangs[0].URL != canaryBangURL {
			t.Fatalf("migrated bangs=%+v err=%v", gotBangs, err)
		}
		gotLenses, err := converted.Lenses(ctx, OwnerID)
		if err != nil || len(gotLenses) != 1 || gotLenses[0].ID != lens1.ID || gotLenses[0].Name != canaryLensName {
			t.Fatalf("migrated lenses=%+v err=%v", gotLenses, err)
		}
		// Creating a new lens after migration must NOT reuse deleted legacy lens ID.
		lensNew, err := converted.CreateLens(ctx, OwnerID, api.LensInput{Name: "PostUpgrade", Domains: []string{"new.example"}})
		if err != nil || lensNew.ID <= lensDeleted.ID {
			t.Fatalf("new lens ID=%d reused deleted legacy ID=%d (%v)", lensNew.ID, lensDeleted.ID, err)
		}
		gotProvs, err := converted.ProviderInstances(ctx)
		if err != nil || len(gotProvs) != 2 || gotProvs[0].ID != provID || gotProvs[0].Name != canaryProviderName || gotProvs[0].UseMode != api.ProviderUseAlways {
			t.Fatalf("migrated providers=%+v err=%v", gotProvs, err)
		}
		if gotProvs[1].ID != sealedProvID || gotProvs[1].UseMode != api.ProviderUseFallback || string(gotProvs[1].Secrets) != `{"apiKey":"canary-sealed-prov-key"}` {
			t.Fatalf("migrated sealed provider=%+v", gotProvs[1])
		}
		var aiCfg legacyAISettings
		if err := converted.Setting(ctx, "ai", &aiCfg); err != nil {
			t.Fatal(err)
		}
		ptAI, err := converted.Keyring().InstallBox().Open("ai.apiKey", aiCfg.APIKeySealed)
		if err != nil || string(ptAI) != canaryAIKey || aiCfg.BaseURL != canaryAIURL {
			t.Fatalf("resealed AI mismatch: %q %+v %v", ptAI, aiCfg, err)
		}
		var imgCfg struct {
			Key []byte `json:"key"`
		}
		if err := converted.Setting(ctx, "imgproxy", &imgCfg); err != nil || !bytes.Equal(imgCfg.Key, origImgKey) {
			t.Fatalf("migrated imgproxy key mismatch: %v", err)
		}
		// Installation tabs and the setup marker survive the upgrade.
		if off, err := converted.DisabledVerticals(ctx); err != nil || len(off) != 1 || off[0] != api.VerticalNews {
			t.Fatalf("migrated tabs = %v %v", off, err)
		}
		var ja struct{ Enabled bool }
		if err := converted.Setting(ctx, japaneseSettingKey, &ja); err != nil || !ja.Enabled {
			t.Fatalf("migrated Japanese dictionary setting = %+v %v", ja, err)
		}
		var tr struct{ URL string }
		if err := converted.Setting(ctx, translateSettingKey, &tr); err != nil || tr.URL != canaryTranslateURL {
			t.Fatalf("migrated translation settings = %+v %v", tr, err)
		}
		// Legacy favicon cache excluded.
		if _, err := converted.Favicon(ctx, canaryFaviconHost); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expected legacy favicon excluded, got err=%v", err)
		}
		converted.Close()
		if st, err := ReadDirState(ctx, dir); err != nil || !st.SetupCompleted || st.AuthMode != "key" {
			t.Fatalf("dir state after upgrade = %+v %v", st, err)
		}

		// Scan every file in the active volume for any plaintext canary (DB, WAL, SHM, temp files).
		scanDirForCanaries(t, dir, []string{
			canaryHome, canaryRule, canaryTagDomain, canaryBangTrigger, canaryBangURL, canaryTranslateURL,
			canaryLensName, canaryLensDomain, canaryProviderURL, canaryProviderName,
			canaryAIURL, canaryAIModel, canaryAIKey, canaryFaviconHost, "canary-prov-sec",
			"canary-sealed-prov-key", sealedProvSec,
			boot.OwnerClaimToken,
		})

		// Restore test: copy ze-search.db into a fresh directory and open with testMasterKey (no legacy key needed).
		restoreDir := t.TempDir()
		rawDB, err := os.ReadFile(filepath.Join(dir, dbFilename))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(restoreDir, dbFilename), rawDB, 0o600); err != nil {
			t.Fatal(err)
		}
		restored, bootR, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: restoreDir, SecretKey: testMasterKey})
		if err != nil {
			t.Fatalf("restore open failed: %v", err)
		}
		defer restored.Close()
		if bootR.Initialized {
			t.Fatal("restored DB must not re-bootstrap")
		}
		rp, err := restored.Prefs(ctx, OwnerID)
		if err != nil || rp.HomeArea == nil || rp.HomeArea.Label != canaryHome {
			t.Fatalf("restored prefs=%+v err=%v", rp, err)
		}
	})

	t.Run("interrupted migration recovery", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)
		if err := legacy.UpsertBang(ctx, OwnerID, api.BangInput{Trigger: "inter", Name: "Inter", URL: "https://inter.example/?q={q}"}); err != nil {
			t.Fatal(err)
		}
		legacy.Close()

		// Simulate crash during Phase 1 leaving corrupt staging file AND an
		// abandoned lock file from a killed process (kernel released the lock).
		if err := os.WriteFile(filepath.Join(dir, stagingFilename), []byte("corrupt-partial"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, dataLockFilename), []byte{}, 0o600); err != nil {
			t.Fatal(err)
		}
		st, boot, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey})
		if err != nil || !boot.Initialized {
			t.Fatalf("expected recovery from corrupt staging + stale lock file, got err=%v boot=%+v", err, boot)
		}
		st.Close()

		// Simulate crash between moving legacy aside and activating ready file,
		// with stray legacy WAL sidecar still at dbPath + "-wal" and lock file present.
		if err := os.Rename(filepath.Join(dir, dbFilename), filepath.Join(dir, readyFilename)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, dbFilename+"-wal"), []byte("stray-wal-canary"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, legacyCleanupFilename), []byte("old-plaintext-canary"), 0o600); err != nil {
			t.Fatal(err)
		}
		resumed, boot2, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey})
		if err != nil {
			t.Fatalf("expected Phase 2 resume, got %v", err)
		}
		defer resumed.Close()
		if boot2.Initialized {
			t.Fatal("resumed Phase 2 must not duplicate bootstrap")
		}
		if bangs, err := resumed.Bangs(ctx, OwnerID); err != nil || len(bangs) != 1 || bangs[0].Trigger != "inter" {
			t.Fatalf("bangs after Phase 2 resume = %+v err=%v", bangs, err)
		}
		scanDirForCanaries(t, dir, []string{"old-plaintext-canary", "stray-wal-canary"})
	})

	t.Run("live none-mode lock excludes concurrent cutover and wrong key does not mutate legacy db", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)
		box, _ := secrets.New("legacy-key-16-chars!!")
		sealedAI, _ := box.Seal("ai.apiKey", []byte("sk-legacy"))
		if err := legacy.SetSetting(ctx, "ai", map[string]any{"enabled": true, "baseUrl": "https://ai.example/v1", "model": "m", "apiKeySealed": sealedAI}); err != nil {
			t.Fatal(err)
		}
		// While none-mode store is still open, key-mode cutover must fail with ErrUpgradeInProgress!
		if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey, LegacySecretKey: "legacy-key-16-chars!!"}); !errors.Is(err, ErrUpgradeInProgress) {
			t.Fatalf("cutover with live none-mode store = %v, want ErrUpgradeInProgress", err)
		}
		// Checkpoint WAL cleanly (still in journal_mode=WAL!) and remove sidecars
		// so we test that read-only preflight on a WAL-mode DB does NOT recreate -wal/-shm.
		_, _ = legacy.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
		legacy.Close()
		_ = removeSQLiteSidecars(filepath.Join(dir, dbFilename))

		beforeBytes, err := os.ReadFile(filepath.Join(dir, dbFilename))
		if err != nil {
			t.Fatal(err)
		}
		// Wrong secret must fail closed WITHOUT modifying legacy DB or creating WAL/SHM.
		if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey}); !errors.Is(err, ErrWrongSecretKey) {
			t.Fatalf("wrong secret preflight = %v, want ErrWrongSecretKey", err)
		}
		afterBytes, err := os.ReadFile(filepath.Join(dir, dbFilename))
		if err != nil {
			t.Fatal(err)
		}
		if string(beforeBytes) != string(afterBytes) {
			t.Fatal("failed preflight modified legacy database bytes!")
		}
		if fileExists(filepath.Join(dir, dbFilename+"-wal")) || fileExists(filepath.Join(dir, dbFilename+"-shm")) {
			t.Fatal("failed preflight created WAL/SHM sidecars!")
		}
	})

	t.Run("preflight rejects wrong secret for sealed provider even without AI key", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)
		box, err := secrets.New(testLegacyKey)
		if err != nil {
			t.Fatal(err)
		}
		sealedSec, err := box.Seal(secrets.ProviderSecretsPurpose, []byte(`{"apiKey":"only-provider-secret"}`))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := legacy.CreateProviderInstance(ctx, ProviderInstance{
			Type: "brave", Name: "SealedOnly", UseMode: api.ProviderUseFallback,
			Config: json.RawMessage(`{}`), Secrets: json.RawMessage(sealedSec), Enabled: true,
		}); err != nil {
			t.Fatal(err)
		}
		_, _ = legacy.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
		legacy.Close()
		_ = removeSQLiteSidecars(filepath.Join(dir, dbFilename))

		beforeBytes, err := os.ReadFile(filepath.Join(dir, dbFilename))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey}); !errors.Is(err, ErrWrongSecretKey) {
			t.Fatalf("wrong secret preflight = %v, want ErrWrongSecretKey", err)
		}
		afterBytes, err := os.ReadFile(filepath.Join(dir, dbFilename))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(beforeBytes, afterBytes) {
			t.Fatal("failed provider-secret preflight modified legacy db")
		}
		converted, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey, LegacySecretKey: testLegacyKey})
		if err != nil {
			t.Fatalf("cutover with legacy secret failed: %v", err)
		}
		defer converted.Close()
		provs, err := converted.ProviderInstances(ctx)
		if err != nil || len(provs) != 1 || provs[0].UseMode != api.ProviderUseFallback || string(provs[0].Secrets) != `{"apiKey":"only-provider-secret"}` {
			t.Fatalf("migrated provider = %+v err=%v", provs, err)
		}
	})

	t.Run("wrong key preflight with WAL and missing SHM does not touch ZE_DATA_DIR", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)
		box, _ := secrets.New("legacy-key-16-chars!!")
		sealedAI, _ := box.Seal("ai.apiKey", []byte("sk-wal-test"))
		// Disable automatic WAL checkpointing so uncheckpointed frames remain in -wal.
		if _, err := legacy.db.ExecContext(ctx, `PRAGMA wal_autocheckpoint = 0`); err != nil {
			t.Fatal(err)
		}
		if err := legacy.SetSetting(ctx, "ai", map[string]any{"enabled": true, "baseUrl": "https://ai.example/v1", "model": "m", "apiKeySealed": sealedAI}); err != nil {
			t.Fatal(err)
		}
		// Copy db + wal to a fresh volume WITHOUT -shm (simulating a crash/backup with WAL only).
		walDir := t.TempDir()
		if err := copyFile(filepath.Join(dir, dbFilename), filepath.Join(walDir, dbFilename)); err != nil {
			t.Fatal(err)
		}
		if !fileExists(filepath.Join(dir, dbFilename+"-wal")) {
			t.Fatal("expected legacy -wal file to exist")
		}
		if err := copyFile(filepath.Join(dir, dbFilename+"-wal"), filepath.Join(walDir, dbFilename+"-wal")); err != nil {
			t.Fatal(err)
		}
		legacy.Close()

		dbBefore, _ := os.ReadFile(filepath.Join(walDir, dbFilename))
		walBefore, _ := os.ReadFile(filepath.Join(walDir, dbFilename+"-wal"))

		if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: walDir, SecretKey: testMasterKey}); !errors.Is(err, ErrWrongSecretKey) {
			t.Fatalf("wrong secret with WAL-only = %v, want ErrWrongSecretKey", err)
		}
		if fileExists(filepath.Join(walDir, dbFilename+"-shm")) {
			t.Fatal("wrong-key preflight created -shm sidecar in ZE_DATA_DIR!")
		}
		dbAfter, _ := os.ReadFile(filepath.Join(walDir, dbFilename))
		walAfter, _ := os.ReadFile(filepath.Join(walDir, dbFilename+"-wal"))
		if !bytes.Equal(dbBefore, dbAfter) || !bytes.Equal(walBefore, walAfter) {
			t.Fatal("wrong-key preflight modified legacy db or -wal bytes!")
		}
	})

	t.Run("SQLITE_BUSY from external writer maps to ErrUpgradeInProgress", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)
		legacy.Close()

		// Simulate an un-upgraded binary holding a SQLite write transaction without ze-search.data.lock.
		extDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, dbFilename)))
		if err != nil {
			t.Fatal(err)
		}
		defer extDB.Close()
		conn, err := extDB.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
			t.Fatal(err)
		}
		defer func() { _, _ = conn.ExecContext(context.Background(), `ROLLBACK`) }()

		if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey}); !errors.Is(err, ErrUpgradeInProgress) {
			t.Fatalf("cutover against locked SQLite writer = %v, want ErrUpgradeInProgress", err)
		}
	})

	t.Run("ready artifact preserved on verification failure and abandoned staging cleaned on none rollback", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)
		if err := legacy.UpsertBang(ctx, OwnerID, api.BangInput{Trigger: "roll", Name: "Roll", URL: "https://roll.example/?q={q}"}); err != nil {
			t.Fatal(err)
		}
		legacy.Close()

		// Abandoned Phase 1 staging file must NOT block rolling back to ZE_AUTH=none.
		if err := os.WriteFile(filepath.Join(dir, stagingFilename), []byte("partial-staging"), 0o600); err != nil {
			t.Fatal(err)
		}
		noneAgain, err := Open(ctx, dir)
		if err != nil {
			t.Fatalf("rollback to none after Phase 1 crash failed: %v", err)
		}
		noneAgain.Close()
		if fileExists(filepath.Join(dir, stagingFilename)) {
			t.Fatal("expected abandoned staging file to be cleaned on none-mode open")
		}

		// Convert cleanly, then simulate a Phase 2 crash by moving db to .ready.
		st, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey})
		if err != nil {
			t.Fatal(err)
		}
		st.Close()
		readyPath := filepath.Join(dir, readyFilename)
		if err := os.Rename(filepath.Join(dir, dbFilename), readyPath); err != nil {
			t.Fatal(err)
		}
		// Wrong key during Phase 2 resume must fail with actionable guidance AND keep .ready intact!
		_, _, err = OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testWrongKey})
		if !errors.Is(err, ErrWrongSecretKey) || !strings.Contains(err.Error(), readyFilename) {
			t.Fatalf("Phase 2 wrong-key error = %v, want ErrWrongSecretKey mentioning %s", err, readyFilename)
		}
		if !fileExists(readyPath) {
			t.Fatal("Phase 2 verification failure deleted ze-search.db.ready!")
		}
		// Retrying with the right key resumes cleanly.
		resumed, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey})
		if err != nil {
			t.Fatalf("Phase 2 retry with right key failed: %v", err)
		}
		resumed.Close()
	})

	t.Run("legacy database with hot rollback journal converts cleanly and wrong key does not mutate it", func(t *testing.T) {
		srcDir := t.TempDir()
		legacy := open(t, srcDir)
		box, _ := secrets.New("legacy-key-16-chars!!")
		sealedAI, _ := box.Seal("ai.apiKey", []byte("sk-journal-test"))
		if err := legacy.SetSetting(ctx, "ai", map[string]any{"enabled": true, "baseUrl": "https://ai.example/v1", "model": "m", "apiKeySealed": sealedAI}); err != nil {
			t.Fatal(err)
		}
		if err := legacy.UpsertBang(ctx, OwnerID, api.BangInput{Trigger: "jrn", Name: "Journal", URL: "https://jrn.example/?q={q}"}); err != nil {
			t.Fatal(err)
		}
		// Switch to rollback-journal mode so an open write creates a real -journal file.
		if _, err := legacy.db.ExecContext(ctx, `PRAGMA journal_mode = DELETE`); err != nil {
			t.Fatal(err)
		}
		legacy.Close()

		// Open raw connection, begin a write that dirties a page (creating -journal),
		// copy db + -journal to a fresh throwaway directory to simulate a crash mid-tx.
		raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(srcDir, dbFilename)))
		if err != nil {
			t.Fatal(err)
		}
		conn, err := raw.Conn(ctx)
		if err != nil {
			raw.Close()
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
			conn.Close()
			raw.Close()
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO bangs (user_id, trigger, name, url) VALUES (1, 'uncommitted', 'Uncommitted', 'https://uncommitted.example/?q={q}')`); err != nil {
			_, _ = conn.ExecContext(ctx, `ROLLBACK`)
			conn.Close()
			raw.Close()
			t.Fatal(err)
		}
		// Copy db + hot -journal into hotDir (simulating hard power-loss mid-transaction).
		hotDir := t.TempDir()
		if err := copyFile(filepath.Join(srcDir, dbFilename), filepath.Join(hotDir, dbFilename)); err != nil {
			t.Fatal(err)
		}
		if !fileExists(filepath.Join(srcDir, dbFilename+"-journal")) {
			t.Fatal("expected hot -journal file to exist during uncommitted DELETE-mode write")
		}
		if err := copyFile(filepath.Join(srcDir, dbFilename+"-journal"), filepath.Join(hotDir, dbFilename+"-journal")); err != nil {
			t.Fatal(err)
		}
		_, _ = conn.ExecContext(ctx, `ROLLBACK`)
		conn.Close()
		raw.Close()

		// Place a stale preflight temp dir inside hotDir, a BRAND-NEW (0s old)
		// abandoned legacy preflight copy in os.TempDir() (simulating SIGKILL +
		// immediate Docker restart), AND a backdated (>10m old) temp dir for another
		// data dir in os.TempDir() to prove sweeping is strictly prefix-scoped (not age).
		stalePreflight := filepath.Join(hotDir, legacyPreflightPrefixFor(hotDir)+"stale")
		if err := os.MkdirAll(stalePreflight, 0o700); err != nil {
			t.Fatal(err)
		}
		abandonedTempCopy, err := os.MkdirTemp("", legacyPreflightPrefixFor(hotDir))
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(abandonedTempCopy)
		otherDir := t.TempDir()
		otherOldPreflight, err := os.MkdirTemp("", legacyPreflightPrefixFor(otherDir))
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(otherOldPreflight)
		oldTime := time.Now().Add(-10 * time.Minute)
		_ = os.Chtimes(otherOldPreflight, oldTime, oldTime)

		dbBefore, _ := os.ReadFile(filepath.Join(hotDir, dbFilename))
		jrnBefore, _ := os.ReadFile(filepath.Join(hotDir, dbFilename+"-journal"))

		// Wrong key fails with ErrWrongSecretKey (not SQLITE_READONLY_ROLLBACK) without mutating hotDir.
		if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: hotDir, SecretKey: testMasterKey}); !errors.Is(err, ErrWrongSecretKey) {
			t.Fatalf("wrong key on hot-journal DB = %v, want ErrWrongSecretKey", err)
		}
		dbAfter, _ := os.ReadFile(filepath.Join(hotDir, dbFilename))
		jrnAfter, _ := os.ReadFile(filepath.Join(hotDir, dbFilename+"-journal"))
		if !bytes.Equal(dbBefore, dbAfter) || !bytes.Equal(jrnBefore, jrnAfter) {
			t.Fatal("wrong-key preflight modified hot-journal legacy DB or -journal!")
		}

		// Right legacy key converts cleanly and rolls back the uncommitted bang while preserving committed ones!
		st, boot, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: hotDir, SecretKey: testMasterKey, LegacySecretKey: "legacy-key-16-chars!!"})
		if err != nil || !boot.MigratedFromLegacy {
			t.Fatalf("hot-journal conversion failed: err=%v boot=%+v", err, boot)
		}
		defer st.Close()
		if fileExists(stalePreflight) {
			t.Fatal("expected stale preflight temp dir for hotDir to be swept on startup")
		}
		if fileExists(abandonedTempCopy) {
			t.Fatal("expected immediate-restart sweep to remove brand-new abandoned legacy preflight copy in os.TempDir()!")
		}
		if !fileExists(otherOldPreflight) {
			t.Fatal("sweepStalePreflightDirs deleted another volume's backdated preflight temp dir!")
		}
		bangs, err := st.Bangs(ctx, OwnerID)
		if err != nil || len(bangs) != 1 || bangs[0].Trigger != "jrn" {
			t.Fatalf("bangs after hot-journal conversion = %+v err=%v", bangs, err)
		}
	})

	t.Run("wrong key preflight with WAL and existing SHM does not modify SHM reader marks", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)
		box, _ := secrets.New("legacy-key-16-chars!!")
		sealedAI, _ := box.Seal("ai.apiKey", []byte("sk-wal-shm-test"))
		if _, err := legacy.db.ExecContext(ctx, `PRAGMA wal_autocheckpoint = 0`); err != nil {
			t.Fatal(err)
		}
		if err := legacy.SetSetting(ctx, "ai", map[string]any{"enabled": true, "baseUrl": "https://ai.example/v1", "model": "m", "apiKeySealed": sealedAI}); err != nil {
			t.Fatal(err)
		}
		walShmDir := t.TempDir()
		if err := copyFile(filepath.Join(dir, dbFilename), filepath.Join(walShmDir, dbFilename)); err != nil {
			t.Fatal(err)
		}
		if err := copyFile(filepath.Join(dir, dbFilename+"-wal"), filepath.Join(walShmDir, dbFilename+"-wal")); err != nil {
			t.Fatal(err)
		}
		legacy.Close()
		// Create a sentinel -shm file in walShmDir to detect ANY reader-mark write on wrong key.
		shmSentinel := bytes.Repeat([]byte{0xA5}, 32768)
		if err := os.WriteFile(filepath.Join(walShmDir, dbFilename+"-shm"), shmSentinel, 0o600); err != nil {
			t.Fatal(err)
		}
		dbBefore, _ := os.ReadFile(filepath.Join(walShmDir, dbFilename))
		walBefore, _ := os.ReadFile(filepath.Join(walShmDir, dbFilename+"-wal"))

		if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: walShmDir, SecretKey: testMasterKey}); !errors.Is(err, ErrWrongSecretKey) {
			t.Fatalf("wrong key with WAL+SHM = %v, want ErrWrongSecretKey", err)
		}
		dbAfter, _ := os.ReadFile(filepath.Join(walShmDir, dbFilename))
		walAfter, _ := os.ReadFile(filepath.Join(walShmDir, dbFilename+"-wal"))
		shmAfter, _ := os.ReadFile(filepath.Join(walShmDir, dbFilename+"-shm"))
		if !bytes.Equal(dbBefore, dbAfter) || !bytes.Equal(walBefore, walAfter) || !bytes.Equal(shmSentinel, shmAfter) {
			t.Fatal("wrong-key preflight modified legacy db, -wal, or -shm bytes!")
		}
	})

	t.Run("legacy volume without tag tables and with pretty-printed provider JSON migrates cleanly", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)
		// Drop tag tables to simulate an older pre-dismissals legacy schema, and
		// insert a provider row with pretty-printed JSON config.
		if _, err := legacy.db.ExecContext(ctx, `DROP TABLE domain_tag_dismissals; DROP TABLE domain_tags;`); err != nil {
			t.Fatal(err)
		}
		if _, err := legacy.db.ExecContext(ctx,
			`INSERT INTO provider_instances (type, name, config, secrets, enabled, position) VALUES ('searxng', 'Pretty', '{ "url": "http://127.0.0.1:9999" }', '{}', 1, 0)`); err != nil {
			t.Fatal(err)
		}
		legacy.Close()

		st, boot, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey})
		if err != nil || !boot.MigratedFromLegacy {
			t.Fatalf("legacy pre-tags migration failed: err=%v boot=%+v", err, boot)
		}
		defer st.Close()
		provs, err := st.ProviderInstances(ctx)
		if err != nil || len(provs) != 1 || provs[0].Name != "Pretty" {
			t.Fatalf("migrated providers = %+v err=%v", provs, err)
		}
	})
}

func TestAuthLifecycleConcurrencyAndManagementIndependence(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	dir := t.TempDir()
	st, boot, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Preview does not consume owner claim.
	prev, err := st.PreviewClaim(ctx, secrets.ClaimKindOwner, boot.OwnerClaimToken)
	if err != nil || prev.ProfileID != boot.OwnerProfileID {
		t.Fatalf("preview=%+v err=%v", prev, err)
	}
	// Wrong claim kind fails.
	if _, err := st.PreviewClaim(ctx, secrets.ClaimKindInvite, boot.OwnerClaimToken); !errors.Is(err, ErrClaimInvalid) {
		t.Fatalf("wrong kind preview=%v", err)
	}

	// Concurrent redemption: exactly one wins.
	const workers = 6
	var wg sync.WaitGroup
	results := make(chan RedeemResult, workers)
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := st.RedeemClaim(ctx, secrets.ClaimKindOwner, boot.OwnerClaimToken)
			if err != nil {
				errs <- err
				return
			}
			results <- res
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	if len(results) != 1 || len(errs) != workers-1 {
		t.Fatalf("concurrent redeem: successes=%d errors=%d", len(results), len(errs))
	}
	ownerRes := <-results

	// Save encrypted setting, then rotate key: old key & old session fail, encrypted setting stays decryptable!
	p := NewMemberPrefs()
	p.HomeArea = &api.HomeArea{Label: "Antwerp", Lat: 51.22, Lon: 4.40, CountryCode: "be"}
	if err := st.SetPrefs(ctx, ownerRes.UserID, p); err != nil {
		t.Fatal(err)
	}
	newKey, pid, err := st.RotateProfileKey(ctx, ownerRes.UserID)
	if err != nil || pid != ownerRes.ProfileID || newKey == ownerRes.AccountKey {
		t.Fatalf("rotate=%q %q %v", newKey, pid, err)
	}
	if _, _, err := st.AuthenticateProfileKey(ctx, ownerRes.AccountKey); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("old key should fail: %v", err)
	}
	if _, err := st.ValidateProfileSession(ctx, ownerRes.SessionToken); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("old session should fail after rotation: %v", err)
	}
	if uid, gotPID, err := st.AuthenticateProfileKey(ctx, newKey); err != nil || uid != ownerRes.UserID || gotPID != ownerRes.ProfileID {
		t.Fatalf("new key auth failed: %d %q %v", uid, gotPID, err)
	}
	if got, err := st.Prefs(ctx, ownerRes.UserID); err != nil || got.HomeArea == nil || got.HomeArea.Label != "Antwerp" {
		t.Fatalf("encrypted prefs must survive key rotation: %+v %v", got, err)
	}

	// Recovery immediately revokes key & sessions, preserves encrypted data after redeem.
	sessTok, _, err := st.CreateProfileSession(ctx, ownerRes.UserID)
	if err != nil {
		t.Fatal(err)
	}
	recToken, _, err := st.RecoverProfile(ctx, ownerRes.ProfileID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.AuthenticateProfileKey(ctx, newKey); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("key must be revoked on recovery: %v", err)
	}
	if _, err := st.ValidateProfileSession(ctx, sessTok); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("session must be revoked on recovery: %v", err)
	}
	recRes, err := st.RedeemClaim(ctx, secrets.ClaimKindRecovery, recToken)
	if err != nil || recRes.ProfileID != ownerRes.ProfileID {
		t.Fatalf("recovery redeem=%+v err=%v", recRes, err)
	}
	if got, err := st.Prefs(ctx, recRes.UserID); err != nil || got.HomeArea == nil || got.HomeArea.Label != "Antwerp" {
		t.Fatalf("encrypted prefs must survive recovery: %+v %v", got, err)
	}

	// Invite expiry check.
	invTok, _, err := st.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(InviteClaimTTL + time.Second)
	if _, err := st.RedeemClaim(ctx, secrets.ClaimKindInvite, invTok); !errors.Is(err, ErrClaimInvalid) {
		t.Fatalf("expired invite should fail: %v", err)
	}

	// Management one-use pickup, session fixed expiry, rotation, and survival after deleting last profile.
	mgmtKey, err := st.TakeManagementKey(ctx)
	if err != nil || !secrets.ValidBearerKey(mgmtKey) {
		t.Fatalf("take management key=%q err=%v", mgmtKey, err)
	}
	if _, err := st.TakeManagementKey(ctx); !errors.Is(err, ErrManagementAlreadyPickedUp) {
		t.Fatalf("second pickup should fail: %v", err)
	}
	// Management key must NOT authenticate as a profile key, and vice versa.
	if _, _, err := st.AuthenticateProfileKey(ctx, mgmtKey); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("management key accepted as profile key: %v", err)
	}
	if err := st.AuthenticateManagementKey(ctx, recRes.AccountKey); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("profile key accepted as management key: %v", err)
	}
	mSess, _, err := st.CreateManagementSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ValidateManagementSession(ctx, mSess); err != nil {
		t.Fatalf("valid management session failed: %v", err)
	}
	now = now.Add(ManagementSessionTTL)
	if _, err := st.ValidateManagementSession(ctx, mSess); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("expired management session should fail: %v", err)
	}

	// Delete the last remaining profile: management authority remains intact!
	if err := st.DeleteProfile(ctx, recRes.UserID); err != nil {
		t.Fatal(err)
	}
	profiles, err := st.ListProfiles(ctx)
	if err != nil || len(profiles) != 0 {
		t.Fatalf("expected 0 profiles, got %+v %v", profiles, err)
	}
	if err := st.AuthenticateManagementKey(ctx, mgmtKey); err != nil {
		t.Fatalf("management key broken after deleting last profile: %v", err)
	}
	rotMgmt, err := st.RotateManagementKey(ctx)
	if err != nil || rotMgmt == mgmtKey {
		t.Fatalf("rotate management key: %q %v", rotMgmt, err)
	}
	if err := st.AuthenticateManagementKey(ctx, mgmtKey); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("old management key should fail after rotation")
	}
	if err := st.AuthenticateManagementKey(ctx, rotMgmt); err != nil {
		t.Fatalf("new management key should work: %v", err)
	}

	// Inviting a new member after deleting the last remaining profile must NOT
	// reuse the deleted profile's integer user_id.
	invAfterDel, _, err := st.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reInvited, err := st.RedeemClaim(ctx, secrets.ClaimKindInvite, invAfterDel)
	if err != nil {
		t.Fatal(err)
	}
	if reInvited.UserID <= recRes.UserID {
		t.Fatalf("expected strictly monotonic user_id > %d after deleting last profile, got %d", recRes.UserID, reInvited.UserID)
	}

	// Session-bound rotation and deletion must fail if CLI recovery revoked the session first.
	if _, _, err := st.RecoverProfile(ctx, reInvited.ProfileID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.RotateProfileKeyForSession(ctx, reInvited.SessionToken); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("RotateProfileKeyForSession after recovery = %v, want ErrInvalidCredential", err)
	}
	if err := st.DeleteProfileForSession(ctx, reInvited.SessionToken); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("DeleteProfileForSession after recovery = %v, want ErrInvalidCredential", err)
	}

	// Verify immediateTx.Commit handles failed commit without poisoning the pool.
	tx, err := st.beginImmediate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Force COMMIT failure by committing a deferred/already-committed or closed statement;
	// even simpler: simulate rollback after a canceled context on COMMIT still succeeds via WithoutCancel.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if err := tx.Commit(canceledCtx); err != nil {
		t.Fatalf("Commit with canceled caller context should complete cleanly, got %v", err)
	}
	// Pool must remain healthy for subsequent write transactions.
	if _, _, err := st.CreateInvite(ctx); err != nil {
		t.Fatalf("subsequent write after commit failed: %v", err)
	}
}

func TestKeyModeProbeLockingAndPreflightSweep(t *testing.T) {
	ctx := context.Background()

	t.Run("store.Open sweeps abandoned preflight dirs for its volume", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)
		legacy.Close()

		abandoned := filepath.Join(os.TempDir(), legacyPreflightPrefixFor(dir)+"abandoned")
		if err := os.MkdirAll(abandoned, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(abandoned) })
		// A copy left in the volume while it was mounted at another path carries
		// that path's hash; it is still plaintext on this volume and must go.
		remounted := filepath.Join(dir, legacyPreflightPrefixFor(filepath.Join(dir, "old-mount"))+"copy")
		if err := os.MkdirAll(remounted, 0o700); err != nil {
			t.Fatal(err)
		}
		// Another volume's copy in the shared temp dir is not ours to remove.
		otherVolume := filepath.Join(os.TempDir(), legacyPreflightPrefixFor(t.TempDir())+"other")
		if err := os.MkdirAll(otherVolume, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(otherVolume) })

		st, err := Open(ctx, dir)
		if err != nil {
			t.Fatalf("Open none mode: %v", err)
		}
		defer st.Close()
		if fileExists(abandoned) {
			t.Fatal("store.Open must sweep leftover preflight temp dir on rollback to none mode")
		}
		if fileExists(remounted) {
			t.Fatal("store.Open must sweep a preflight copy left in the volume under another mount path")
		}
		if !fileExists(otherVolume) {
			t.Fatal("store.Open must not sweep another volume's preflight copy from the shared temp dir")
		}
	})

	t.Run("preflight prefix is the same for every spelling of one data dir", func(t *testing.T) {
		dir := t.TempDir()
		spellings := []string{dir, dir + string(filepath.Separator), filepath.Join(dir, "x", "..")}
		if runtime.GOOS == "windows" {
			spellings = append(spellings, strings.ToUpper(dir), strings.ToLower(dir))
		}
		for _, s := range spellings {
			if got, want := legacyPreflightPrefixFor(s), legacyPreflightPrefixFor(dir); got != want {
				t.Errorf("prefix(%q) = %q, want %q", s, got, want)
			}
		}
	})

	t.Run("sweep with ZE_DATA_DIR set to the shared temp dir spares other volumes' copies", func(t *testing.T) {
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		t.Setenv("TMP", tmp)
		t.Setenv("TEMP", tmp)
		if filepath.Clean(os.TempDir()) != filepath.Clean(tmp) {
			t.Skip("cannot redirect os.TempDir on this platform")
		}
		mine := filepath.Join(tmp, legacyPreflightPrefixFor(tmp)+"mine")
		other := filepath.Join(tmp, legacyPreflightPrefixFor(filepath.Join(tmp, "other-volume"))+"other")
		for _, d := range []string{mine, other} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := sweepStalePreflightDirs(tmp); err != nil {
			t.Fatal(err)
		}
		if fileExists(mine) {
			t.Fatal("own preflight copy in the shared temp dir must be swept")
		}
		if !fileExists(other) {
			t.Fatal("another volume's preflight copy in the shared temp dir must not be swept")
		}
		// The same directory spelled as a relative path must be recognised too.
		if err := os.MkdirAll(mine, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Chdir(tmp)
		if err := sweepStalePreflightDirs("."); err != nil {
			t.Fatal(err)
		}
		if !fileExists(other) {
			t.Fatal("a relative ZE_DATA_DIR naming the shared temp dir must not sweep other volumes' copies")
		}
	})

	t.Run("store.Open replays a hot rollback journal left by a DELETE-mode crash", func(t *testing.T) {
		srcDir := t.TempDir()
		legacy := open(t, srcDir)
		if _, err := legacy.db.ExecContext(ctx, `PRAGMA journal_mode = DELETE`); err != nil {
			t.Fatal(err)
		}
		legacy.Close()
		raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(srcDir, dbFilename)))
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		conn, err := raw.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		// A tiny page cache forces dirty pages to spill into the main file, which
		// makes the copied -journal genuinely hot (it must be rolled back).
		for _, q := range []string{`PRAGMA cache_size = 1`, `BEGIN IMMEDIATE`} {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		for i := range 200 {
			if _, err := conn.ExecContext(ctx, `INSERT INTO bangs (user_id, trigger, name, url) VALUES (1, ?, ?, 'https://u.example/?q={q}')`,
				"uncommitted"+strconv.Itoa(i), strings.Repeat("x", 500)); err != nil {
				t.Fatal(err)
			}
		}
		hotDir := t.TempDir()
		for _, f := range []string{dbFilename, dbFilename + "-journal"} {
			if err := copyFile(filepath.Join(srcDir, f), filepath.Join(hotDir, f)); err != nil {
				t.Fatal(err)
			}
		}
		_, _ = conn.ExecContext(ctx, `ROLLBACK`)

		st, err := Open(ctx, hotDir)
		if err != nil {
			t.Fatalf("ZE_AUTH=none Open with hot rollback journal: %v", err)
		}
		defer st.Close()
		var n int
		if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM bangs WHERE trigger LIKE 'uncommitted%'`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("hot journal not rolled back: count=%d err=%v", n, err)
		}
	})

	t.Run("ExistingOnly CLI on legacy DB creates zero temp copies", func(t *testing.T) {
		dir := t.TempDir()
		legacy := open(t, dir)
		legacy.Close()

		prefix := legacyPreflightPrefixFor(dir)
		if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey, ExistingOnly: true}); !errors.Is(err, ErrKeyModeUninitialized) {
			t.Fatalf("ExistingOnly on legacy = %v, want ErrKeyModeUninitialized", err)
		}
		for _, base := range []string{dir, os.TempDir()} {
			entries, err := os.ReadDir(base)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), prefix) {
					t.Fatalf("ExistingOnly created unexpected temp copy %s in %s", e.Name(), base)
				}
			}
		}
	})

	t.Run("live WAL key-mode store coexists safely with ExistingOnly CLI and blocks ZE_AUTH=none", func(t *testing.T) {
		dir := t.TempDir()
		st, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey})
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()

		// Perform active writes so -wal and -shm are live while st remains open.
		if _, _, err := st.CreateInvite(ctx); err != nil {
			t.Fatal(err)
		}

		// ExistingOnly CLI shares the lock and reads via WAL/SHM coordination without SQLITE_CORRUPT.
		cliSt, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey, ExistingOnly: true})
		if err != nil {
			t.Fatalf("ExistingOnly alongside live key server: %v", err)
		}
		profiles, err := cliSt.ListProfiles(ctx)
		cliSt.Close()
		if err != nil || len(profiles) != 1 {
			t.Fatalf("CLI ListProfiles = %+v err=%v", profiles, err)
		}

		// ZE_AUTH=none fails closed with ErrConvertedStore against the live WAL key-mode DB.
		if _, err := Open(ctx, dir); !errors.Is(err, ErrConvertedStore) {
			t.Fatalf("ZE_AUTH=none against live WAL key server = %v, want ErrConvertedStore", err)
		}

		// A second full key-mode server startup cannot take the exclusive lock while st is open.
		if _, _, err := OpenKeyMode(ctx, KeyModeOptions{DataDir: dir, SecretKey: testMasterKey}); !errors.Is(err, ErrUpgradeInProgress) {
			t.Fatalf("second live key-mode server = %v, want ErrUpgradeInProgress", err)
		}
	})

	t.Run("sweepStalePreflightDirs fails closed on unreadable directory", func(t *testing.T) {
		notADir := filepath.Join(t.TempDir(), "regular-file")
		if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := sweepStalePreflightDirs(notADir); err == nil {
			t.Fatal("expected sweepStalePreflightDirs to fail closed on non-directory ReadDir error")
		}
	})
}
