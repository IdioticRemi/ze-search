package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
)

func openProviderSecrets(raw json.RawMessage, box *secrets.Box, keyMode bool) (plain json.RawMessage, hasSecrets, wasPlaintext bool, err error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "{}" {
		return json.RawMessage("{}"), false, false, nil
	}
	if !keyMode && secrets.IsSealed(trimmed) {
		pt, err := box.Open(secrets.ProviderSecretsPurpose, trimmed)
		if err != nil {
			return nil, true, false, err
		}
		var m map[string]string
		if err := json.Unmarshal(pt, &m); err != nil {
			return nil, true, false, secrets.ErrMalformed
		}
		if len(m) == 0 {
			return json.RawMessage("{}"), false, false, nil
		}
		return json.RawMessage(pt), true, false, nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return nil, true, false, secrets.ErrMalformed
	}
	if len(m) == 0 {
		return json.RawMessage("{}"), false, false, nil
	}
	return json.RawMessage(trimmed), true, !keyMode, nil
}

func sealProviderSecrets(plain json.RawMessage, box *secrets.Box, keyMode bool) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(plain))
	if trimmed == "" || trimmed == "{}" {
		return json.RawMessage("{}"), nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return nil, errors.New("invalid secrets")
	}
	if len(m) == 0 {
		return json.RawMessage("{}"), nil
	}
	if keyMode {
		return json.RawMessage(trimmed), nil
	}
	sealed, err := box.Seal(secrets.ProviderSecretsPurpose, []byte(trimmed))
	if err != nil {
		return nil, err
	}
	return json.RawMessage(sealed), nil
}

func validateUseMode(raw, fallback api.ProviderUseMode) (api.ProviderUseMode, error) {
	if raw == "" {
		if fallback == "" {
			return api.ProviderUseAlways, nil
		}
		return fallback, nil
	}
	switch raw {
	case api.ProviderUseAlways, api.ProviderUseFallback:
		return raw, nil
	default:
		return "", errors.New("useMode must be always or fallback")
	}
}

func jsonBodiesEqual(a, b []byte) bool {
	var va, vb any
	if err := json.Unmarshal(a, &va); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &vb); err != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

// LoadInstances builds runtime providers from enabled database rows.
// In ZE_AUTH=none mode with a configured box, any legacy plaintext secret rows
// are sealed in place on startup.
func LoadInstances(ctx context.Context, st *store.Store, box *secrets.Box) ([]provider.Instance, error) {
	rows, err := st.ProviderInstances(ctx)
	if err != nil {
		return nil, err
	}
	keyMode := st.KeyMode()
	var out []provider.Instance
	for _, row := range rows {
		sec, _, wasPlaintext, secErr := openProviderSecrets(row.Secrets, box, keyMode)
		if secErr == nil && wasPlaintext && box != nil {
			if sealed, err := sealProviderSecrets(sec, box, false); err != nil {
				slog.Warn("could not seal legacy provider secrets", "provider_id", row.ID, "err", err)
			} else if err := st.UpdateProviderSecrets(ctx, row.ID, row.Secrets, sealed); err != nil {
				slog.Warn("could not persist sealed provider secrets", "provider_id", row.ID, "err", err)
			}
		}
		if !row.Enabled {
			continue
		}
		if secErr != nil {
			slog.Error("skipping provider with unreadable secrets", "provider_id", row.ID, "type", row.Type, "err", secErr)
			continue
		}
		p, err := provider.New(row.Type, row.Config, sec)
		if err != nil {
			slog.Error("skipping provider", "provider_id", row.ID, "type", row.Type, "err", err)
			continue
		}
		out = append(out, provider.Instance{ID: row.ID, Name: row.Name, Type: row.Type, UseMode: row.UseMode, Provider: p})
	}
	return out, nil
}

func (s *Server) reloadProviders(ctx context.Context) error {
	instances, err := LoadInstances(ctx, s.store, s.box)
	if err != nil {
		return err
	}
	s.search.SetInstances(instances)
	return nil
}

func (s *Server) providersResponse(ctx context.Context) (*api.ProvidersResponse, error) {
	rows, err := s.store.ProviderInstances(ctx)
	if err != nil {
		return nil, err
	}
	keyMode := s.store.KeyMode()
	out := &api.ProvidersResponse{
		Types:               provider.Types(),
		Instances:           []api.ProviderInstance{},
		EncryptionAvailable: keyMode || s.box != nil,
	}
	usageByID, usageErr := s.search.UsageStats(ctx)
	if usageErr != nil {
		slog.Warn("could not load provider usage stats", "err", usageErr)
	}
	for _, r := range rows {
		cfg := map[string]any{}
		_ = json.Unmarshal(r.Config, &cfg)
		_, hasSecrets, _, secErr := openProviderSecrets(r.Secrets, s.box, keyMode)
		inst := api.ProviderInstance{
			ID: r.ID, Type: r.Type, Name: r.Name, Enabled: r.Enabled, UseMode: r.UseMode, Position: r.Position,
			Config:     cfg,
			HasSecrets: hasSecrets,
			Status:     s.search.Status(r.ID),
		}
		if u, ok := usageByID[r.ID]; ok {
			inst.Usage = &u
		}
		if secErr != nil {
			inst.SecretError = secErr.Error()
		}
		if !r.Enabled {
			inst.Status = api.ProviderStatus{State: api.ProviderStateDisabled}
		}
		out.Instances = append(out.Instances, inst)
	}
	return out, nil
}

// GET /api/providers
func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	resp, err := s.providersResponse(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load providers")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// validateProviderInput checks the input and returns marshalled config and
// secrets (secrets nil when not provided).
func validateProviderInput(in *api.ProviderInput) (cfg, secJSON json.RawMessage, err error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 64 {
		return nil, nil, errors.New("name is required (max 64 characters)")
	}
	if in.Config == nil {
		in.Config = map[string]any{}
	}
	cfg, err = json.Marshal(in.Config)
	if err != nil {
		return nil, nil, errors.New("invalid config")
	}
	if in.Secrets != nil {
		cleaned := make(map[string]string, len(in.Secrets))
		for k, v := range in.Secrets {
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if k != "" && v != "" {
				cleaned[k] = v
			}
		}
		if secJSON, err = json.Marshal(cleaned); err != nil {
			return nil, nil, errors.New("invalid secrets")
		}
	}
	// Building the provider validates type-specific config and secrets.
	sec := secJSON
	if sec == nil {
		sec = json.RawMessage("{}")
	}
	if _, err := provider.New(in.Type, cfg, sec); err != nil {
		return nil, nil, err
	}
	return cfg, secJSON, nil
}

func writeSecretSealError(w http.ResponseWriter, err error) {
	if errors.Is(err, secrets.ErrNoKey) {
		writeError(w, http.StatusBadRequest, "no_secret_key", "set ZE_SECRET_KEY on the server to store API keys")
		return
	}
	writeError(w, http.StatusInternalServerError, "internal", "could not seal provider secrets")
}

// POST /api/providers
func (s *Server) handleCreateProvider(w http.ResponseWriter, r *http.Request) {
	var in api.ProviderInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	useMode, err := validateUseMode(in.UseMode, api.ProviderUseAlways)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_provider", err.Error())
		return
	}
	cfg, plainSecrets, err := validateProviderInput(&in)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_provider", err.Error())
		return
	}
	storedSecrets, err := sealProviderSecrets(plainSecrets, s.box, s.store.KeyMode())
	if err != nil {
		writeSecretSealError(w, err)
		return
	}
	pos, err := s.store.NextProviderPosition(r.Context())
	if err == nil {
		_, err = s.store.CreateProviderInstance(r.Context(), store.ProviderInstance{
			Type: in.Type, Name: in.Name, UseMode: useMode, Config: cfg, Secrets: storedSecrets, Enabled: in.Enabled, Position: pos,
		})
	}
	s.afterProviderChange(w, r, err)
}

// PUT /api/providers/{id}
func (s *Server) handleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid id")
		return
	}
	var in api.ProviderInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	existing, ok := s.findInstance(r.Context(), id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "provider not found")
		return
	}
	in.Type = existing.Type // type is immutable
	useMode, err := validateUseMode(in.UseMode, existing.UseMode)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_provider", err.Error())
		return
	}
	keyMode := s.store.KeyMode()
	if in.Secrets == nil {
		plainSec, _, wasPlaintext, openErr := openProviderSecrets(existing.Secrets, s.box, keyMode)
		if openErr != nil {
			// Allow disabling an instance whose stored secrets can't be decrypted
			// (e.g. after ZE_SECRET_KEY changed) without mutating its config or secrets.
			name := strings.TrimSpace(in.Name)
			if name == "" || len(name) > 64 {
				writeError(w, http.StatusBadRequest, "invalid_provider", "name is required (max 64 characters)")
				return
			}
			cfgBytes, err := json.Marshal(in.Config)
			if !in.Enabled && err == nil && (in.Config == nil || jsonBodiesEqual(cfgBytes, existing.Config)) {
				err = s.store.UpdateProviderInstance(r.Context(), store.ProviderInstance{
					ID: id, Name: name, UseMode: useMode, Config: existing.Config, Enabled: false,
				})
				s.afterProviderChange(w, r, err)
				return
			}
			writeError(w, http.StatusBadRequest, "secret_error", openErr.Error())
			return
		}
		var m map[string]string
		_ = json.Unmarshal(plainSec, &m)
		in.Secrets = m
		cfg, _, err := validateProviderInput(&in)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_provider", err.Error())
			return
		}
		var sealedToSave json.RawMessage
		if wasPlaintext && s.box != nil {
			sealedToSave, err = sealProviderSecrets(plainSec, s.box, false)
			if err != nil {
				writeSecretSealError(w, err)
				return
			}
		}
		err = s.store.UpdateProviderInstance(r.Context(), store.ProviderInstance{
			ID: id, Name: in.Name, UseMode: useMode, Config: cfg, Secrets: sealedToSave, Enabled: in.Enabled,
		})
		if err == nil && !jsonBodiesEqual(cfg, existing.Config) {
			s.search.ClearCooldown(id)
		}
		s.afterProviderChange(w, r, err)
		return
	}
	cfg, plainSecrets, err := validateProviderInput(&in)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_provider", err.Error())
		return
	}
	storedSecrets, err := sealProviderSecrets(plainSecrets, s.box, keyMode)
	if err != nil {
		writeSecretSealError(w, err)
		return
	}
	err = s.store.UpdateProviderInstance(r.Context(), store.ProviderInstance{
		ID: id, Name: in.Name, UseMode: useMode, Config: cfg, Secrets: storedSecrets, Enabled: in.Enabled,
	})
	if err == nil {
		s.search.ClearCooldown(id)
	}
	s.afterProviderChange(w, r, err)
}

// DELETE /api/providers/{id}
func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid id")
		return
	}
	if err := s.store.DeleteProviderInstance(r.Context(), id); err != nil {
		s.afterProviderChange(w, r, err)
		return
	}
	// Reload runtime providers before clearing buffered usage so no new or
	// late in-flight searches can re-record deltas for the deleted ID.
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := s.reloadProviders(cleanupCtx); err != nil {
		slog.Error("reload providers failed", "err", err)
	}
	if ferr := s.search.ForgetInstanceUsage(cleanupCtx, id); ferr != nil {
		slog.Warn("could not clear deleted provider usage stats", "provider_id", id, "err", ferr)
	}
	s.handleListProviders(w, r)
}

// PUT /api/providers/order
func (s *Server) handleReorderProviders(w http.ResponseWriter, r *http.Request) {
	var in api.ProviderOrder
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	s.afterProviderChange(w, r, s.store.ReorderProviderInstances(r.Context(), in.IDs))
}

func (s *Server) afterProviderChange(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "provider not found")
		return
	case errors.Is(err, store.ErrDuplicateProvider), err != nil && strings.Contains(err.Error(), "UNIQUE"):
		writeError(w, http.StatusConflict, "duplicate_name", "a provider with this name already exists")
		return
	case err != nil:
		slog.Error("provider change", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not save provider")
		return
	}
	if err := s.reloadProviders(r.Context()); err != nil {
		slog.Error("reload providers", "err", err)
	}
	s.handleListProviders(w, r)
}

func (s *Server) findInstance(ctx context.Context, id int64) (store.ProviderInstance, bool) {
	rows, err := s.store.ProviderInstances(ctx)
	if err != nil {
		return store.ProviderInstance{}, false
	}
	for _, row := range rows {
		if row.ID == id {
			return row, true
		}
	}
	return store.ProviderInstance{}, false
}

// POST /api/providers/test — tests an unsaved configuration. When id is
// given and secrets are omitted, the stored secrets are used.
func (s *Server) handleTestProvider(w http.ResponseWriter, r *http.Request) {
	var in struct {
		api.ProviderInput
		ID int64 `json:"id,omitempty"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if in.ID != 0 && in.Secrets == nil {
		if existing, ok := s.findInstance(r.Context(), in.ID); ok {
			plainSec, _, _, err := openProviderSecrets(existing.Secrets, s.box, s.store.KeyMode())
			if err != nil {
				writeJSON(w, http.StatusOK, api.ProviderTestResult{OK: false, Message: err.Error()})
				return
			}
			_ = json.Unmarshal(plainSec, &in.Secrets)
		}
	}
	if in.Name == "" {
		in.Name = "test"
	}
	cfg, secJSON, err := validateProviderInput(&in.ProviderInput)
	if err != nil {
		writeJSON(w, http.StatusOK, api.ProviderTestResult{OK: false, Message: err.Error()})
		return
	}
	if secJSON == nil {
		secJSON = json.RawMessage("{}")
	}
	p, _ := provider.New(in.Type, cfg, secJSON)
	t, ok := p.(provider.Tester)
	if !ok {
		writeJSON(w, http.StatusOK, api.ProviderTestResult{OK: true, Message: "Configuration is valid (this provider has no live test)."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res, err := t.Test(ctx)
	if err != nil {
		res = &api.ProviderTestResult{OK: false, Message: err.Error()}
	}
	writeJSON(w, http.StatusOK, res)
}
