package tray

import (
	"fmt"
	"sync"
)

// Options configures callbacks and initial state for the system tray UI.
type Options struct {
	DashboardURL      string
	PopoverURL        string
	ShowSpeed         bool
	Autostart         bool
	OnOpenDashboard   func()
	OnToggleAutostart func(enabled bool) error
	OnToggleSpeed     func(enabled bool) error
	OnReconnect       func()
	OnQuit            func()
}

// Controller updates the live status shown by the platform tray.
type Controller struct {
	mu        sync.Mutex
	opts      Options
	connected bool
	downBps   int64
	upBps     int64
	todayTot  int64
	showSpeed bool
	autostart bool
}

var globalCtrl *Controller

// NewController creates a platform tray controller.
func NewController(opts Options) *Controller {
	c := &Controller{
		opts:      opts,
		showSpeed: opts.ShowSpeed,
		autostart: opts.Autostart,
	}
	globalCtrl = c
	return c
}

// UpdateMetrics refreshes the tray speed label / tooltip.
func (c *Controller) UpdateMetrics(connected bool, downBps, upBps, todayTotal int64) {
	c.mu.Lock()
	c.connected = connected
	c.downBps = downBps
	c.upBps = upBps
	c.todayTot = todayTotal
	showSpeed := c.showSpeed
	c.mu.Unlock()

	var title string
	if showSpeed {
		if !connected {
			title = " --"
		} else {
			title = " ↓" + FormatCompactSpeed(downBps)
		}
	}
	tooltip := fmt.Sprintf("FlClash Traffic Monitor\n↓ %s/s  ↑ %s/s\n今日总计: %s",
		FormatCompactSpeed(downBps),
		FormatCompactSpeed(upBps),
		FormatCompactBytes(todayTotal),
	)
	if !connected {
		tooltip = "FlClash Traffic Monitor (未连接控制器)"
	}
	platformUpdateDisplay(title, tooltip)
}

// SetShowSpeed updates the tray speed visibility preference.
func (c *Controller) SetShowSpeed(enabled bool) {
	c.mu.Lock()
	c.showSpeed = enabled
	conn, down, up, tot := c.connected, c.downBps, c.upBps, c.todayTot
	c.mu.Unlock()
	c.UpdateMetrics(conn, down, up, tot)
	platformUpdateMenuState(enabled, c.autostart)
}

// SetAutostart updates the autostart checkmark in the tray menu.
func (c *Controller) SetAutostart(enabled bool) {
	c.mu.Lock()
	c.autostart = enabled
	showSpeed := c.showSpeed
	c.mu.Unlock()
	platformUpdateMenuState(showSpeed, enabled)
}

// FormatCompactSpeed formats bytes/sec into a tight menu-bar string like "1.2M" or "42K".
func FormatCompactSpeed(bps int64) string {
	if bps <= 0 {
		return "0B"
	}
	return FormatCompactBytes(bps)
}

// FormatCompactBytes formats byte counts compactly.
func FormatCompactBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%dB", n)
	}
	v := float64(n) / 1024.0
	if v < 1024 {
		if v >= 100 {
			return fmt.Sprintf("%.0fK", v)
		}
		return fmt.Sprintf("%.1fK", v)
	}
	v /= 1024.0
	if v < 1024 {
		if v >= 100 {
			return fmt.Sprintf("%.0fM", v)
		}
		return fmt.Sprintf("%.1fM", v)
	}
	v /= 1024.0
	return fmt.Sprintf("%.2fG", v)
}
