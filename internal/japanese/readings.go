package japanese

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/ikawaha/kagome-dict/dict"
	"github.com/ikawaha/kagome/v2/tokenizer"

	"github.com/IdioticRemi/ze-search/internal/api"
)

const (
	// ReadingsURL is the IPA dictionary of kagome (kagome-dict/ipa v1.2.7),
	// which importing its package would embed in the binary. The commit and the
	// checksum are pinned: a newer one needs a new version of ze-search.
	ReadingsURL    = "https://raw.githubusercontent.com/ikawaha/kagome-dict/9a521be947bb872248a98be1e1d819dae3ef3e4f/ipa/ipa.dict"
	readingsSHA256 = "19bacdfe1a33ba50054d77192f062f1696089a48a9d8e20863b716ff4af6adf3"

	// SampleReadingsSHA256 is for testdata/ipadic-sample.dict, a small part of
	// that dictionary for tests and the offline dev stack.
	SampleReadingsSHA256 = "689e69a8eb3fbf8e59a926c2981f5236679443d8b8b83087fe3284655ee351eb"

	// maxReadingsUnpacked bounds what the file unpacks to (41 MB).
	maxReadingsUnpacked = 256 << 20

	// MaxReadings is the longest text to analyse, in characters. Translations
	// are of up to 2,000 and can be longer than the original.
	MaxReadings = 4000

	// maxAnalyses run at once. More wait, for up to readingsWait.
	maxAnalyses  = 2
	readingsWait = 10 * time.Second

	// readingsIdle is a balance: loading takes about a second, and the
	// dictionary some 100 MB.
	readingsIdle = 5 * time.Minute
)

// ErrBusy means that too many texts are being analysed.
var ErrBusy = errors.New("japanese: too many analyses")

// readings holds the dictionary for readings while it is in use.
type readings struct {
	slots chan struct{}
	idle  time.Duration

	mu        sync.Mutex // held while loading, so it happens once
	tokenizer *tokenizer.Tokenizer
	timer     *time.Timer
	used      int // counts uses, so a late timer doesn't release a dictionary in use
}

func newReadings(idle time.Duration) readings {
	return readings{slots: make(chan struct{}, maxAnalyses), idle: idle}
}

// get returns the loaded dictionary, or loads it, and postpones its release.
func (r *readings) get(ctx context.Context, load func() (*tokenizer.Tokenizer, error)) (*tokenizer.Tokenizer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil { // while another one was loading
		return nil, err
	}
	if r.tokenizer == nil {
		t, err := load()
		if t == nil {
			return nil, err
		}
		r.tokenizer = t
	}
	if r.timer != nil {
		r.timer.Stop()
	}
	r.used++
	used := r.used
	r.timer = time.AfterFunc(r.idle, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.used == used {
			r.drop()
		}
	})
	return r.tokenizer, nil
}

// release forgets the dictionary now. An analysis that is running finishes.
func (r *readings) release() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.drop()
}

// drop is called with mu held.
func (r *readings) drop() {
	if r.tokenizer == nil {
		return
	}
	r.timer.Stop()
	r.tokenizer, r.timer = nil, nil
	// Kagome's pool of work space points at the dictionary. A pool is emptied
	// by the second collection after its last use.
	runtime.GC()
	debug.FreeOSMemory()
}

// Readings cuts a text into words with the readings of their kanji. Available
// is false when the feature is off or a dictionary isn't there yet. Nothing
// is contacted, and the text is never logged.
func (s *Service) Readings(ctx context.Context, text string) (api.ReadingsAnswer, error) {
	none := api.ReadingsAnswer{Words: []api.ReadingsWord{}}
	wait, cancel := context.WithTimeout(ctx, readingsWait)
	defer cancel()
	select {
	case s.readings.slots <- struct{}{}:
		defer func() { <-s.readings.slots }()
	case <-wait.Done():
		if ctx.Err() != nil {
			return none, ctx.Err()
		}
		return none, ErrBusy
	}
	if err := ctx.Err(); err != nil { // both were possible
		return none, err
	}
	// Without the other dictionary, 一人 would be いちにん.
	index, release, err := s.acquire()
	if index == nil {
		return none, err
	}
	release()
	t, err := s.readings.get(ctx, s.loadReadings)
	if t == nil {
		return none, err
	}
	index, release, err = s.acquire()
	if index == nil {
		return none, err
	}
	defer release()
	words, err := analyze(t, index, text)
	if err != nil {
		return none, err
	}
	return api.ReadingsAnswer{Available: true, Words: append(none.Words, words...)}, nil
}

// readingsName has the start of the checksum, so the file of another version
// of ze-search isn't taken for this one.
func (s *Service) readingsName() string {
	return "japanese-readings-" + s.o.ReadingsSHA256[:12] + ".dict"
}

func (s *Service) hasReadings() bool {
	_, err := os.Stat(s.path(s.readingsName()))
	return err == nil
}

// removeReadings deletes all files for readings but the one to keep.
func (s *Service) removeReadings(keep string) error {
	files, err := os.ReadDir(s.o.Dir)
	for _, f := range files {
		if strings.HasPrefix(f.Name(), "japanese-readings-") && f.Name() != keep {
			err = errors.Join(err, removeFile(s.path(f.Name())))
		}
	}
	return err
}

// loadReadings reads the dictionary into memory. It returns nil when there is
// none. A damaged file is removed and downloaded again.
func (s *Service) loadReadings() (*tokenizer.Tokenizer, error) {
	s.mu.RLock()
	on := s.settings.Enabled && !s.closed
	s.mu.RUnlock()
	if !on {
		return nil, nil
	}
	path := s.path(s.readingsName())
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !hasSum(b, s.o.ReadingsSHA256) {
		slog.Warn("the dictionary for Japanese readings is damaged; downloading it again")
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.update != nil {
			return nil, nil // it may be replacing the file right now
		}
		if err := removeFile(path); err != nil {
			return nil, err
		}
		s.schedule()
		return nil, nil
	}
	t, err := parseReadings(b)
	b = nil
	debug.FreeOSMemory() // loading leaves about as much garbage as it keeps
	return t, err
}

func parseReadings(b []byte) (*tokenizer.Tokenizer, error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalid, err)
	}
	var size uint64
	for _, f := range z.File {
		size += min(f.UncompressedSize64, maxReadingsUnpacked+1)
	}
	if size > maxReadingsUnpacked {
		return nil, fmt.Errorf("%w: unpacks to too much", errInvalid)
	}
	d, err := dict.Load(z, true)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalid, err)
	}
	return tokenizer.New(d, tokenizer.OmitBosEos())
}

// fetchReadings installs the dictionary for readings unless it is there.
func (s *Service) fetchReadings(ctx context.Context) error {
	if s.hasReadings() {
		return nil
	}
	b, err := s.download(ctx, ReadingsURL, s.o.ReadingsSHA256)
	if err != nil {
		return err
	}
	name := s.readingsName()
	temp := s.path(name + ".tmp")
	defer removeFile(temp) // gone already after a success
	if err := writeFile(temp, b); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(temp, s.path(name)); err != nil {
		return err
	}
	return s.removeReadings(name)
}

func writeFile(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}
