package pages

import (
	"context"
	"sync"
)

// limiter caps concurrent page reading across the server and per profile.
type limiter struct {
	sem     chan struct{}
	scopeMu sync.Mutex
	scopes  map[string]*pageScopeSlot
}

type pageScopeSlot struct {
	sem  chan struct{}
	refs int
}

const perScopePagesLimit = 1

func newLimiter(global int) *limiter {
	return &limiter{sem: make(chan struct{}, global), scopes: map[string]*pageScopeSlot{}}
}

// acquire waits for a slot until ctx ends. An empty scope has no cap of its own.
func (l *limiter) acquire(ctx context.Context, scope string) (func(), error) {
	var held []chan struct{}
	var releaseRef func()
	if scope != "" {
		l.scopeMu.Lock()
		slot := l.scopes[scope]
		if slot == nil {
			slot = &pageScopeSlot{sem: make(chan struct{}, perScopePagesLimit)}
			l.scopes[scope] = slot
		}
		slot.refs++
		l.scopeMu.Unlock()
		releaseRef = func() {
			l.scopeMu.Lock()
			if sl := l.scopes[scope]; sl != nil {
				if sl.refs--; sl.refs == 0 {
					delete(l.scopes, scope)
				}
			}
			l.scopeMu.Unlock()
		}
		select {
		case slot.sem <- struct{}{}:
			held = append(held, slot.sem)
		case <-ctx.Done():
			releaseRef()
			return nil, ctx.Err()
		}
	}
	select {
	case l.sem <- struct{}{}:
		held = append(held, l.sem)
	case <-ctx.Done():
		for _, c := range held {
			<-c
		}
		if releaseRef != nil {
			releaseRef()
		}
		return nil, ctx.Err()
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
