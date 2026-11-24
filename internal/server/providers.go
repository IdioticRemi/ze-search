package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/store"
)

// LoadInstances builds runtime providers from enabled database rows.
func LoadInstances(ctx context.Context, st *store.Store) ([]provider.Instance, error) {
	rows, err := st.ProviderInstances(ctx)
	if err != nil {
		return nil, err
	}
	var out []provider.Instance
	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		p, err := provider.New(row.Type, row.Config, row.Secrets)
		if err != nil {
			slog.Error("skipping provider", "provider_id", row.ID, "type", row.Type, "err", err)
			continue
		}
		out = append(out, provider.Instance{ID: row.ID, Name: row.Name, Type: row.Type, Provider: p})
	}
	return out, nil
}

func (s *Server) reloadProviders(ctx context.Context) error {
	instances, err := LoadInstances(ctx, s.store)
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
	out := &api.ProvidersResponse{Types: provider.Types(), Instances: []api.ProviderInstance{}}
	for _, r := range rows {
		cfg := map[string]any{}
		_ = json.Unmarshal(r.Config, &cfg)
		inst := api.ProviderInstance{
			ID: r.ID, Type: r.Type, Name: r.Name, Enabled: r.Enabled, Position: r.Position,
			Config:     cfg,
			HasSecrets: len(r.Secrets) > 2, // anything but "{}"
			Status:     s.search.Status(r.ID),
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
func validateProviderInput(in *api.ProviderInput) (cfg, secrets json.RawMessage, err error) {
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
		if secrets, err = json.Marshal(in.Secrets); err != nil {
			return nil, nil, errors.New("invalid secrets")
		}
	}
	// Building the provider validates type-specific config.
	sec := secrets
	if sec == nil {
		sec = json.RawMessage("{}")
	}
	if _, err := provider.New(in.Type, cfg, sec); err != nil {
		return nil, nil, err
	}
	return cfg, secrets, nil
}

// POST /api/providers
func (s *Server) handleCreateProvider(w http.ResponseWriter, r *http.Request) {
	var in api.ProviderInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	cfg, secrets, err := validateProviderInput(&in)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_provider", err.Error())
		return
	}
	pos, err := s.store.NextProviderPosition(r.Context())
	if err == nil {
		_, err = s.store.CreateProviderInstance(r.Context(), store.ProviderInstance{
			Type: in.Type, Name: in.Name, Config: cfg, Secrets: secrets, Enabled: in.Enabled, Position: pos,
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
	if in.Secrets == nil {
		// Validate with the stored secrets.
		var m map[string]string
		_ = json.Unmarshal(existing.Secrets, &m)
		in.Secrets = m
		cfg, _, err := validateProviderInput(&in)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_provider", err.Error())
			return
		}
		err = s.store.UpdateProviderInstance(r.Context(), store.ProviderInstance{ID: id, Name: in.Name, Config: cfg, Enabled: in.Enabled})
		s.afterProviderChange(w, r, err)
		return
	}
	cfg, secrets, err := validateProviderInput(&in)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_provider", err.Error())
		return
	}
	err = s.store.UpdateProviderInstance(r.Context(), store.ProviderInstance{ID: id, Name: in.Name, Config: cfg, Secrets: secrets, Enabled: in.Enabled})
	s.afterProviderChange(w, r, err)
}

// DELETE /api/providers/{id}
func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid id")
		return
	}
	s.afterProviderChange(w, r, s.store.DeleteProviderInstance(r.Context(), id))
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
			_ = json.Unmarshal(existing.Secrets, &in.Secrets)
		}
	}
	if in.Name == "" {
		in.Name = "test"
	}
	cfg, secrets, err := validateProviderInput(&in.ProviderInput)
	if err != nil {
		writeJSON(w, http.StatusOK, api.ProviderTestResult{OK: false, Message: err.Error()})
		return
	}
	if secrets == nil {
		secrets = json.RawMessage("{}")
	}
	p, _ := provider.New(in.Type, cfg, secrets)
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
