package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/cache"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const (
	settingsKey   = "ai"
	apiKeyPurpose = "ai.apiKey"
	answerTTL     = 30 * time.Minute
	maxConcurrent = 2
)

var (
	ErrDisabled      = errors.New("AI answers are not enabled")
	ErrNotConfigured = errors.New("AI endpoint or model is not configured")
	ErrBusy          = errors.New("too many AI requests in progress")
	// ErrKeyEndpointChanged: the endpoint changed but no key was given for it.
	ErrKeyEndpointChanged = errors.New("the endpoint changed: enter the API key for the new endpoint, or remove the stored key")
)

func normalizeBase(u string) string { return strings.TrimRight(strings.TrimSpace(u), "/") }

// settings is the persisted form (app_settings["ai"]).
type settings struct {
	Enabled      bool   `json:"enabled"`
	BaseURL      string `json:"baseUrl"`
	Model        string `json:"model"`
	MaxTokens    int    `json:"maxTokens,omitempty"`
	APIKeySealed string `json:"apiKeySealed,omitempty"`
	ReadPages    bool   `json:"readPages,omitempty"`
}

// Service owns AI configuration, the encrypted API key, a small answer
// cache (so back-navigation replays instantly) and a concurrency cap.
type Service struct {
	store *store.Store
	box   *secrets.Box

	mu  sync.RWMutex
	cfg settings

	answers *cache.LRU[string]
	sem     chan struct{}
	scopeMu sync.Mutex
	scopes  map[string]*aiScopeSlot
}

type aiScopeSlot struct {
	sem  chan struct{}
	refs int
}

const perScopeConcurrent = 1

func NewService(ctx context.Context, st *store.Store, box *secrets.Box) (*Service, error) {
	s := &Service{store: st, box: box, answers: cache.NewLRU[string](200), sem: make(chan struct{}, maxConcurrent), scopes: map[string]*aiScopeSlot{}}
	if err := st.Setting(ctx, settingsKey, &s.cfg); err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	return s, nil
}

// Capabilities returns only profile-safe AI availability flags without
// disclosing endpoint URLs, model names or credential metadata.
func (s *Service) Capabilities() api.AICapabilities {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return api.AICapabilities{
		Enabled:   s.cfg.Enabled && s.cfg.BaseURL != "" && s.cfg.Model != "",
		ReadPages: s.cfg.ReadPages,
	}
}

// Config returns the redacted configuration.
func (s *Service) Config() api.AIConfig {
	s.mu.RLock()
	cfg := s.cfg
	s.mu.RUnlock()
	out := api.AIConfig{
		Enabled: cfg.Enabled, BaseURL: cfg.BaseURL, Model: cfg.Model, MaxTokens: cfg.MaxTokens,
		HasAPIKey:           cfg.APIKeySealed != "",
		EncryptionAvailable: s.box != nil,
		ReadPages:           cfg.ReadPages,
	}
	if cfg.APIKeySealed != "" {
		if _, err := s.box.Open(apiKeyPurpose, cfg.APIKeySealed); err != nil {
			out.APIKeyError = err.Error()
		}
	}
	return out
}

// Ready reports whether answers can be requested.
func (s *Service) Ready() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Enabled && s.cfg.BaseURL != "" && s.cfg.Model != ""
}

// Update validates and persists new settings.
func (s *Service) Update(ctx context.Context, in api.AIConfigInput) (api.AIConfig, error) {
	s.mu.Lock()
	next := s.cfg
	s.mu.Unlock()

	prevBase := next.BaseURL
	next.Enabled = in.Enabled
	next.BaseURL = normalizeBase(in.BaseURL)
	if next.BaseURL != prevBase && next.APIKeySealed != "" && in.APIKey == nil {
		// Never carry a key over to a different endpoint implicitly.
		return api.AIConfig{}, ErrKeyEndpointChanged
	}
	next.Model = strings.TrimSpace(in.Model)
	if in.MaxTokens < 0 || in.MaxTokens > 32000 {
		return api.AIConfig{}, errors.New("max tokens must be between 0 and 32000")
	}
	next.MaxTokens = in.MaxTokens
	next.ReadPages = in.ReadPages
	if next.BaseURL != "" {
		if _, err := NewClient(next.BaseURL, "", 0); err != nil {
			return api.AIConfig{}, err
		}
	}
	if next.Enabled && (next.BaseURL == "" || next.Model == "") {
		return api.AIConfig{}, errors.New("set an endpoint URL and a model before enabling AI answers")
	}
	if in.APIKey != nil {
		key := strings.TrimSpace(*in.APIKey)
		if key == "" {
			next.APIKeySealed = ""
		} else {
			sealed, err := s.box.Seal(apiKeyPurpose, []byte(key))
			if err != nil {
				return api.AIConfig{}, err
			}
			next.APIKeySealed = sealed
		}
	}
	if err := s.store.SetSetting(ctx, settingsKey, next); err != nil {
		return api.AIConfig{}, err
	}
	s.mu.Lock()
	s.cfg = next
	s.mu.Unlock()
	s.answers.Purge()
	return s.Config(), nil
}

func (s *Service) storedKey(cfg settings) (string, error) {
	if cfg.APIKeySealed == "" {
		return "", nil
	}
	b, err := s.box.Open(apiKeyPurpose, cfg.APIKeySealed)
	if err != nil {
		return "", fmt.Errorf("stored API key unusable: %w", err)
	}
	return string(b), nil
}

// Models discovers models. With req == nil (or an empty BaseURL) the saved
// endpoint is used; req.APIKey == nil means "use the stored key".
func (s *Service) Models(ctx context.Context, req *api.AIModelsRequest) ([]string, error) {
	s.mu.RLock()
	cfg := s.cfg
	s.mu.RUnlock()
	base := cfg.BaseURL
	if req != nil && strings.TrimSpace(req.BaseURL) != "" {
		base = normalizeBase(req.BaseURL)
	}
	if base == "" {
		return nil, ErrNotConfigured
	}
	var key string
	switch {
	case req != nil && req.APIKey != nil:
		key = strings.TrimSpace(*req.APIKey)
	case base == cfg.BaseURL:
		// The stored key is only ever sent to the endpoint it was saved for.
		k, err := s.storedKey(cfg)
		if err != nil {
			return nil, err
		}
		key = k
	}
	c, err := NewClient(base, key, 15*time.Second)
	if err != nil {
		return nil, err
	}
	return c.Models(ctx)
}

// ReadPages reports whether "Go deeper" (reading result pages) is on.
func (s *Service) ReadPages() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.ReadPages
}

// Model returns the configured model name.
func (s *Service) Model() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Model
}

// Cached returns a recent complete answer for the same question, sources
// and configuration, if any.
func (s *Service) Cached(question string, sources []Source) (string, bool) {
	return s.CachedScoped("", question, sources)
}

// CachedScoped returns a recent complete answer scoped to principal.
func (s *Service) CachedScoped(scope, question string, sources []Source) (string, bool) {
	s.mu.RLock()
	cfg := s.cfg
	s.mu.RUnlock()
	return s.answers.Get(cacheKey(scope, cfg, question, sources))
}

// Answer streams a grounded answer to emit. Complete answers are cached
// (see Cached); partial or failed answers never are.
func (s *Service) Answer(ctx context.Context, question string, sources []Source, emit func(string) error) error {
	return s.AnswerScoped(ctx, "", question, sources, emit)
}

// AnswerScoped streams a grounded answer scoped to principal.
func (s *Service) AnswerScoped(ctx context.Context, scope, question string, sources []Source, emit func(string) error) error {
	return s.stream(ctx, scope, func(now time.Time) []Message { return BuildMessages(question, sources, now) },
		func(cfg settings) string { return cacheKey(scope, cfg, question, sources) }, false, emit)
}

// FollowUp streams the answer to the last user turn of a follow-up thread
// (see BuildConversation). It shares the concurrency cap with Answer but is
// never cached: the key would be the whole thread and would almost never hit.
func (s *Service) FollowUp(ctx context.Context, question string, sources []Source, turns []Message, emit func(string) error) error {
	return s.FollowUpScoped(ctx, "", question, sources, turns, emit)
}

// FollowUpScoped streams a follow-up answer with per-principal admission control.
func (s *Service) FollowUpScoped(ctx context.Context, scope, question string, sources []Source, turns []Message, emit func(string) error) error {
	return s.stream(ctx, scope, func(now time.Time) []Message { return BuildConversation(question, sources, turns, now) }, nil, false, emit)
}

func (s *Service) acquire(ctx context.Context, scope string) (func(), error) {
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	var held []chan struct{}
	var releaseRef func()
	if scope != "" {
		s.scopeMu.Lock()
		slot := s.scopes[scope]
		if slot == nil {
			slot = &aiScopeSlot{sem: make(chan struct{}, perScopeConcurrent)}
			s.scopes[scope] = slot
		}
		slot.refs++
		s.scopeMu.Unlock()
		releaseRef = func() {
			s.scopeMu.Lock()
			if sl := s.scopes[scope]; sl != nil {
				if sl.refs--; sl.refs == 0 {
					delete(s.scopes, scope)
				}
			}
			s.scopeMu.Unlock()
		}
		select {
		case slot.sem <- struct{}{}:
			held = append(held, slot.sem)
		case <-ctx.Done():
			releaseRef()
			return nil, ctx.Err()
		case <-timer.C:
			releaseRef()
			return nil, ErrBusy
		}
	}
	select {
	case s.sem <- struct{}{}:
		held = append(held, s.sem)
	case <-ctx.Done():
		for _, c := range held {
			<-c
		}
		if releaseRef != nil {
			releaseRef()
		}
		return nil, ctx.Err()
	case <-timer.C:
		for _, c := range held {
			<-c
		}
		if releaseRef != nil {
			releaseRef()
		}
		return nil, ErrBusy
	}
	return func() {
		for _, c := range held {
			<-c
		}
		if releaseRef != nil {
			releaseRef()
		}
	}, nil
}

// stream runs one chat completion under the concurrency cap. A non-nil key
// caches the complete answer under that key. With whole set, an answer that the
// token limit cut off is ErrTruncated instead of a success.
func (s *Service) stream(ctx context.Context, scope string, build func(time.Time) []Message, key func(settings) string, whole bool, emit func(string) error) error {
	s.mu.RLock()
	cfg := s.cfg
	s.mu.RUnlock()
	if !cfg.Enabled {
		return ErrDisabled
	}
	if cfg.BaseURL == "" || cfg.Model == "" {
		return ErrNotConfigured
	}

	release, err := s.acquire(ctx, scope)
	if err != nil {
		return err
	}
	defer release()

	apiKey, err := s.storedKey(cfg)
	if err != nil {
		return err
	}
	c, err := NewClient(cfg.BaseURL, apiKey, 2*time.Minute)
	if err != nil {
		return err
	}
	var full strings.Builder
	err = c.Stream(ctx, ChatOptions{Model: cfg.Model, MaxTokens: cfg.MaxTokens, Temperature: 0.2},
		build(time.Now()),
		func(delta string) error {
			full.WriteString(delta)
			return emit(delta)
		})
	if errors.Is(err, ErrTruncated) && !whole {
		err = nil
	}
	if err == nil && full.Len() > 0 && key != nil {
		s.answers.Set(key(cfg), full.String(), answerTTL)
	}
	return err
}

func cacheKey(scope string, cfg settings, question string, sources []Source) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d\x00%s", scope, cfg.BaseURL, cfg.Model, cfg.MaxTokens, strings.TrimSpace(question))
	// Key on the exact evidence given to the model, not just URLs: snippets
	// change over time and different filters can return the same URLs.
	for i, src := range sources {
		if i >= MaxSources {
			break
		}
		// A deeper answer is keyed on the page text it was given, so it never
		// replays as (or in place of) the snippet answer.
		for _, p := range src.Passages {
			fmt.Fprintf(h, "%c%s", 2, p)
		}
		fmt.Fprintf(h, "\x00%s\x01%s\x01%s", src.URL, src.Title, src.Snippet)
	}
	return hex.EncodeToString(h.Sum(nil))
}
