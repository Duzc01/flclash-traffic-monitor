//go:build darwin

package tray

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit

#include <stdlib.h>

void ftm_run_tray(const void *iconBytes, int iconLen, const char *popoverURL, int showSpeed, int autostart);
void ftm_update_display(const char *title, const char *tooltip);
void ftm_update_menu_state(int showSpeed, int autostart);
void ftm_quit_tray(void);
*/
import "C"
import "unsafe"

// Run starts the native macOS menu bar application loop. Must be called on the main OS thread.
func (c *Controller) Run() {
	icon := TemplatePNG()
	cURL := C.CString(c.opts.PopoverURL)
	defer C.free(unsafe.Pointer(cURL))

	showSpeed := C.int(0)
	if c.opts.ShowSpeed {
		showSpeed = 1
	}
	auto := C.int(0)
	if c.opts.Autostart {
		auto = 1
	}
	C.ftm_run_tray(unsafe.Pointer(&icon[0]), C.int(len(icon)), cURL, showSpeed, auto)
}

// Quit stops the macOS NSApplication event loop.
func (c *Controller) Quit() {
	C.ftm_quit_tray()
}

func platformUpdateDisplay(title, tooltip string) {
	cTitle := C.CString(title)
	cTip := C.CString(tooltip)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cTip))
	C.ftm_update_display(cTitle, cTip)
}

func platformUpdateMenuState(showSpeed, autostart bool) {
	ss, as := C.int(0), C.int(0)
	if showSpeed {
		ss = 1
	}
	if autostart {
		as = 1
	}
	C.ftm_update_menu_state(ss, as)
}

//export goTrayOpenDashboard
func goTrayOpenDashboard() {
	if globalCtrl != nil && globalCtrl.opts.OnOpenDashboard != nil {
		go globalCtrl.opts.OnOpenDashboard()
	}
}

//export goTrayToggleSpeed
func goTrayToggleSpeed() {
	if globalCtrl == nil {
		return
	}
	globalCtrl.mu.Lock()
	next := !globalCtrl.showSpeed
	globalCtrl.mu.Unlock()
	if globalCtrl.opts.OnToggleSpeed != nil {
		go func() {
			if err := globalCtrl.opts.OnToggleSpeed(next); err == nil {
				globalCtrl.SetShowSpeed(next)
			}
		}()
	}
}

//export goTrayToggleAutostart
func goTrayToggleAutostart() {
	if globalCtrl == nil {
		return
	}
	globalCtrl.mu.Lock()
	next := !globalCtrl.autostart
	globalCtrl.mu.Unlock()
	if globalCtrl.opts.OnToggleAutostart != nil {
		go func() {
			if err := globalCtrl.opts.OnToggleAutostart(next); err == nil {
				globalCtrl.SetAutostart(next)
			}
		}()
	}
}

//export goTrayReconnect
func goTrayReconnect() {
	if globalCtrl != nil && globalCtrl.opts.OnReconnect != nil {
		go globalCtrl.opts.OnReconnect()
	}
}

//export goTrayQuit
func goTrayQuit() {
	if globalCtrl != nil && globalCtrl.opts.OnQuit != nil {
		globalCtrl.opts.OnQuit()
	}
}
