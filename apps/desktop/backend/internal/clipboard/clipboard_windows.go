//go:build windows

package clipboard

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	cfUnicodeText     = 13
	cfHDrop           = 15
	gmemMoveable      = 0x0002
	gmemZeroInit      = 0x0040
	wmDestroy         = 0x0002
	wmClose           = 0x0010
	wmClipboardUpdate = 0x031D

	// HWND_MESSAGE = (HWND)-3
	hwndMessage = ^uintptr(2)

	formatExcludeMonitor    = "ExcludeClipboardContentFromMonitorProcessing"
	formatCanIncludeHistory = "CanIncludeInClipboardHistory"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procOpenClipboard               = user32.NewProc("OpenClipboard")
	procCloseClipboard              = user32.NewProc("CloseClipboard")
	procEmptyClipboard              = user32.NewProc("EmptyClipboard")
	procGetClipboardData            = user32.NewProc("GetClipboardData")
	procSetClipboardData            = user32.NewProc("SetClipboardData")
	procIsClipboardFormatAvailable  = user32.NewProc("IsClipboardFormatAvailable")
	procRegisterClipboardFormatW    = user32.NewProc("RegisterClipboardFormatW")
	procAddClipboardFormatListener  = user32.NewProc("AddClipboardFormatListener")
	procRemoveClipboardFormatListen = user32.NewProc("RemoveClipboardFormatListener")
	procRegisterClassExW            = user32.NewProc("RegisterClassExW")
	procUnregisterClassW            = user32.NewProc("UnregisterClassW")
	procCreateWindowExW             = user32.NewProc("CreateWindowExW")
	procDestroyWindow               = user32.NewProc("DestroyWindow")
	procDefWindowProcW              = user32.NewProc("DefWindowProcW")
	procGetMessageW                 = user32.NewProc("GetMessageW")
	procTranslateMessage            = user32.NewProc("TranslateMessage")
	procDispatchMessageW            = user32.NewProc("DispatchMessageW")
	procPostMessageW                = user32.NewProc("PostMessageW")
	procPostQuitMessage             = user32.NewProc("PostQuitMessage")

	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalFree       = kernel32.NewProc("GlobalFree")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procGlobalSize       = kernel32.NewProc("GlobalSize")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winPoint struct {
	x int32
	y int32
}

type winMsg struct {
	hwnd     uintptr
	message  uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	pt       winPoint
	lPrivate uint32
}

var (
	sensitiveFormatsOnce sync.Once
	fmtExcludeMonitor    uint32
	fmtCanIncludeHistory uint32

	watcherClassSeq atomic.Uint64
	watcherMu       sync.RWMutex
	watcherSignals  = make(map[uintptr]chan struct{})
	wndProcOnce     sync.Once
	wndProcPtr      uintptr
)

// RegisterSensitiveFormats registers the Windows clipboard format IDs used by
// password managers and OS security features to mark concealed clipboard items.
func RegisterSensitiveFormats() (excludeMonitor uint32, canIncludeHistory uint32) {
	sensitiveFormatsOnce.Do(func() {
		if ptr, err := windows.UTF16PtrFromString(formatExcludeMonitor); err == nil {
			r, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(ptr)))
			fmtExcludeMonitor = uint32(r)
		}
		if ptr, err := windows.UTF16PtrFromString(formatCanIncludeHistory); err == nil {
			r, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(ptr)))
			fmtCanIncludeHistory = uint32(r)
		}
	})
	return fmtExcludeMonitor, fmtCanIncludeHistory
}

// WindowsEngine implements Engine using pure-Go Win32 user32/kernel32 syscalls.
type WindowsEngine struct {
	mu sync.Mutex
}

// New returns the native Windows clipboard engine.
func New() Engine {
	RegisterSensitiveFormats()
	return &WindowsEngine{}
}

func openClipboardWithRetry() error {
	var lastErr error
	for attempt := 0; attempt < 10; attempt++ {
		r, _, err := procOpenClipboard.Call(0)
		if r != 0 {
			return nil
		}
		lastErr = err
		time.Sleep(5 * time.Millisecond)
	}
	if lastErr != nil && lastErr != syscall.Errno(0) {
		return fmt.Errorf("OpenClipboard failed: %w", lastErr)
	}
	return errors.New("OpenClipboard failed after retries")
}

func isFormatAvailable(format uint32) bool {
	if format == 0 {
		return false
	}
	r, _, _ := procIsClipboardFormatAvailable.Call(uintptr(format))
	return r != 0
}

// isCurrentClipboardSensitiveLocked must be called while the clipboard is open.
func isCurrentClipboardSensitiveLocked() bool {
	excludeFmt, canIncludeFmt := RegisterSensitiveFormats()

	// Password managers (1Password, Bitwarden, KeePass, etc.) set this format
	// to prevent clipboard monitors from reading or syncing secrets.
	if isFormatAvailable(excludeFmt) {
		return true
	}

	// Windows Clipboard History format contains a 4-byte DWORD where 0 means
	// the item MUST NOT be included in history / synced.
	if isFormatAvailable(canIncludeFmt) {
		hMem, _, _ := procGetClipboardData.Call(uintptr(canIncludeFmt))
		if hMem == 0 {
			return true
		}
		ptr, _, _ := procGlobalLock.Call(hMem)
		if ptr == 0 {
			return true
		}
		size, _, _ := procGlobalSize.Call(hMem)
		var val uint32
		if size >= 4 {
			val = *(*uint32)(unsafe.Pointer(ptr))
		}
		_, _, _ = procGlobalUnlock.Call(hMem)
		if val == 0 {
			return true
		}
	}

	return false
}

// ReadText reads plain Unicode text (CF_UNICODETEXT) from the Windows clipboard.
// If the clipboard contains a sensitive/concealed item, it returns ("", true, nil).
func (e *WindowsEngine) ReadText() (string, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := openClipboardWithRetry(); err != nil {
		return "", false, err
	}
	defer procCloseClipboard.Call()

	if isCurrentClipboardSensitiveLocked() {
		return "", true, nil
	}

	if !isFormatAvailable(cfUnicodeText) {
		return "", false, nil
	}

	hMem, _, err := procGetClipboardData.Call(cfUnicodeText)
	if hMem == 0 {
		if err != nil && err != syscall.Errno(0) {
			return "", false, fmt.Errorf("GetClipboardData failed: %w", err)
		}
		return "", false, nil
	}

	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		if err != nil && err != syscall.Errno(0) {
			return "", false, fmt.Errorf("GlobalLock failed: %w", err)
		}
		return "", false, errors.New("GlobalLock returned nil")
	}
	defer procGlobalUnlock.Call(hMem)

	byteSize, _, _ := procGlobalSize.Call(hMem)
	if byteSize < 2 {
		return "", false, nil
	}

	maxUnits := int(byteSize / 2)
	buf := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), maxUnits)
	return DecodeUTF16NullTerminated(buf), false, nil
}

// WriteText writes UTF-8 text as CF_UNICODETEXT to the Windows clipboard.
func (e *WindowsEngine) WriteText(text string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	utf16Buf := EncodeUTF16NullTerminated(text)
	byteLen := uintptr(len(utf16Buf) * 2)

	hMem, _, err := procGlobalAlloc.Call(gmemMoveable|gmemZeroInit, byteLen)
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc failed: %w", err)
	}

	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return fmt.Errorf("GlobalLock failed: %w", err)
	}

	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(utf16Buf))
	copy(dst, utf16Buf)
	_, _, _ = procGlobalUnlock.Call(hMem)

	if err := openClipboardWithRetry(); err != nil {
		_, _, _ = procGlobalFree.Call(hMem)
		return err
	}
	defer procCloseClipboard.Call()

	if r, _, err := procEmptyClipboard.Call(); r == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return fmt.Errorf("EmptyClipboard failed: %w", err)
	}

	// Once SetClipboardData succeeds, Windows owns hMem; do NOT call GlobalFree.
	if r, _, err := procSetClipboardData.Call(cfUnicodeText, hMem); r == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return fmt.Errorf("SetClipboardData failed: %w", err)
	}

	return nil
}

// WriteFiles writes one or more file paths as CF_HDROP (DROPFILES) to the Windows clipboard
// so pressing Ctrl+V in Explorer, Slack, or browsers pastes/attaches the files immediately.
func (e *WindowsEngine) WriteFiles(paths []string) error {
	absPaths := make([]string, 0, len(paths))
	for _, p := range paths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return fmt.Errorf("failed to resolve absolute path for %q: %w", p, err)
		}
		absPaths = append(absPaths, filepath.Clean(abs))
	}
	if len(absPaths) == 0 {
		return errors.New("at least one file path is required")
	}

	payload := EncodeDropFiles(absPaths)

	e.mu.Lock()
	defer e.mu.Unlock()

	hMem, _, err := procGlobalAlloc.Call(gmemMoveable|gmemZeroInit, uintptr(len(payload)))
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc failed: %w", err)
	}

	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return fmt.Errorf("GlobalLock failed: %w", err)
	}

	dst := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(payload))
	copy(dst, payload)
	_, _, _ = procGlobalUnlock.Call(hMem)

	if err := openClipboardWithRetry(); err != nil {
		_, _, _ = procGlobalFree.Call(hMem)
		return err
	}
	defer procCloseClipboard.Call()

	if r, _, err := procEmptyClipboard.Call(); r == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return fmt.Errorf("EmptyClipboard failed: %w", err)
	}

	// Once SetClipboardData succeeds, Windows owns hMem; do NOT call GlobalFree.
	if r, _, err := procSetClipboardData.Call(cfHDrop, hMem); r == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return fmt.Errorf("SetClipboardData(CF_HDROP) failed: %w", err)
	}

	return nil
}

func getWndProc() uintptr {
	wndProcOnce.Do(func() {
		wndProcPtr = syscall.NewCallback(clipboardWndProc)
	})
	return wndProcPtr
}

func clipboardWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmClipboardUpdate:
		watcherMu.RLock()
		sig := watcherSignals[hwnd]
		watcherMu.RUnlock()
		if sig != nil {
			select {
			case sig <- struct{}{}:
			default:
			}
		}
		return 0
	case wmClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	default:
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return r
	}
}

// Watch creates a hidden message-only window (HWND_MESSAGE), registers it with
// AddClipboardFormatListener (WM_CLIPBOARDUPDATE), and invokes onChange whenever
// the Windows clipboard changes. Runs with 0% idle CPU until ctx is canceled.
func (e *WindowsEngine) Watch(ctx context.Context, onChange func(Event)) error {
	if onChange == nil {
		return errors.New("onChange callback is required")
	}

	RegisterSensitiveFormats()

	readyCh := make(chan error, 1)
	doneCh := make(chan struct{})

	go func() {
		defer close(doneCh)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hInstance, _, _ := procGetModuleHandleW.Call(0)
		className := fmt.Sprintf("FlickClipboardWatcher_%d", watcherClassSeq.Add(1))
		classNamePtr, err := windows.UTF16PtrFromString(className)
		if err != nil {
			readyCh <- err
			return
		}

		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   getWndProc(),
			hInstance:     hInstance,
			lpszClassName: classNamePtr,
		}
		atom, _, regErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			readyCh <- fmt.Errorf("RegisterClassExW failed: %w", regErr)
			return
		}
		defer procUnregisterClassW.Call(uintptr(unsafe.Pointer(classNamePtr)), hInstance)

		hwnd, _, createErr := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(classNamePtr)),
			uintptr(unsafe.Pointer(classNamePtr)),
			0,
			0, 0, 0, 0,
			hwndMessage,
			0,
			hInstance,
			0,
		)
		if hwnd == 0 {
			readyCh <- fmt.Errorf("CreateWindowExW(HWND_MESSAGE) failed: %w", createErr)
			return
		}

		sig := make(chan struct{}, 1)
		watcherMu.Lock()
		watcherSignals[hwnd] = sig
		watcherMu.Unlock()
		defer func() {
			watcherMu.Lock()
			delete(watcherSignals, hwnd)
			watcherMu.Unlock()
		}()

		if r, _, addErr := procAddClipboardFormatListener.Call(hwnd); r == 0 {
			_, _, _ = procDestroyWindow.Call(hwnd)
			readyCh <- fmt.Errorf("AddClipboardFormatListener failed: %w", addErr)
			return
		}
		defer procRemoveClipboardFormatListen.Call(hwnd)

		// Process clipboard read notifications on a dedicated goroutine so
		// clipboardWndProc returns immediately and never stalls the message pump.
		workerDone := make(chan struct{})
		go func() {
			defer close(workerDone)
			for {
				select {
				case <-ctx.Done():
					return
				case <-sig:
					text, sensitive, err := e.ReadText()
					if err != nil {
						continue
					}
					if sensitive {
						onChange(Event{IsSensitive: true})
						continue
					}
					if text != "" {
						onChange(Event{Text: text, IsSensitive: false})
					}
				}
			}
		}()

		// Wake GetMessageW cleanly when ctx is canceled.
		go func() {
			<-ctx.Done()
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		}()

		readyCh <- nil

		var msg winMsg
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
			_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}

		<-workerDone
	}()

	if err := <-readyCh; err != nil {
		return err
	}

	<-doneCh
	return nil
}
