//go:build windows

package tray

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmContextMenu = 0x007B
	wmCommand     = 0x0111
	wmLButtonUp   = 0x0202
	wmLButtonDbl  = 0x0203
	wmRButtonUp   = 0x0205
	wmHotKey      = 0x0312
	wmApp         = 0x8000
	wmTrayIcon    = wmApp + 1

	nimAdd    = 0x00000000
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfUnchecked = 0x00000000
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800

	tpmLeftAlign   = 0x0000
	tpmBottomAlign = 0x0020
	tpmRightButton = 0x0002

	idiApplication = 32512

	modControl  = 0x0002
	modShift    = 0x0004
	modNoRepeat = 0x4000
	vkSpace     = 0x20

	hotkeyIDOpen = 1
	trayIconUID  = 1

	menuIDOpen            = 1001
	menuIDTogglePause     = 1002
	menuIDToggleAutoStart = 1003
	menuIDQuit            = 1004

	swShowNormal = 1
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")

	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procUnregisterClassW    = user32.NewProc("UnregisterClassW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procLoadIconW           = user32.NewProc("LoadIconW")
	procCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	procAppendMenuW         = user32.NewProc("AppendMenuW")
	procTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	procDestroyMenu         = user32.NewProc("DestroyMenu")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procRegisterHotKey      = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey    = user32.NewProc("UnregisterHotKey")

	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW    = shell32.NewProc("ShellExecuteW")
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

type notifyIconDataW struct {
	cbSize           uint32
	hwnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     uintptr
}

type trayInstance struct {
	callbacks Callbacks
	logger    *slog.Logger
}

var (
	trayClassSeq  atomic.Uint64
	trayMu        sync.RWMutex
	trayInstances = make(map[uintptr]*trayInstance)
	wndProcOnce   sync.Once
	wndProcPtr    uintptr
)

// OpenDashboard opens the Flick desktop dashboard URL in the default browser/window.
func OpenDashboard(rawURL string) error {
	target := strings.TrimSpace(rawURL)
	if target == "" {
		return fmt.Errorf("dashboard URL is required")
	}
	parsed, err := url.Parse(target)
	if err != nil {
		return fmt.Errorf("invalid dashboard URL: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("unsupported dashboard URL scheme %q", parsed.Scheme)
	}

	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	targetPtr, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	ret, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(targetPtr)),
		0,
		0,
		swShowNormal,
	)
	if ret <= 32 {
		if callErr != nil && callErr != windows.ERROR_SUCCESS {
			return fmt.Errorf("ShellExecuteW failed (code %d): %w", ret, callErr)
		}
		return fmt.Errorf("ShellExecuteW failed with code %d", ret)
	}
	return nil
}

func getTrayWndProc() uintptr {
	wndProcOnce.Do(func() {
		wndProcPtr = syscall.NewCallback(trayWndProc)
	})
	return wndProcPtr
}

func trayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmHotKey:
		if wParam == hotkeyIDOpen {
			trayMu.RLock()
			inst := trayInstances[hwnd]
			trayMu.RUnlock()
			if inst != nil && inst.callbacks.OnOpen != nil {
				go inst.callbacks.OnOpen()
			}
		}
		return 0

	case wmTrayIcon:
		event := uint32(lParam & 0xFFFF)
		trayMu.RLock()
		inst := trayInstances[hwnd]
		trayMu.RUnlock()
		if inst == nil {
			return 0
		}
		switch event {
		case wmLButtonUp, wmLButtonDbl:
			if inst.callbacks.OnOpen != nil {
				go inst.callbacks.OnOpen()
			}
		case wmRButtonUp, wmContextMenu:
			showTrayMenu(hwnd, inst)
		}
		return 0

	case wmCommand:
		cmdID := uint32(wParam & 0xFFFF)
		trayMu.RLock()
		inst := trayInstances[hwnd]
		trayMu.RUnlock()
		if inst == nil {
			return 0
		}
		switch cmdID {
		case menuIDOpen:
			if inst.callbacks.OnOpen != nil {
				go inst.callbacks.OnOpen()
			}
		case menuIDTogglePause:
			if inst.callbacks.OnTogglePause != nil {
				go inst.callbacks.OnTogglePause()
			}
		case menuIDToggleAutoStart:
			if inst.callbacks.OnToggleAutoStart != nil {
				go func() {
					if err := inst.callbacks.OnToggleAutoStart(); err != nil && inst.logger != nil {
						inst.logger.Warn("failed to toggle Start with Windows", "err", err)
					}
				}()
			}
		case menuIDQuit:
			if inst.callbacks.OnQuit != nil {
				go inst.callbacks.OnQuit()
			}
		}
		return 0

	case wmClose:
		trayMu.RLock()
		inst := trayInstances[hwnd]
		trayMu.RUnlock()
		if inst != nil && inst.callbacks.OnQuit != nil {
			go inst.callbacks.OnQuit()
		}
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

func appendMenuItem(hMenu uintptr, flags uint32, id uintptr, label string) {
	if flags&mfSeparator != 0 {
		_, _, _ = procAppendMenuW.Call(hMenu, uintptr(flags), 0, 0)
		return
	}
	ptr, err := windows.UTF16PtrFromString(label)
	if err != nil {
		return
	}
	_, _, _ = procAppendMenuW.Call(hMenu, uintptr(flags), id, uintptr(unsafe.Pointer(ptr)))
}

func showTrayMenu(hwnd uintptr, inst *trayInstance) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	paused := false
	if inst.callbacks.IsPaused != nil {
		paused = inst.callbacks.IsPaused()
	}
	autoStart := false
	if inst.callbacks.IsAutoStart != nil {
		autoStart = inst.callbacks.IsAutoStart()
	}

	pauseLabel := "Pause Sync"
	if paused {
		pauseLabel = "Resume Sync"
	}

	autoStartFlags := uint32(mfString | mfUnchecked)
	if autoStart {
		autoStartFlags = mfString | mfChecked
	}

	appendMenuItem(hMenu, mfString, menuIDOpen, "Open Dashboard\tCtrl+Shift+Space")
	appendMenuItem(hMenu, mfString, menuIDTogglePause, pauseLabel)
	appendMenuItem(hMenu, autoStartFlags, menuIDToggleAutoStart, "Start with Windows")
	appendMenuItem(hMenu, mfSeparator, 0, "")
	appendMenuItem(hMenu, mfString, menuIDQuit, "Quit")

	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procTrackPopupMenu.Call(
		hMenu,
		tpmLeftAlign|tpmBottomAlign|tpmRightButton,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		hwnd,
		0,
	)
	// Ensure menu closes cleanly when user clicks outside it.
	_, _, _ = procPostMessageW.Call(hwnd, 0, 0, 0)
}

func fillUTF16Fixed(dst []uint16, s string) {
	u16, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	n := len(u16)
	if n > len(dst) {
		n = len(dst)
		u16[n-1] = 0
	}
	copy(dst, u16[:n])
}

// Run starts the Windows system tray icon and global Ctrl+Shift+Space hotkey on a
// dedicated Win32 message-pump thread until ctx is canceled.
func Run(ctx context.Context, cfg Config, cb Callbacks) error {
	logger := cfg.effectiveLogger()
	tooltip := cfg.effectiveTooltip()

	if cb.OnOpen == nil {
		url := cfg.UIURL
		cb.OnOpen = func() {
			if err := OpenDashboard(url); err != nil {
				logger.Warn("failed to open Flick dashboard", "err", err)
			}
		}
	}

	readyCh := make(chan error, 1)
	doneCh := make(chan struct{})

	go func() {
		defer close(doneCh)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hInstance, _, _ := procGetModuleHandleW.Call(0)
		className := fmt.Sprintf("FlickTrayWindow_%d", trayClassSeq.Add(1))
		classNamePtr, err := windows.UTF16PtrFromString(className)
		if err != nil {
			readyCh <- err
			return
		}

		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   getTrayWndProc(),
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
			0,
			0,
			hInstance,
			0,
		)
		if hwnd == 0 {
			readyCh <- fmt.Errorf("CreateWindowExW failed: %w", createErr)
			return
		}

		inst := &trayInstance{
			callbacks: cb,
			logger:    logger,
		}
		trayMu.Lock()
		trayInstances[hwnd] = inst
		trayMu.Unlock()
		defer func() {
			trayMu.Lock()
			delete(trayInstances, hwnd)
			trayMu.Unlock()
		}()

		hIcon, _, _ := procLoadIconW.Call(0, idiApplication)
		nid := notifyIconDataW{
			cbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
			hwnd:             hwnd,
			uID:              trayIconUID,
			uFlags:           nifMessage | nifIcon | nifTip,
			uCallbackMessage: wmTrayIcon,
			hIcon:            hIcon,
		}
		fillUTF16Fixed(nid.szTip[:], tooltip)

		if r, _, addErr := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid))); r == 0 {
			logger.Warn("Shell_NotifyIconW(NIM_ADD) failed", "err", addErr)
		} else {
			defer procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
			logger.Info("system tray icon registered")
		}

		if !cfg.DisableHotkey {
			if r, _, hkErr := procRegisterHotKey.Call(hwnd, hotkeyIDOpen, modControl|modShift|modNoRepeat, vkSpace); r == 0 {
				logger.Warn("global hotkey Ctrl+Shift+Space registration failed", "err", hkErr)
			} else {
				defer procUnregisterHotKey.Call(hwnd, hotkeyIDOpen)
				logger.Info("global hotkey registered", "shortcut", "Ctrl+Shift+Space")
			}
		}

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
	}()

	if err := <-readyCh; err != nil {
		return err
	}
	<-doneCh
	return nil
}
