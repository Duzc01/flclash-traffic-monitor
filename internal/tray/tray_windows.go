//go:build windows

package tray

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

const (
	wmDestroy     = 0x0002
	wmSize        = 0x0005
	wmActivate    = 0x0006
	wmClose       = 0x0010
	wmCommand     = 0x0111
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B
	wmUser        = 0x0400
	wmTrayIcon    = wmUser + 1
	wmUpdateTip   = wmUser + 2
	wmQuitApp     = wmUser + 3

	waInactive = 0

	wsPopup        = 0x80000000
	wsClipChildren = 0x02000000
	wsBorder       = 0x00800000

	wsExTopMost    = 0x00000008
	wsExToolWindow = 0x00000080

	swHide = 0
	swShow = 5

	swpNoSize   = 0x0001
	swpNoMove   = 0x0002
	swpShowWin  = 0x0040
	hwndTopMost = ^uintptr(0) // -1

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	mfChecked   = 0x00000008
	mfUnchecked = 0x00000000

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020

	spiGetWorkArea = 0x0030

	dwmwaWindowCornerPreference = 33
	dwmwcpRound                 = 2

	cmdTogglePopover = 1001
	cmdOpenDashboard = 1002
	cmdAutostart     = 1003
	cmdReconnect     = 1004
	cmdQuit          = 1005

	popoverWidth  = 372
	popoverHeight = 508
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")

	procRegisterClassExW        = user32.NewProc("RegisterClassExW")
	procCreateWindowExW         = user32.NewProc("CreateWindowExW")
	procDestroyWindow           = user32.NewProc("DestroyWindow")
	procDefWindowProcW          = user32.NewProc("DefWindowProcW")
	procGetMessageW             = user32.NewProc("GetMessageW")
	procTranslateMessage        = user32.NewProc("TranslateMessage")
	procDispatchMessageW        = user32.NewProc("DispatchMessageW")
	procPostMessageW            = user32.NewProc("PostMessageW")
	procPostQuitMessage         = user32.NewProc("PostQuitMessage")
	procShowWindow              = user32.NewProc("ShowWindow")
	procIsWindowVisible         = user32.NewProc("IsWindowVisible")
	procSetForegroundWindow     = user32.NewProc("SetForegroundWindow")
	procSetWindowPos            = user32.NewProc("SetWindowPos")
	procGetCursorPos            = user32.NewProc("GetCursorPos")
	procCreatePopupMenu         = user32.NewProc("CreatePopupMenu")
	procAppendMenuW             = user32.NewProc("AppendMenuW")
	procTrackPopupMenu          = user32.NewProc("TrackPopupMenu")
	procDestroyMenu             = user32.NewProc("DestroyMenu")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon             = user32.NewProc("DestroyIcon")
	procSystemParametersInfoW   = user32.NewProc("SystemParametersInfoW")
	procSetProcessDPIAware      = user32.NewProc("SetProcessDPIAware")

	procShellNotifyIconW     = shell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW     = kernel32.NewProc("GetModuleHandleW")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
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

type point struct {
	X int32
	Y int32
}

type rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
}

type winState struct {
	mu           sync.Mutex
	hwnd         uintptr
	hIcon        uintptr
	wv           webview2.WebView
	pendingTip   string
	autostart    bool
	popoverURL   string
	quitting     bool
	wvResizeHint bool
}

var wState winState

// Run launches the Windows system tray icon and native WebView2 popover loop.
func (c *Controller) Run() {
	runtime.LockOSThread()
	_, _, _ = procSetProcessDPIAware.Call()

	wState.mu.Lock()
	wState.autostart = c.opts.Autostart
	wState.popoverURL = c.opts.PopoverURL
	wState.mu.Unlock()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("FlClashTrafficMonitorTrayClass")
	winTitle, _ := syscall.UTF16PtrFromString("FlClash Traffic Monitor")

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(winProc),
		hInstance:     hInst,
		lpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		wsExToolWindow|wsExTopMost,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(winTitle)),
		wsPopup|wsBorder|wsClipChildren,
		0, 0, popoverWidth, popoverHeight,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}

	wState.mu.Lock()
	wState.hwnd = hwnd
	wState.mu.Unlock()

	// Apply Windows 11 native rounded corners (best-effort; silently ignored on Win10).
	pref := uint32(dwmwcpRound)
	_, _, _ = procDwmSetWindowAttribute.Call(
		hwnd,
		dwmwaWindowCornerPreference,
		uintptr(unsafe.Pointer(&pref)),
		unsafe.Sizeof(pref),
	)

	// Embed native Edge WebView2 inside our frameless popup HWND.
	dataPath := filepath.Join(os.TempDir(), "flclash-traffic-monitor-webview2")
	wv := webview2.NewWithOptions(webview2.WebViewOptions{
		Window:    unsafe.Pointer(hwnd),
		Debug:     false,
		DataPath:  dataPath,
		AutoFocus: true,
	})
	if wv != nil {
		wv.SetSize(popoverWidth, popoverHeight, webview2.HintNone)
		wv.Navigate(c.opts.PopoverURL)
		wState.mu.Lock()
		wState.wv = wv
		wState.mu.Unlock()
	}

	// Load embedded ICO from memory and register taskbar tray icon.
	hIcon := loadTrayIcon()
	wState.mu.Lock()
	wState.hIcon = hIcon
	wState.mu.Unlock()

	nid := notifyIconDataW{
		cbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:             hwnd,
		uID:              1,
		uFlags:           nifMessage | nifIcon | nifTip,
		uCallbackMessage: wmTrayIcon,
		hIcon:            hIcon,
	}
	copyUTF16(nid.szTip[:], "FlClash Traffic Monitor")
	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))

	// Standard Win32 message loop.
	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	// Cleanup tray icon and WebView2 resources.
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	if hIcon != 0 {
		_, _, _ = procDestroyIcon.Call(hIcon)
	}
	if wv != nil {
		wv.Destroy()
	}
}

// Quit cleanly terminates the Windows message loop.
func (c *Controller) Quit() {
	wState.mu.Lock()
	hwnd := wState.hwnd
	wState.quitting = true
	wState.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmQuitApp, 0, 0)
	}
}

func platformUpdateDisplay(title, tooltip string) {
	wState.mu.Lock()
	hwnd := wState.hwnd
	wState.pendingTip = tooltip
	wState.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmUpdateTip, 0, 0)
	}
}

func platformUpdateMenuState(showSpeed, autostart bool) {
	wState.mu.Lock()
	wState.autostart = autostart
	wState.mu.Unlock()
}

func winProc(hwnd uintptr, umsg uint32, wParam, lParam uintptr) uintptr {
	switch umsg {
	case wmTrayIcon:
		switch uint32(lParam) {
		case wmLButtonUp:
			toggleWinPopover(hwnd)
		case wmRButtonUp, wmContextMenu:
			showWinContextMenu(hwnd)
		}
		return 0

	case wmActivate:
		if (wParam & 0xFFFF) == waInactive {
			_, _, _ = procShowWindow.Call(hwnd, swHide)
		}
		return 0

	case wmSize:
		wState.mu.Lock()
		wv := wState.wv
		wState.mu.Unlock()
		if wv != nil {
			w := int(lParam & 0xFFFF)
			h := int((lParam >> 16) & 0xFFFF)
			if w > 0 && h > 0 {
				wv.SetSize(w, h, webview2.HintNone)
			}
		}
		return 0

	case wmUpdateTip:
		wState.mu.Lock()
		tip := wState.pendingTip
		wState.mu.Unlock()
		nid := notifyIconDataW{
			cbSize: uint32(unsafe.Sizeof(notifyIconDataW{})),
			hWnd:   hwnd,
			uID:    1,
			uFlags: nifTip,
		}
		copyUTF16(nid.szTip[:], tip)
		_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
		return 0

	case wmCommand:
		switch uint32(wParam & 0xFFFF) {
		case cmdTogglePopover:
			toggleWinPopover(hwnd)
		case cmdOpenDashboard:
			if globalCtrl != nil && globalCtrl.opts.OnOpenDashboard != nil {
				go globalCtrl.opts.OnOpenDashboard()
			}
		case cmdAutostart:
			wState.mu.Lock()
			next := !wState.autostart
			wState.mu.Unlock()
			if globalCtrl != nil && globalCtrl.opts.OnToggleAutostart != nil {
				go func() {
					if err := globalCtrl.opts.OnToggleAutostart(next); err == nil {
						globalCtrl.SetAutostart(next)
					}
				}()
			}
		case cmdReconnect:
			if globalCtrl != nil && globalCtrl.opts.OnReconnect != nil {
				go globalCtrl.opts.OnReconnect()
			}
		case cmdQuit:
			if globalCtrl != nil && globalCtrl.opts.OnQuit != nil {
				globalCtrl.opts.OnQuit()
			}
			_, _, _ = procDestroyWindow.Call(hwnd)
		}
		return 0

	case wmClose:
		// Hide popover instead of exiting when closed via Alt+F4.
		wState.mu.Lock()
		q := wState.quitting
		wState.mu.Unlock()
		if !q {
			_, _, _ = procShowWindow.Call(hwnd, swHide)
			return 0
		}
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmQuitApp:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(umsg), wParam, lParam)
	return ret
}

func toggleWinPopover(hwnd uintptr) {
	wState.mu.Lock()
	hasWV := wState.wv != nil
	wState.mu.Unlock()
	if !hasWV {
		// Graceful fallback if WebView2 Runtime is unavailable.
		if globalCtrl != nil && globalCtrl.opts.OnOpenDashboard != nil {
			go globalCtrl.opts.OnOpenDashboard()
		}
		return
	}

	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swHide)
		return
	}

	// Position popup right above the taskbar near the bottom-right corner.
	var wa rect
	_, _, _ = procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	x := int(wa.Right) - popoverWidth - 12
	y := int(wa.Bottom) - popoverHeight - 12
	if x < 0 {
		x = 12
	}
	if y < 0 {
		y = 12
	}
	_, _, _ = procSetWindowPos.Call(
		hwnd, hwndTopMost,
		uintptr(x), uintptr(y),
		popoverWidth, popoverHeight,
		swpShowWin,
	)
	_, _, _ = procShowWindow.Call(hwnd, swShow)
	_, _, _ = procSetForegroundWindow.Call(hwnd)
}

func showWinContextMenu(hwnd uintptr) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	wState.mu.Lock()
	auto := wState.autostart
	wState.mu.Unlock()

	appendItem := func(flags uint32, id uintptr, text string) {
		var p *uint16
		if text != "" {
			p, _ = syscall.UTF16PtrFromString(text)
		}
		_, _, _ = procAppendMenuW.Call(hMenu, uintptr(flags), id, uintptr(unsafe.Pointer(p)))
	}

	appendItem(mfString, cmdTogglePopover, "显示/隐藏小面板")
	appendItem(mfString, cmdOpenDashboard, "打开完整流量看板")
	appendItem(mfSeparator, 0, "")
	autoFlags := uint32(mfString | mfUnchecked)
	if auto {
		autoFlags = mfString | mfChecked
	}
	appendItem(autoFlags, cmdAutostart, "开机自动启动")
	appendItem(mfString, cmdReconnect, "重新检测 FlClash 控制器")
	appendItem(mfSeparator, 0, "")
	appendItem(mfString, cmdQuit, "退出 FlClash Traffic Monitor")

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procTrackPopupMenu.Call(hMenu, tpmRightButton|tpmBottomAlign, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
}

func loadTrayIcon() uintptr {
	ico := WindowsICO()
	// PNG payload starts after 6-byte ICONDIR + 16-byte ICONDIRENTRY = 22 bytes.
	if len(ico) <= 22 {
		return 0
	}
	pngData := ico[22:]
	hIcon, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&pngData[0])),
		uintptr(len(pngData)),
		1,          // TRUE = icon
		0x00030000, // version
		32, 32,
		0,
	)
	return hIcon
}

func copyUTF16(dst []uint16, src string) {
	u, err := syscall.UTF16FromString(src)
	if err != nil {
		return
	}
	n := copy(dst, u)
	if n == len(dst) && n > 0 {
		dst[n-1] = 0
	}
}
