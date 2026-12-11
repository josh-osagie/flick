//go:build windows

package instance

import (
	"fmt"
	"testing"
	"time"
)

func TestAcquireDetectsSecondInstance(t *testing.T) {
	name := fmt.Sprintf(`Local\FlickTestInstance_%d`, time.Now().UnixNano())

	first, err := Acquire(name)
	if err != nil {
		t.Fatalf("first Acquire failed: %v", err)
	}
	if first.AlreadyRunning() {
		t.Fatalf("expected first Acquire to own the instance lock")
	}

	second, err := Acquire(name)
	if err != nil {
		t.Fatalf("second Acquire failed: %v", err)
	}
	if !second.AlreadyRunning() {
		t.Fatalf("expected second Acquire to report an existing instance")
	}
	second.Release()
	first.Release()

	third, err := Acquire(name)
	if err != nil {
		t.Fatalf("third Acquire failed: %v", err)
	}
	defer third.Release()
	if third.AlreadyRunning() {
		t.Fatalf("expected lock to be free after all holders released")
	}
}

func TestReleaseIsIdempotent(t *testing.T) {
	lock, err := Acquire(fmt.Sprintf(`Local\FlickTestInstance_%d`, time.Now().UnixNano()))
	if err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	lock.Release()
	lock.Release()
}
