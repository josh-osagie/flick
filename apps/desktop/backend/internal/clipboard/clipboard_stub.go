//go:build !windows

package clipboard

import (
	"context"
	"sync"
)

// StubEngine is a non-Windows in-memory fallback implementing Engine.
type StubEngine struct {
	mu    sync.RWMutex
	text  string
	files []string
}

// New returns a non-Windows stub clipboard engine.
func New() Engine {
	return &StubEngine{}
}

func (e *StubEngine) ReadText() (string, bool, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.text, false, nil
}

func (e *StubEngine) WriteText(text string) error {
	e.mu.Lock()
	e.text = text
	e.mu.Unlock()
	return nil
}

func (e *StubEngine) WriteFiles(paths []string) error {
	e.mu.Lock()
	cp := make([]string, len(paths))
	copy(cp, paths)
	e.files = cp
	e.mu.Unlock()
	return nil
}

func (e *StubEngine) Watch(ctx context.Context, _ func(Event)) error {
	<-ctx.Done()
	return nil
}
