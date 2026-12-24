// Package translate recognises searches that ask for a translation, and gets
// one from an optional service that the owner runs.
//
// The service is a trusted address from installation management, like the AI
// endpoint, so this package has its own HTTP client. It has to speak the DeepLX
// API, as MTranServer and LinguaSpark do. Text is never logged or stored, and
// there is no other service to fall back on.
package translate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const (
	settingsKey = "translate"
	defaultPath = "/deeplx"

	// MaxText is in characters. Swapping sends a translation back, which can be
	// a good deal longer than any search.
	MaxText = 2000
	// maxAnswer bounds a response: a translation and some metadata.
	maxAnswer = 64 << 10
	// timeout leaves room for loading a model, which takes about a second.
	timeout = 20 * time.Second
	// testTimeout also leaves room for downloading one.
	testTimeout = 60 * time.Second
	// maxConcurrent bounds the CPU and memory a small server spends on this.
	maxConcurrent = 4
)

var (
	ErrOff         = errors.New("translation is not enabled")
	ErrBusy        = errors.New("too many translations in progress")
	ErrTimeout     = errors.New("the translation service took too long")
	ErrUnreachable = errors.New("the translation service can't be reached")
	ErrFailed      = errors.New("the translation service returned no translation")
)

type settings struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

type Service struct {
	store *store.Store
	http  *http.Client
	slots chan struct{}

	timeout time.Duration // of one translation; tests shorten it

	mu  sync.RWMutex
	cfg settings
}

func NewService(ctx context.Context, st *store.Store) (*Service, error) {
	s := &Service{
		store: st,
		http: &http.Client{
			// No proxy from the environment and no redirects: the text goes to
			// the configured address or nowhere.
			Transport: &http.Transport{
				DialContext:         (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
				TLSHandshakeTimeout: 5 * time.Second,
				MaxIdleConns:        maxConcurrent,
				MaxIdleConnsPerHost: maxConcurrent,
				IdleConnTimeout:     30 * time.Second,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		slots:   make(chan struct{}, maxConcurrent),
		timeout: timeout,
	}
	if err := st.Setting(ctx, settingsKey, &s.cfg); err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("load translation settings: %w", err)
	}
	return s, nil
}

func (s *Service) Config() api.TranslateConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return api.TranslateConfig{Enabled: s.cfg.Enabled, URL: s.cfg.URL}
}

// Enabled reports whether there is a service to ask.
func (s *Service) Enabled() bool { return s.Config().Enabled }

// Update validates and stores new settings. The error is fit to show.
func (s *Service) Update(ctx context.Context, in api.TranslateConfigInput) error {
	next := settings{Enabled: in.Enabled}
	if strings.TrimSpace(in.URL) != "" {
		var err error
		if next.URL, err = address(in.URL); err != nil {
			return err
		}
	} else if in.Enabled {
		return errors.New("enter the address of the translation service first")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.SetSetting(ctx, settingsKey, next); err != nil {
		return errors.New("could not save the translation settings")
	}
	s.cfg = next
	return nil
}

func address(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return "", errors.New("enter an address like http://mtranserver:8989")
	}
	// These could hold a password, and this address isn't stored as a secret.
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the address can't have a user name, password, query or fragment")
	}
	if strings.Trim(u.Path, "/") == "" {
		u.Path = defaultPath
	}
	return u.String(), nil
}

// Translate returns the translation and the language of the text, which is
// Auto when that was asked for and the service doesn't say what it detected.
func (s *Service) Translate(ctx context.Context, from, to, text string) (translation, detected string, err error) {
	cfg := s.Config()
	if !cfg.Enabled {
		return "", "", ErrOff
	}
	return s.ask(ctx, cfg.URL, s.timeout, from, to, text)
}

// Test translates a fixed phrase there and back, at an address that doesn't
// have to be saved yet.
func (s *Service) Test(ctx context.Context, raw string) (sample string, err error) {
	addr, err := address(raw)
	if err != nil {
		return "", err
	}
	ja, _, err := s.ask(ctx, addr, testTimeout, "en", "ja", "The station is nearby.")
	if err != nil {
		return "", err
	}
	if !HasJapanese(ja) {
		return "", ErrFailed
	}
	en, _, err := s.ask(ctx, addr, testTimeout, "ja", "en", ja)
	if err != nil {
		return "", err
	}
	if HasJapanese(en) {
		return "", ErrFailed
	}
	return ja, nil
}

func (s *Service) ask(ctx context.Context, addr string, limit time.Duration, from, to, text string) (translation, detected string, err error) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return "", "", ErrBusy
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	code := func(lang string) string {
		if lang == Auto {
			return lang
		}
		return strings.ToUpper(lang)
	}
	body, err := json.Marshal(map[string]string{"text": text, "source_lang": code(from), "target_lang": code(to)})
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, addr, bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ze-search")

	// Errors from here on could repeat the text or the address, so only their
	// kind is passed on.
	fail := func(otherwise error) error {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return ErrTimeout
		case ctx.Err() != nil:
			return context.Canceled
		}
		return otherwise
	}
	res, err := s.http.Do(req)
	if err != nil {
		return "", "", fail(ErrUnreachable)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err != nil {
		return "", "", fail(ErrUnreachable)
	}
	var out struct {
		Code   int    `json:"code"`
		Data   string `json:"data"`
		Source string `json:"source_lang"`
	}
	if res.StatusCode != http.StatusOK || len(raw) > maxAnswer || !utf8.Valid(raw) || json.Unmarshal(raw, &out) != nil ||
		out.Code != http.StatusOK || strings.TrimSpace(out.Data) == "" {
		return "", "", ErrFailed
	}
	if from == Auto {
		if d := strings.ToLower(out.Source); slices.Contains(Languages, d) {
			from = d
		}
	}
	return strings.TrimSpace(out.Data), from, nil
}
