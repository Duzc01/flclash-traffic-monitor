//go:build !darwin && !windows

package tray

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func (c *Controller) Run() {
	fmt.Printf("FlClash Traffic Monitor running in headless mode.\nDashboard: %s\n", c.opts.DashboardURL)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	<-ch
	if c.opts.OnQuit != nil {
		c.opts.OnQuit()
	}
}

func (c *Controller) Quit() {}

func platformUpdateDisplay(title, tooltip string)     {}
func platformUpdateMenuState(showSpeed, autostart bool) {}
