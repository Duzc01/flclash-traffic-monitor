package server

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Duzc01/flclash-traffic-monitor/internal/autostart"
	"github.com/Duzc01/flclash-traffic-monitor/internal/collector"
	"github.com/Duzc01/flclash-traffic-monitor/internal/config"
	"github.com/Duzc01/flclash-traffic-monitor/internal/storage"
	"github.com/Duzc01/flclash-traffic-monitor/internal/web"
	"github.com/gorilla/websocket"
)

// Server serves both the REST/WS analytics API and embedded Dashboard/Popover UI.
type Server struct {
	version   string
	cfgMgr    *config.Manager
	store     *storage.Store
	collector *collector.Collector
	httpSrv   *http.Server
	listenURL string
	upgrader  websocket.Upgrader
}

// New constructs a Server bound to cfgMgr, store, and collector.
func New(version string, cfgMgr *config.Manager, store *storage.Store, coll *collector.Collector) *Server {
	s := &Server{
		version:   version,
		cfgMgr:    cfgMgr,
		store:     store,
		collector: coll,
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				origin := r.Header.Get("Origin")
				if origin == "" {
					return true
				}
				return strings.Contains(origin, "127.0.0.1") || strings.Contains(origin, "localhost")
			},
		},
	}
	return s
}

// URL returns the base HTTP URL where the server is listening.
func (s *Server) URL() string {
	if s.listenURL != "" {
		return s.listenURL
	}
	return "http://" + s.cfgMgr.Get().ListenAddr
}

// Start binds the TCP listener and begins serving HTTP requests in a goroutine.
func (s *Server) Start() error {
	addr := s.cfgMgr.Get().ListenAddr
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		// Fallback to an ephemeral loopback port if the configured port is busy.
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
	}
	s.listenURL = "http://" + ln.Addr().String()
	s.httpSrv = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return nil
}

// Shutdown gracefully stops the HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	if s.httpSrv == nil {
		return nil
	}
	return s.httpSrv.Shutdown(ctx)
}

// Handler builds the HTTP router (also exposed for unit tests).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/summary", s.handleSummary)
	mux.HandleFunc("/api/ranking", s.handleRanking)
	mux.HandleFunc("/api/drilldown", s.handleDrilldown)
	mux.HandleFunc("/api/timeline", s.handleTimeline)
	mux.HandleFunc("/api/outbounds", s.handleOutbounds)
	mux.HandleFunc("/api/live-connections", s.handleLiveConnections)
	mux.HandleFunc("/api/export.csv", s.handleExportCSV)
	mux.HandleFunc("/api/settings", s.handleSettings)
	mux.HandleFunc("/api/autostart", s.handleAutostart)
	mux.HandleFunc("/api/reconnect", s.handleReconnect)
	mux.HandleFunc("/api/open-dashboard", s.handleOpenDashboard)
	mux.HandleFunc("/ws/live", s.handleWSLive)

	sub, _ := fs.Sub(web.StaticFS, "static")
	fileServer := http.FileServer(http.FS(sub))
	mux.HandleFunc("/popover", func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(sub, "popover.html")
		if err != nil {
			http.Error(w, "popover not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			data, err := fs.ReadFile(sub, "index.html")
			if err != nil {
				http.Error(w, "index not found", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(data)
			return
		}
		fileServer.ServeHTTP(w, r)
	})

	return mux
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	status := s.collector.Status()
	todaySummary, _ := s.store.QuerySummary(storage.QueryFilter{
		From: startOfDay(time.Now()),
		To:   time.Now().Add(time.Minute),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"version":    s.version,
		"os":         runtime.GOOS,
		"dashboard":  s.URL(),
		"autostart":  autostart.IsEnabled(),
		"live":       status,
		"today":      todaySummary,
		"data_dir":   s.cfgMgr.DataDir(),
		"db_path":    s.cfgMgr.DBPath(),
		"server_now": time.Now().Unix(),
	})
}

func (s *Server) handleSummary(w http.ResponseWriter, r *http.Request) {
	_ = s.collector.Flush(time.Now())
	filter := parseFilter(r)
	sum, err := s.store.QuerySummary(filter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleRanking(w http.ResponseWriter, r *http.Request) {
	_ = s.collector.Flush(time.Now())
	filter := parseFilter(r)
	groupBy := r.URL.Query().Get("group_by")
	if groupBy == "" {
		groupBy = "process"
	}
	limit := parseIntParam(r, "limit", 50)
	items, total, err := s.store.QueryRanking(filter, groupBy, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if items == nil {
		items = []storage.RankItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"group_by":    groupBy,
		"total_bytes": total,
		"items":       items,
	})
}

func (s *Server) handleDrilldown(w http.ResponseWriter, r *http.Request) {
	_ = s.collector.Flush(time.Now())
	filter := parseFilter(r)
	dim := r.URL.Query().Get("dim")
	val := r.URL.Query().Get("value")
	subDim := r.URL.Query().Get("sub_dim")
	limit := parseIntParam(r, "limit", 30)

	switch dim {
	case "process":
		filter.Process = val
		if subDim == "" {
			subDim = "host"
		}
	case "host":
		filter.Host = val
		if subDim == "" {
			subDim = "process"
		}
	case "outbound":
		filter.Outbound = val
		if subDim == "" {
			subDim = "process"
		}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid dim"})
		return
	}

	items, total, err := s.store.QueryRanking(filter, subDim, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if items == nil {
		items = []storage.RankItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dim":         dim,
		"value":       val,
		"sub_dim":     subDim,
		"total_bytes": total,
		"items":       items,
	})
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	_ = s.collector.Flush(time.Now())
	filter := parseFilter(r)
	gran := r.URL.Query().Get("granularity")
	pts, err := s.store.QueryTimeline(filter, gran)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if pts == nil {
		pts = []storage.TimelinePoint{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from_unix": filter.From.Unix(),
		"to_unix":   filter.To.Unix(),
		"points":    pts,
	})
}

func (s *Server) handleOutbounds(w http.ResponseWriter, r *http.Request) {
	filter := parseFilter(r)
	list, err := s.store.ListOutbounds(filter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if list == nil {
		list = []storage.OutboundOption{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleLiveConnections(w http.ResponseWriter, r *http.Request) {
	limit := parseIntParam(r, "limit", 100)
	conns := s.collector.ActiveConnections(limit)
	if conns == nil {
		conns = []collector.LiveConnection{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":       len(conns),
		"connections": conns,
	})
}

func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	_ = s.collector.Flush(time.Now())
	filter := parseFilter(r)
	groupBy := r.URL.Query().Get("group_by")
	if groupBy == "" {
		groupBy = "process"
	}
	items, _, err := s.store.QueryRanking(filter, groupBy, 500)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="flclash-traffic-%s-%s.csv"`, groupBy, time.Now().Format("20060102-1504")))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"rank", groupBy, "outbound_type", "upload_bytes", "download_bytes", "total_bytes", "share_pct", "connections"})
	for i, it := range items {
		_ = cw.Write([]string{
			strconv.Itoa(i + 1),
			it.Key,
			it.OutboundType,
			strconv.FormatInt(it.UploadBytes, 10),
			strconv.FormatInt(it.DownloadBytes, 10),
			strconv.FormatInt(it.TotalBytes, 10),
			fmt.Sprintf("%.2f", it.SharePct),
			strconv.FormatInt(it.ConnCount, 10),
		})
	}
	cw.Flush()
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := s.cfgMgr.Get()
		disc := config.DiscoverFlClash()
		writeJSON(w, http.StatusOK, map[string]any{
			"config":    cfg,
			"discovery": disc,
			"autostart": autostart.IsEnabled(),
		})
	case http.MethodPut, http.MethodPost:
		var req struct {
			AutoDiscover     *bool    `json:"auto_discover"`
			ControllerAddr   *string  `json:"controller_addr"`
			ControllerSecret *string  `json:"controller_secret"`
			PollIntervalMs   *int     `json:"poll_interval_ms"`
			FlushIntervalSec *int     `json:"flush_interval_sec"`
			ShowSpeedInTray  *bool    `json:"show_speed_in_tray"`
			RetentionDays    *int     `json:"retention_days"`
			SelfHostedHints  []string `json:"self_hosted_hints"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		updated, err := s.cfgMgr.Update(func(c *config.AppConfig) {
			if req.AutoDiscover != nil {
				c.AutoDiscover = *req.AutoDiscover
			}
			if req.ControllerAddr != nil {
				c.ControllerAddr = strings.TrimSpace(*req.ControllerAddr)
			}
			if req.ControllerSecret != nil {
				c.ControllerSecret = strings.TrimSpace(*req.ControllerSecret)
			}
			if req.PollIntervalMs != nil {
				c.PollIntervalMs = *req.PollIntervalMs
			}
			if req.FlushIntervalSec != nil {
				c.FlushIntervalSec = *req.FlushIntervalSec
			}
			if req.ShowSpeedInTray != nil {
				c.ShowSpeedInTray = *req.ShowSpeedInTray
			}
			if req.RetentionDays != nil {
				c.RetentionDays = *req.RetentionDays
			}
			if req.SelfHostedHints != nil {
				c.SelfHostedHints = req.SelfHostedHints
			}
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"config":    updated,
			"discovery": config.DiscoverFlClash(),
		})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAutostart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var err error
	if req.Enabled {
		err = autostart.Enable()
	} else {
		err = autostart.Disable()
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": autostart.IsEnabled()})
}

func (s *Server) handleReconnect(w http.ResponseWriter, r *http.Request) {
	s.collector.TriggerReconnect()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"discovery": config.DiscoverFlClash(),
	})
}

func (s *Server) handleOpenDashboard(w http.ResponseWriter, r *http.Request) {
	target := s.URL()
	if q := r.URL.Query().Get("path"); strings.HasPrefix(q, "/") {
		target += q
	}
	_ = OpenBrowser(target)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "url": target})
}

func (s *Server) handleWSLive(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	ch, unsub := s.collector.Subscribe()
	defer unsub()

	// Send initial payload immediately.
	_ = conn.WriteJSON(s.collector.Status())

	// Drain client reads so close frames are detected promptly.
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-closed:
			return
		case status := <-ch:
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteJSON(status); err != nil {
				return
			}
		}
	}
}

// OpenBrowser opens url in the system's default web browser.
func OpenBrowser(targetURL string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", targetURL).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL).Start()
	default:
		return exec.Command("xdg-open", targetURL).Start()
	}
}

func parseFilter(r *http.Request) storage.QueryFilter {
	q := r.URL.Query()
	now := time.Now()
	from, to := resolveTimeRange(now, q.Get("preset"), q.Get("from"), q.Get("to"))
	return storage.QueryFilter{
		From:         from,
		To:           to,
		OutboundType: q.Get("outbound_type"),
		Outbound:     q.Get("outbound"),
		Process:      q.Get("process"),
		Host:         q.Get("host"),
		Search:       q.Get("search"),
	}
}

func resolveTimeRange(now time.Time, preset, fromStr, toStr string) (time.Time, time.Time) {
	if fromUnix, err := strconv.ParseInt(fromStr, 10, 64); err == nil && fromUnix > 0 {
		from := time.Unix(fromUnix, 0)
		to := now.Add(time.Minute)
		if toUnix, err := strconv.ParseInt(toStr, 10, 64); err == nil && toUnix > fromUnix {
			to = time.Unix(toUnix, 0)
		}
		return from, to
	}
	today := startOfDay(now)
	switch preset {
	case "1h":
		return now.Add(-time.Hour), now.Add(time.Minute)
	case "24h":
		return now.Add(-24 * time.Hour), now.Add(time.Minute)
	case "yesterday":
		return today.AddDate(0, 0, -1), today
	case "weekend":
		// Most recent Saturday 00:00 through Sunday 23:59:59 (or current weekend).
		wd := int(now.Weekday()) // Sun=0, Sat=6
		var sat time.Time
		if wd == 6 {
			sat = today
		} else if wd == 0 {
			sat = today.AddDate(0, 0, -1)
		} else {
			sat = today.AddDate(0, 0, -(wd + 1))
		}
		return sat, sat.AddDate(0, 0, 2)
	case "3d":
		return now.Add(-72 * time.Hour), now.Add(time.Minute)
	case "7d":
		return today.AddDate(0, 0, -6), now.Add(time.Minute)
	case "30d":
		return today.AddDate(0, 0, -29), now.Add(time.Minute)
	default: // "today"
		return today, now.Add(time.Minute)
	}
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func parseIntParam(r *http.Request, name string, def int) int {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return def
	}
	return v
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
