// Package japanese looks up Japanese words and set phrases in JMdict: by
// kanji, kana, romaji and English meaning. It also finds how the kanji in a
// text are read, with kagome and its IPA dictionary.
//
// The dictionaries are an optional download, off by default. While it is off
// nothing is read, held or fetched. While it is on, the only outbound requests
// are for the dictionary files themselves: JMdict about once a month (its
// licence asks for regular updates), the other one once, and both when an
// administrator asks. Everything is answered from these files and never logged.
package japanese

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const (
	// ReleaseURL describes the newest release, with a SHA-256 for every file.
	ReleaseURL = "https://api.github.com/repos/scriptin/jmdict-simplified/releases/latest"
	// downloadPrefix is where its files have to be.
	downloadPrefix = "https://github.com/scriptin/jmdict-simplified/releases/download/"

	indexName = "japanese.idx"
	tempName  = "japanese.idx.tmp"

	settingsKey = "japanese"

	maxRelease = 4 << 20
	// maxArchive bounds the download (11.6 MB in December 2026).
	maxArchive = 64 << 20

	// updateEvery leaves room for a few failures within a month.
	updateEvery = 25 * 24 * time.Hour
	retryAfter  = 24 * time.Hour
	// firstRetryAfter applies while there is no dictionary to fall back on.
	firstRetryAfter = time.Hour

	// DefaultMinWords rejects a release that lost most of its words (219,544 in
	// December 2026).
	DefaultMinWords = 100_000
)

// Getter fetches public URLs; *fetch.Client in production.
type Getter interface {
	GetPrefix(ctx context.Context, url string, acceptMedia func(string) bool, checkRedirect fetch.RedirectCheck) (fetch.PrefixResponse, error)
}

// Options configure a Service. Only Dir and Store are required.
type Options struct {
	Dir   string
	Store *store.Store
	// Release and Archive fetch the release description and the dictionary.
	Release, Archive Getter
	Now              func() time.Time
	MinWords         int
	// ReadingsSHA256 is what the dictionary for readings must have.
	ReadingsSHA256 string
	// ReadingsIdle is how long that dictionary stays in memory without use.
	ReadingsIdle time.Duration
}

// settings are persisted. What is installed is read from the index file.
type settings struct {
	Enabled   bool                `json:"enabled"`
	CheckedAt time.Time           `json:"checkedAt,omitzero"` // last success
	FailedAt  time.Time           `json:"failedAt,omitzero"`  // zero after a success
	Problem   api.JapaneseProblem `json:"problem,omitempty"`
	// The same for the dictionary for readings, which never changes.
	ReadingsFailedAt time.Time           `json:"readingsFailedAt,omitzero"`
	ReadingsProblem  api.JapaneseProblem `json:"readingsProblem,omitempty"`
}

type Service struct {
	o Options

	admin    sync.Mutex // one SetEnabled at a time
	readings readings

	mu       sync.RWMutex // guards everything below; lookups hold it for reading
	settings settings
	index    *Index
	update   *update // running, or nil
	timer    *time.Timer
	closed   bool
}

type update struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// New reads the settings. Call Start to begin updating.
func New(ctx context.Context, o Options) (*Service, error) {
	if o.Release == nil {
		o.Release = fetch.New(fetch.Options{Timeout: 30 * time.Second, MaxSize: maxRelease, MaxRedirects: 2, Accept: "application/vnd.github+json"})
	}
	if o.Archive == nil {
		o.Archive = fetch.New(fetch.Options{Timeout: 15 * time.Minute, MaxSize: maxArchive, MaxRedirects: 3, Accept: "application/octet-stream"})
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.MinWords == 0 {
		o.MinWords = DefaultMinWords
	}
	if o.ReadingsSHA256 == "" {
		o.ReadingsSHA256 = readingsSHA256
	}
	if o.ReadingsIdle == 0 {
		o.ReadingsIdle = readingsIdle
	}
	s := &Service{o: o, readings: newReadings(o.ReadingsIdle)}
	if err := o.Store.Setting(ctx, settingsKey, &s.settings); err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("load Japanese dictionary settings: %w", err)
	}
	return s, nil
}

// Start schedules the next update. It does nothing while the feature is off.
func (s *Service) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.schedule()
}

// Close stops a running update and waits for it.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	stopped := s.cancelUpdate()
	s.mu.Unlock()
	<-stopped
	s.readings.release()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeIndex()
}

// Lookup finds a word or phrase in kanji, kana or English, or else in romaji.
// It answers from the local file only. It returns nothing when the word is
// unknown, the feature is off or the first download hasn't finished.
//
// Kana holds the reading of the whole word, also when it isn't the sum of its
// kanji: ひとり for 一人.
func (s *Service) Lookup(text string) ([]api.JapaneseEntry, error) {
	return s.Answer(Request{Kind: ToJapanese, Text: text})
}

// Defines reports whether text is a Japanese word or phrase, or the meaning of
// one. Unlike Lookup, it doesn't try to read text as romaji.
func (s *Service) Defines(text string) (bool, error) {
	index, release, err := s.acquire()
	if index == nil {
		return false, err
	}
	defer release()
	entries, err := index.lookupText(text)
	return len(entries) > 0, err
}

// Answer looks up a recognised query. The same rules as for Lookup apply.
func (s *Service) Answer(r Request) ([]api.JapaneseEntry, error) {
	if r.Kind == None {
		return nil, nil
	}
	index, release, err := s.acquire()
	if index == nil {
		return nil, err
	}
	defer release()
	return index.answer(r)
}

// acquire returns the index with mu held for reading until release is called.
// The index is nil when there is none.
func (s *Service) acquire() (_ *Index, release func(), _ error) {
	s.mu.RLock()
	if s.index == nil && s.settings.Enabled {
		s.mu.RUnlock()
		s.mu.Lock()
		err := s.openIndex()
		s.mu.Unlock()
		if err != nil {
			return nil, nil, err
		}
		s.mu.RLock()
	}
	if s.index == nil || !s.settings.Enabled {
		s.mu.RUnlock()
		return nil, nil, nil
	}
	return s.index, s.mu.RUnlock, nil
}

// openIndex opens the installed file, if there is one. A damaged file is
// removed and downloaded again. Called with mu held.
func (s *Service) openIndex() error {
	if s.index != nil || !s.settings.Enabled || s.closed {
		return nil
	}
	ix, err := openIndex(s.path(indexName))
	switch {
	case err == nil:
		s.index = ix
	case errors.Is(err, os.ErrNotExist):
	case errors.Is(err, errCorrupt):
		slog.Warn("the Japanese dictionary file is damaged; downloading it again")
		if err := os.Remove(s.path(indexName)); err != nil {
			return err
		}
		if s.settings.FailedAt.IsZero() {
			s.startUpdate(true, false)
		} else {
			s.schedule()
		}
	default:
		return err
	}
	return nil
}

func (s *Service) closeIndex() {
	if s.index != nil {
		s.index.Close()
		s.index = nil
	}
}

func (s *Service) path(name string) string { return filepath.Join(s.o.Dir, name) }

// Status describes the download for installation management.
func (s *Service) Status() api.JapaneseStatus {
	var out api.JapaneseStatus
	// One lock throughout: settings pages stop polling when nothing is running,
	// so they must not see the moment between "installed" and "finished".
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.openIndex(); err != nil {
		slog.Warn("open the Japanese dictionary failed", "err", err)
		out.Problem = api.JapaneseProblemStorage
	}
	if s.index != nil && s.settings.Enabled {
		out.Installed = true
		out.Date, out.Words, out.SizeBytes = s.index.foot.Date, s.index.foot.Words, s.index.size
	}
	if s.settings.Enabled {
		out.Readings = s.hasReadings()
		out.ReadingsProblem = s.settings.ReadingsProblem
	}
	out.Enabled = s.settings.Enabled
	out.Updating = s.update != nil
	if s.settings.Problem != "" {
		out.Problem = s.settings.Problem
	}
	return out
}

// SetEnabled turns the feature on or off. Turning it on, also when it already
// is, checks for a newer dictionary in the background. Turning it off deletes
// the downloaded files.
func (s *Service) SetEnabled(ctx context.Context, on bool) error {
	s.admin.Lock()
	defer s.admin.Unlock()
	if on {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.settings.Enabled {
			next := settings{Enabled: true}
			if err := s.o.Store.SetSetting(ctx, settingsKey, next); err != nil {
				return err
			}
			s.settings = next
		}
		s.startUpdate(true, true)
		return nil
	}
	// One lock for the stored setting, the one in memory and the running update,
	// or an update that is just finishing would store "on" again.
	s.mu.Lock()
	if err := s.o.Store.SetSetting(ctx, settingsKey, settings{}); err != nil {
		s.mu.Unlock()
		return err
	}
	s.settings = settings{}
	stopped := s.cancelUpdate()
	s.mu.Unlock()
	<-stopped
	s.readings.release()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeIndex()
	return errors.Join(removeFile(s.path(tempName)), removeFile(s.path(indexName)), s.removeReadings(""))
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// schedule sets the timer for the next update. Called with mu held.
func (s *Service) schedule() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if !s.settings.Enabled || s.closed || s.update != nil {
		return
	}
	_, err := os.Stat(s.path(indexName))
	installed := err == nil
	now := s.o.Now()
	// wait is zero once d has passed since t, and if the clock went backwards.
	wait := func(t time.Time, d time.Duration) time.Duration {
		if age := now.Sub(t); age >= 0 && age < d {
			return d - age
		}
		return 0
	}
	// A bad release stays bad for a while: don't download it every hour.
	retry := func(p api.JapaneseProblem, installed bool) time.Duration {
		if installed || p == api.JapaneseProblemInvalid {
			return retryAfter
		}
		return firstRetryAfter
	}
	var d time.Duration
	switch {
	case !s.settings.FailedAt.IsZero():
		d = wait(s.settings.FailedAt, retry(s.settings.Problem, installed))
	case installed:
		d = wait(s.settings.CheckedAt, updateEvery)
	}
	index, readings := true, false
	// An installation from before there were readings gets the file for them now.
	if !s.hasReadings() {
		var r time.Duration
		if !s.settings.ReadingsFailedAt.IsZero() {
			r = wait(s.settings.ReadingsFailedAt, retry(s.settings.ReadingsProblem, false))
		}
		index, readings = d <= r, r <= d
		d = min(d, r)
	}
	s.timer = time.AfterFunc(d, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.startUpdate(index, readings)
	})
}

// startUpdate updates one or both dictionaries in the background unless an
// update is running. Called with mu held.
func (s *Service) startUpdate(index, readings bool) {
	if s.update != nil || s.closed || !s.settings.Enabled {
		return
	}
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	u := &update{cancel: cancel, done: make(chan struct{})}
	s.update = u
	go func() {
		defer close(u.done)
		defer cancel()
		// One can fail without the other.
		var indexErr, readingsErr error
		if index {
			indexErr = s.fetchAndInstall(ctx)
		}
		if readings {
			readingsErr = s.fetchReadings(ctx)
		}
		// Installing takes some 100 MB for a few seconds, once a month. Don't
		// hold on to it until Go returns it by itself.
		debug.FreeOSMemory()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.update = nil
		if ctx.Err() != nil {
			return // turned off or shutting down: neither a success nor a failure
		}
		now, v := s.o.Now(), &s.settings
		if index {
			if v.FailedAt, v.Problem = outcome(now, indexErr); indexErr == nil {
				v.CheckedAt = now
			}
		}
		if readings {
			v.ReadingsFailedAt, v.ReadingsProblem = outcome(now, readingsErr)
		}
		if err := s.o.Store.SetSetting(ctx, settingsKey, s.settings); err != nil {
			slog.Warn("could not store the Japanese dictionary state", "err", err)
		}
		s.schedule()
	}()
}

// cancelUpdate stops the timer and a running update, which has ended once the
// returned channel is closed. Called with mu held; wait without it.
func (s *Service) cancelUpdate() <-chan struct{} {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if s.update == nil {
		done := make(chan struct{})
		close(done)
		return done
	}
	s.update.cancel()
	return s.update.done
}

// outcome is what to store about an update; all zero after a success.
func outcome(now time.Time, err error) (failedAt time.Time, p api.JapaneseProblem) {
	if err == nil {
		return time.Time{}, ""
	}
	p = problem(err)
	// Only fixed public addresses are fetched, so the error has no user data.
	slog.Warn("Japanese dictionary update failed", "reason", p, "err", err)
	return now, p
}

type networkError struct{ error }

func (e networkError) Unwrap() error { return e.error }

// failedFetch drops the address from err, which logs shouldn't have: GitHub
// redirects to long signed URLs.
func failedFetch(what string, err error) error {
	var withURL *url.Error
	if errors.As(err, &withURL) {
		err = withURL.Err
	}
	return networkError{fmt.Errorf("%s: %w", what, err)}
}

func problem(err error) api.JapaneseProblem {
	var network networkError
	switch {
	case errors.Is(err, errInvalid), errors.Is(err, errCorrupt):
		return api.JapaneseProblemInvalid
	case errors.As(err, &network):
		return api.JapaneseProblemNetwork
	}
	return api.JapaneseProblemStorage
}

// fetchAndInstall replaces the installed dictionary if a newer one is out. The
// old file stays in use until the new one is complete and checked.
func (s *Service) fetchAndInstall(ctx context.Context) error {
	rel, err := s.latest(ctx)
	if err != nil {
		return err
	}
	if index, release, _ := s.acquire(); index != nil {
		current := index.foot.Version
		release()
		if current == rel.version {
			return nil
		}
	}
	archive, err := s.download(ctx, rel.url, rel.sha256)
	if err != nil {
		return err
	}
	defer removeFile(s.path(tempName)) // gone already after a success
	if err := s.write(ctx, archive, rel.version); err != nil {
		return err
	}
	return s.install(ctx)
}

// download fetches a file from GitHub and checks it.
func (s *Service) download(ctx context.Context, from, sum string) ([]byte, error) {
	res, err := s.o.Archive.GetPrefix(ctx, from, nil, func(to *url.URL) error {
		if h := to.Hostname(); h != "github.com" && !strings.HasSuffix(h, ".githubusercontent.com") {
			return fetch.ErrRedirectBlocked
		}
		return nil
	})
	if err != nil {
		return nil, failedFetch("download", err)
	}
	if res.Truncated {
		return nil, fmt.Errorf("%w: the download is too large", errInvalid)
	}
	if !hasSum(res.Body, sum) {
		return nil, fmt.Errorf("%w: the checksum doesn't match", errInvalid)
	}
	return res.Body, nil
}

func hasSum(b []byte, sum string) bool {
	got := sha256.Sum256(b)
	return hex.EncodeToString(got[:]) == sum
}

type release struct{ version, url, sha256 string }

var (
	// The full English file, not jmdict-eng-common-… or other languages.
	assetName = regexp.MustCompile(`^jmdict-eng-\d[\w.+-]*\.json\.tgz$`)
	sha256Hex = regexp.MustCompile(`^sha256:([0-9a-f]{64})$`)
)

func (s *Service) latest(ctx context.Context) (release, error) {
	res, err := s.o.Release.GetPrefix(ctx, ReleaseURL, nil, func(to *url.URL) error {
		if to.Hostname() != "api.github.com" {
			return fetch.ErrRedirectBlocked
		}
		return nil
	})
	if err != nil {
		return release{}, failedFetch("release", err)
	}
	var body struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
			URL    string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(res.Body, &body); err != nil {
		return release{}, fmt.Errorf("%w: release description: %v", errInvalid, err)
	}
	for _, a := range body.Assets {
		if !assetName.MatchString(a.Name) {
			continue
		}
		sum := sha256Hex.FindStringSubmatch(a.Digest)
		if sum == nil || body.TagName == "" || !strings.HasPrefix(a.URL, downloadPrefix) {
			return release{}, fmt.Errorf("%w: unexpected release description", errInvalid)
		}
		return release{version: body.TagName, url: a.URL, sha256: sum[1]}, nil
	}
	return release{}, fmt.Errorf("%w: the release has no English dictionary", errInvalid)
}

// write builds the new index next to the old one and reads it back.
func (s *Service) write(ctx context.Context, archive []byte, version string) error {
	f, err := os.OpenFile(s.path(tempName), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = build(ctx, bytes.NewReader(archive), f, version, s.o.MinWords)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	ix, err := openIndex(s.path(tempName))
	if err != nil {
		return err
	}
	return ix.Close()
}

// install swaps the new file in. Lookups wait for the rename; the next one
// opens the new file. If the rename fails the old file is still there.
func (s *Service) install(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	s.closeIndex() // Windows can't replace an open file
	return os.Rename(s.path(tempName), s.path(indexName))
}
