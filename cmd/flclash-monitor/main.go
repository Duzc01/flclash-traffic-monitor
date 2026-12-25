package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/Duzc01/flclash-traffic-monitor/internal/autostart"
	"github.com/Duzc01/flclash-traffic-monitor/internal/collector"
	"github.com/Duzc01/flclash-traffic-monitor/internal/config"
	"github.com/Duzc01/flclash-traffic-monitor/internal/server"
	"github.com/Duzc01/flclash-traffic-monitor/internal/storage"
	"github.com/Duzc01/flclash-traffic-monitor/internal/tray"
)

// Version is overridden at build time via -ldflags "-X main.Version=...".
var Version = "0.1.0"

func init() {
	// Ensure macOS Cocoa and Windows Win32 event loops stay locked to the main OS thread.
	runtime.LockOSThread()
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "-v", "--version":
			fmt.Printf("flclash-traffic-monitor v%s (%s/%s)\n", Version, runtime.GOOS, runtime.GOARCH)
			return
		case "top":
			runTopCLI(os.Args[2:])
			return
		case "status":
			runStatusCLI()
			return
		}
	}

	headless := flag.Bool("headless", false, "Run without system tray icon (background server only)")
	dataDir := flag.String("data-dir", "", "Override application data directory")
	listen := flag.String("listen", "", "Override HTTP listen address (e.g. 127.0.0.1:19090)")
	flag.Parse()

	cfgMgr, err := config.NewManager(*dataDir)
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}
	if strings.TrimSpace(*listen) != "" {
		_, _ = cfgMgr.Update(func(c *config.AppConfig) {
			c.ListenAddr = strings.TrimSpace(*listen)
		})
	}

	store, err := storage.Open(cfgMgr.DBPath())
	if err != nil {
		log.Fatalf("failed to open sqlite database: %v", err)
	}
	defer store.Close()

	coll := collector.New(cfgMgr, store)
	srv := server.New(Version, cfgMgr, store, coll)
	if err := srv.Start(); err != nil {
		log.Fatalf("failed to start HTTP server: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go coll.Run(ctx)

	shutdown := func() {
		cancel()
		_ = coll.Flush(time.Now())
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}

	if *headless {
		log.Printf("FlClash Traffic Monitor v%s listening at %s (data: %s)", Version, srv.URL(), cfgMgr.DataDir())
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		shutdown()
		return
	}

	cfg := cfgMgr.Get()
	trayCtrl := tray.NewController(tray.Options{
		DashboardURL: srv.URL(),
		PopoverURL:   srv.URL() + "/popover",
		ShowSpeed:    cfg.ShowSpeedInTray,
		Autostart:    autostart.IsEnabled(),
		OnOpenDashboard: func() {
			_ = server.OpenBrowser(srv.URL())
		},
		OnToggleAutostart: func(enabled bool) error {
			if enabled {
				return autostart.Enable()
			}
			return autostart.Disable()
		},
		OnToggleSpeed: func(enabled bool) error {
			_, err := cfgMgr.Update(func(c *config.AppConfig) {
				c.ShowSpeedInTray = enabled
			})
			return err
		},
		OnReconnect: func() {
			coll.TriggerReconnect()
		},
		OnQuit: shutdown,
	})

	cfgMgr.OnChange(func(next config.AppConfig) {
		trayCtrl.SetShowSpeed(next.ShowSpeedInTray)
	})

	// Feed real-time speed and today's total to the tray indicator.
	go func() {
		ch, unsub := coll.Subscribe()
		defer unsub()
		var lastTodayTotal int64
		var lastTodayFetch time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case live := <-ch:
				if time.Since(lastTodayFetch) > 10*time.Second {
					now := time.Now()
					start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
					if sum, err := store.QuerySummary(storage.QueryFilter{From: start, To: now.Add(time.Minute)}); err == nil {
						lastTodayTotal = sum.TotalBytes
						lastTodayFetch = now
					}
				}
				trayCtrl.UpdateMetrics(live.Connected, live.DownBps, live.UpBps, lastTodayTotal)
			}
		}
	}()

	// Handle OS termination signals cleanly even in tray mode.
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		shutdown()
		trayCtrl.Quit()
	}()

	trayCtrl.Run()
}

func runStatusCLI() {
	cfgMgr, err := config.NewManager("")
	if err != nil {
		log.Fatalf("config error: %v", err)
	}
	disc := config.DiscoverFlClash()
	fmt.Printf("Version:    v%s\n", Version)
	fmt.Printf("Data Dir:   %s\n", cfgMgr.DataDir())
	fmt.Printf("DB Path:    %s\n", cfgMgr.DBPath())
	fmt.Printf("Autostart:  %v\n", autostart.IsEnabled())
	fmt.Printf("FlClash:    %s (%s)\n", disc.Status, disc.Message)
	if disc.ConfigPath != "" {
		fmt.Printf("Config:     %s\n", disc.ConfigPath)
	}
}

func runTopCLI(args []string) {
	fs := flag.NewFlagSet("top", flag.ExitOnError)
	preset := fs.String("since", "today", "Time range: today, yesterday, weekend, 24h, 3d, 7d, 30d")
	groupBy := fs.String("by", "process", "Group by: process, host, outbound, outbound_group")
	exitType := fs.String("exit", "all", "Filter exit type: all, proxy_all, proxy, self_hosted, direct")
	limit := fs.Int("limit", 20, "Max rows")
	dataDir := fs.String("data-dir", "", "Override data directory")
	_ = fs.Parse(args)

	cfgMgr, err := config.NewManager(*dataDir)
	if err != nil {
		log.Fatalf("config error: %v", err)
	}
	store, err := storage.Open(cfgMgr.DBPath())
	if err != nil {
		log.Fatalf("db error: %v", err)
	}
	defer store.Close()

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	var from, to time.Time
	to = now.Add(time.Minute)
	switch *preset {
	case "24h":
		from = now.Add(-24 * time.Hour)
	case "yesterday":
		from, to = today.AddDate(0, 0, -1), today
	case "weekend":
		wd := int(now.Weekday())
		if wd == 6 {
			from = today
		} else if wd == 0 {
			from = today.AddDate(0, 0, -1)
		} else {
			from = today.AddDate(0, 0, -(wd + 1))
		}
		to = from.AddDate(0, 0, 2)
	case "3d":
		from = now.Add(-72 * time.Hour)
	case "7d":
		from = today.AddDate(0, 0, -6)
	case "30d":
		from = today.AddDate(0, 0, -29)
	default:
		from = today
	}

	filter := storage.QueryFilter{
		From:         from,
		To:           to,
		OutboundType: *exitType,
	}
	sum, err := store.QuerySummary(filter)
	if err != nil {
		log.Fatalf("query error: %v", err)
	}
	items, _, err := store.QueryRanking(filter, *groupBy, *limit)
	if err != nil {
		log.Fatalf("ranking error: %v", err)
	}

	fmt.Printf("Range: %s ~ %s | Total: %s (Airport: %s, Self: %s, Direct: %s) | Coverage: %.1f%%\n\n",
		from.Format("2006-01-02 15:04"),
		to.Format("2006-01-02 15:04"),
		humanBytes(sum.TotalBytes),
		humanBytes(sum.AirportBytes),
		humanBytes(sum.SelfHostedBytes),
		humanBytes(sum.DirectBytes),
		sum.CoveragePct,
	)

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "RANK\t%s\tDOWNLOAD\tUPLOAD\tTOTAL\tSHARE\n", strings.ToUpper(*groupBy))
	for i, it := range items {
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%.1f%%\n",
			i+1, it.Key, humanBytes(it.DownloadBytes), humanBytes(it.UploadBytes), humanBytes(it.TotalBytes), it.SharePct)
	}
	_ = w.Flush()
}

func humanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(n) / 1024
	for _, u := range units {
		if v < 1024 || u == "TB" {
			return fmt.Sprintf("%.2f %s", v, u)
		}
		v /= 1024
	}
	return fmt.Sprintf("%d B", n)
}
