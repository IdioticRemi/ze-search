package search

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

const (
	pollType      = "polltest"
	pollOtherType = "polltest-other"
)

func init() {
	none := func(json.RawMessage, json.RawMessage) (provider.Provider, error) { return nil, errors.New("test only") }
	provider.Register(api.ProviderType{Type: pollType, Name: "Poll test"}, none)
	provider.Register(api.ProviderType{Type: pollOtherType, Name: "Poll test other"}, none)
}

// Polls only contact the provider types the user confirmed, and recheck
// their caller's state only once admitted (admission can wait behind
// foreground searches of the same profile).
func TestPollUsesConfirmedTypesAndRechecksAfterAdmission(t *testing.T) {
	confirmed, other := &stubProvider{}, &stubProvider{}
	svc := NewService([]provider.Instance{
		{ID: 1, Type: pollType, UseMode: api.ProviderUseAlways, Provider: confirmed},
		{ID: 2, Type: pollOtherType, UseMode: api.ProviderUseAlways, Provider: other},
	})
	ctx := context.Background()
	r := Request{Scope: "prf", Text: "q", Vertical: provider.VerticalWeb, Language: "auto"}

	if _, err := svc.Poll(ctx, r, PollOptions{}); !errors.Is(err, ErrNoProviders) {
		t.Fatalf("no confirmed types: %v", err)
	}

	// Both slots are taken by foreground searches.
	var held []func()
	for range perScopeSearchLimit {
		release, err := svc.acquireScope(ctx, "prf")
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, release)
	}
	readied := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		_, err := svc.Poll(ctx, r, PollOptions{Types: []string{pollType}, Ready: func(context.Context) (bool, error) {
			readied <- struct{}{}
			return false, nil // e.g. paused while waiting
		}})
		done <- err
	}()
	// Wait until the poll is queued for a slot; Ready must not have run yet.
	deadline := time.Now().Add(5 * time.Second)
	for {
		svc.scopeMu.Lock()
		waiting := svc.scopes["prf"].refs == perScopeSearchLimit+1
		svc.scopeMu.Unlock()
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("poll finished without waiting for admission: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("poll never queued for admission")
		}
		runtime.Gosched()
	}
	select {
	case <-readied:
		t.Fatal("Ready ran before the poll was admitted")
	default:
	}
	for _, release := range held {
		release()
	}
	if err := <-done; !errors.Is(err, ErrPollSkipped) {
		t.Fatalf("skipped poll = %v", err)
	}
	if confirmed.calls.Load()+other.calls.Load() != 0 {
		t.Fatal("a skipped poll contacted a provider")
	}

	// Eligibility is decided after admission: a provider switched to
	// fallback while the poll waited is not contacted.
	_, err := svc.Poll(ctx, r, PollOptions{Types: []string{pollType}, Ready: func(context.Context) (bool, error) {
		svc.SetInstances([]provider.Instance{
			{ID: 1, Type: pollType, UseMode: api.ProviderUseFallback, Provider: confirmed},
			{ID: 2, Type: pollOtherType, UseMode: api.ProviderUseAlways, Provider: other},
		})
		return true, nil
	}})
	if !errors.Is(err, ErrNoProviders) || confirmed.calls.Load()+other.calls.Load() != 0 {
		t.Fatalf("provider made ineligible during admission: err=%v calls=%d", err, confirmed.calls.Load()+other.calls.Load())
	}
	svc.SetInstances([]provider.Instance{
		{ID: 1, Type: pollType, UseMode: api.ProviderUseAlways, Provider: confirmed},
		{ID: 2, Type: pollOtherType, UseMode: api.ProviderUseAlways, Provider: other},
	})

	if _, err := svc.Poll(ctx, r, PollOptions{Types: []string{pollType}}); err != nil {
		t.Fatal(err)
	}
	if confirmed.calls.Load() != 1 || other.calls.Load() != 0 {
		t.Fatalf("calls: confirmed=%d other=%d", confirmed.calls.Load(), other.calls.Load())
	}
}
