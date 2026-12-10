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
	cfDIB             = 8
	cfUnicodeText     = 13
	cfHDrop           = 15
	cfDIBV5           = 17
	gmemMoveable      = 0x0002
	gmemZeroInit      = 0x0040
	wmDestroy         = 0x0002
	wmClose           = 0x0010
	wmClipboardUpdate = 0x031D

	// HWND_MESSAGE = (HWND)-3
	hwndMessage = ^uintptr(2)

	formatPNG               = "PNG"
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

	pngFormatOnce sync.Once
	fmtPNG        uint32

	watcherClassSeq atomic.Uint64
	watcherMu       sync.RWMutex
	watcherSignals  = make(map[uintptr]chan struct{})
	wndProcOnce     sync.Once
	wndProcPtr      uintptr
)

// RegisterPNGFormat registers the standard Windows "PNG" clipboard format used by
// Snipping Tool, browsers, Slack, Discord, and Figma.
func RegisterPNGFormat() uint32 {
	pngFormatOnce.Do(func() {
		if ptr, err := windows.UTF16PtrFromString(formatPNG); err == nil {
			r, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(ptr)))
			fmtPNG = uint32(r)
		}
	})
	return fmtPNG
}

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
	RegisterPNGFormat()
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

func readClipboardBytesLocked(format uint32) ([]byte, error) {
	if format == 0 || !isFormatAvailable(format) {
		return nil, nil
	}
	hMem, _, err := procGetClipboardData.Call(uintptr(format))
	if hMem == 0 {
		if err != nil && err != syscall.Errno(0) {
			return nil, fmt.Errorf("GetClipboardData(%d) failed: %w", format, err)
		}
		return nil, nil
	}
	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		if err != nil && err != syscall.Errno(0) {
			return nil, fmt.Errorf("GlobalLock(%d) failed: %w", format, err)
		}
		return nil, errors.New("GlobalLock returned nil")
	}
	defer procGlobalUnlock.Call(hMem)

	byteSize, _, _ := procGlobalSize.Call(hMem)
	if byteSize == 0 {
		return nil, nil
	}
	src := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(byteSize))
	out := make([]byte, len(src))
	copy(out, src)
	return out, nil
}

func allocGlobalBytes(data []byte) (uintptr, error) {
	hMem, _, err := procGlobalAlloc.Call(gmemMoveable|gmemZeroInit, uintptr(len(data)))
	if hMem == 0 {
		return 0, fmt.Errorf("GlobalAlloc failed: %w", err)
	}
	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return 0, fmt.Errorf("GlobalLock failed: %w", err)
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(data))
	copy(dst, data)
	_, _, _ = procGlobalUnlock.Call(hMem)
	return hMem, nil
}

// readImageLocked reads an image from an already-open clipboard as PNG bytes.
// Checks the registered "PNG" format first, falling back to CF_DIBV5 / CF_DIB.
func readImageLocked() ([]byte, error) {
	pngFmt := RegisterPNGFormat()
	if isFormatAvailable(pngFmt) {
		raw, err := readClipboardBytesLocked(pngFmt)
		if err == nil && len(raw) > 0 {
			return raw, nil
		}
	}
	if isFormatAvailable(cfDIBV5) {
		dib, err := readClipboardBytesLocked(cfDIBV5)
		if err == nil && len(dib) > 0 {
			if pngBytes, convErr := DecodeDIBToPNG(dib); convErr == nil {
				return pngBytes, nil
			}
		}
	}
	if isFormatAvailable(cfDIB) {
		dib, err := readClipboardBytesLocked(cfDIB)
		if err != nil {
			return nil, err
		}
		if len(dib) > 0 {
			return DecodeDIBToPNG(dib)
		}
	}
	return nil, nil
}

// ReadImage reads an image from the Windows clipboard as PNG bytes.
// If the clipboard contains a sensitive/concealed item, it returns (nil, true, nil).
func (e *WindowsEngine) ReadImage() ([]byte, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := openClipboardWithRetry(); err != nil {
		return nil, false, err
	}
	defer procCloseClipboard.Call()

	if isCurrentClipboardSensitiveLocked() {
		return nil, true, nil
	}

	pngBytes, err := readImageLocked()
	return pngBytes, false, err
}

// WriteImage writes both the registered "PNG" format and standard 32-bit BI_RGB CF_DIB
// to the Windows clipboard in a single OpenClipboard session so Ctrl+V works seamlessly
// across browsers, Slack, Discord, and Figma.
func (e *WindowsEngine) WriteImage(pngBytes []byte) error {
	normalizedPNG, err := EncodeImageAsPNG(pngBytes)
	if err != nil {
		return err
	}
	dibBytes, err := EncodePNGToDIB(normalizedPNG)
	if err != nil {
		return err
	}

	pngFmt := RegisterPNGFormat()

	e.mu.Lock()
	defer e.mu.Unlock()

	var hMemPNG uintptr
	if pngFmt != 0 {
		hMemPNG, err = allocGlobalBytes(normalizedPNG)
		if err != nil {
			return err
		}
	}

	hMemDIB, err := allocGlobalBytes(dibBytes)
	if err != nil {
		if hMemPNG != 0 {
			_, _, _ = procGlobalFree.Call(hMemPNG)
		}
		return err
	}

	if err := openClipboardWithRetry(); err != nil {
		if hMemPNG != 0 {
			_, _, _ = procGlobalFree.Call(hMemPNG)
		}
		_, _, _ = procGlobalFree.Call(hMemDIB)
		return err
	}
	defer procCloseClipboard.Call()

	if r, _, err := procEmptyClipboard.Call(); r == 0 {
		if hMemPNG != 0 {
			_, _, _ = procGlobalFree.Call(hMemPNG)
		}
		_, _, _ = procGlobalFree.Call(hMemDIB)
		return fmt.Errorf("EmptyClipboard failed: %w", err)
	}

	// Once SetClipboardData succeeds, Windows owns the handle; do NOT call GlobalFree.
	if hMemPNG != 0 {
		if r, _, err := procSetClipboardData.Call(uintptr(pngFmt), hMemPNG); r == 0 {
			_, _, _ = procGlobalFree.Call(hMemPNG)
			_, _, _ = procGlobalFree.Call(hMemDIB)
			return fmt.Errorf("SetClipboardData(PNG) failed: %w", err)
		}
	}

	if r, _, err := procSetClipboardData.Call(cfDIB, hMemDIB); r == 0 {
		_, _, _ = procGlobalFree.Call(hMemDIB)
		return fmt.Errorf("SetClipboardData(CF_DIB) failed: %w", err)
	}

	return nil
}

// readClipboardEvent inspects the current Windows clipboard in a single OpenClipboard
// session and returns an Event for sensitive items, plain text, or images.
func (e *WindowsEngine) readClipboardEvent() (Event, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := openClipboardWithRetry(); err != nil {
		return Event{}, false, err
	}
	defer procCloseClipboard.Call()

	if isCurrentClipboardSensitiveLocked() {
		return Event{IsSensitive: true}, true, nil
	}

	if isFormatAvailable(cfUnicodeText) {
		hMem, _, _ := procGetClipboardData.Call(cfUnicodeText)
		if hMem != 0 {
			ptr, _, _ := procGlobalLock.Call(hMem)
			if ptr != 0 {
				byteSize, _, _ := procGlobalSize.Call(hMem)
				var text string
				if byteSize >= 2 {
					buf := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), int(byteSize/2))
					text = DecodeUTF16NullTerminated(buf)
				}
				_, _, _ = procGlobalUnlock.Call(hMem)
				if text != "" {
					return Event{Text: text}, true, nil
				}
			}
		}
	}

	pngBytes, err := readImageLocked()
	if err != nil {
		return Event{}, false, err
	}
	if len(pngBytes) > 0 {
		return Event{ImagePNG: pngBytes}, true, nil
	}

	return Event{}, false, nil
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
					ev, ok, err := e.readClipboardEvent()
					if err != nil || !ok {
						continue
					}
					onChange(ev)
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
