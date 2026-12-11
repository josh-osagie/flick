// Package instance enforces a single running flickd per Windows user session.
package instance

// LockName is the per-session named mutex that identifies a running flickd.
// The Local\ namespace scopes it to the current logon session, so separate
// users on the same machine each get their own instance.
const LockName = `Local\Flick.Daemon.SingleInstance`

// Lock is a held (or observed) single-instance lock.
type Lock struct {
	alreadyRunning bool
	release        func()
}

// AlreadyRunning reports whether another process held the lock when Acquire
// was called. The caller should hand off to that instance and exit.
func (l *Lock) AlreadyRunning() bool {
	return l.alreadyRunning
}

// Release drops this process's handle to the lock. It is safe to call more
// than once; the OS also releases it automatically on process exit.
func (l *Lock) Release() {
	if l.release != nil {
		l.release()
		l.release = nil
	}
}
