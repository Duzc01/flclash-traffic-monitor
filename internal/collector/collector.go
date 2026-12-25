package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Duzc01/flclash-traffic-monitor/internal/config"
	"github.com/Duzc01/flclash-traffic-monitor/internal/storage"
	"github.com/gorilla/websocket"
)

// MihomoSnapshot matches Mihomo's /connections WebSocket JSON payload.
type MihomoSnapshot struct {
	DownloadTotal int64        `json:"downloadTotal"`
	UploadTotal   int64        `json:"uploadTotal"`
	Memory        int64        `json:"memory"`
	Connections   []MihomoConn `json:"connections"`
}

// MihomoConn matches each active connection entry in Mihomo /connections.
type MihomoConn struct {
	ID          string         `json:"id"`
	Metadata    MihomoMetadata `json:"metadata"`
	Upload      int64          `json:"upload"`
	Download    int64          `json:"download"`
	Start       string         `json:"start"`
	Chains      []string       `json:"chains"`
	Rule        string         `json:"rule"`
	RulePayload string         `json:"rulePayload"`
}

// MihomoMetadata contains per-connection process and destination fields.
type MihomoMetadata struct {
	Network         string `json:"network"`
	Type            string `json:"type"`
	SourceIP        string `json:"sourceIP"`
	DestinationIP   string `json:"destinationIP"`
	SourcePort      string `json:"sourcePort"`
	DestinationPort string `json:"destinationPort"`
	Host            string `json:"host"`
	Process         string `json:"process"`
	ProcessPath     string `json:"processPath"`
	SniffHost       string `json:"sniffHost"`
}

// SpeedPoint is one second of live throughput for sparklines.
type SpeedPoint struct {
	Unix     int64 `json:"unix"`
	UpBps    int64 `json:"up_bps"`
	DownBps  int64 `json:"down_bps"`
	ConnCnt  int   `json:"conn_count"`
}

// LiveConnection is a compact view of an active connection for the UI.
type LiveConnection struct {
	ID            string `json:"id"`
	Process       string `json:"process"`
	Host          string `json:"host"`
	Network       string `json:"network"`
	Outbound      string `json:"outbound"`
	OutboundGroup string `json:"outbound_group"`
	OutboundType  string `json:"outbound_type"`
	Rule          string `json:"rule"`
	Upload        int64  `json:"upload"`
	Download      int64  `json:"download"`
	UpBps         int64  `json:"up_bps"`
	DownBps       int64  `json:"down_bps"`
	Start         string `json:"start"`
}

// LiveStatus represents the collector's live health and real-time telemetry.
type LiveStatus struct {
	Connected       bool                   `json:"connected"`
	ControllerAddr  string                 `json:"controller_addr"`
	LastError       string                 `json:"last_error,omitempty"`
	Discovery       config.DiscoveryResult `json:"discovery"`
	UpBps           int64                  `json:"up_bps"`
	DownBps         int64                  `json:"down_bps"`
	ActiveConns     int                    `json:"active_conns"`
	CoreMemoryBytes int64                  `json:"core_memory_bytes"`
	SpeedHistory    []SpeedPoint           `json:"speed_history"`
	UpdatedAtUnix   int64                  `json:"updated_at_unix"`
}

type trackedConn struct {
	upload   int64
	download int64
	upBps    int64
	downBps  int64
}

type deltaKey struct {
	process       string
	host          string
	outbound      string
	outboundGroup string
	rule          string
}

// Collector streams Mihomo /connections WebSocket snapshots, computes exact deltas,
// and flushes aggregated metrics into SQLite.
type Collector struct {
	cfgMgr *config.Manager
	store  *storage.Store

	mu              sync.RWMutex
	connected       bool
	controllerAddr  string
	lastError       string
	lastDiscovery   config.DiscoveryResult
	upBps           int64
	downBps         int64
	coreMemory      int64
	activeConns     []LiveConnection
	speedHistory    []SpeedPoint
	updatedAt       time.Time
	prevTotalUp     int64
	prevTotalDown   int64
	hasPrevTotal    bool
	lastSnapTime    time.Time
	tracked         map[string]trackedConn
	pending         map[deltaKey]*storage.TrafficDelta
	pendingUnattr   storage.UnattributedDelta
	subscribers     map[chan LiveStatus]struct{}
	reconnectSignal chan struct{}
}

// New creates a Collector backed by cfgMgr and store.
func New(cfgMgr *config.Manager, store *storage.Store) *Collector {
	c := &Collector{
		cfgMgr:          cfgMgr,
		store:           store,
		tracked:         make(map[string]trackedConn),
		pending:         make(map[deltaKey]*storage.TrafficDelta),
		subscribers:     make(map[chan LiveStatus]struct{}),
		reconnectSignal: make(chan struct{}, 1),
		speedHistory:    make([]SpeedPoint, 0, 60),
	}
	cfgMgr.OnChange(func(_ config.AppConfig) {
		c.TriggerReconnect()
	})
	return c
}

// TriggerReconnect asks the collector loop to immediately re-read config and reconnect.
func (c *Collector) TriggerReconnect() {
	select {
	case c.reconnectSignal <- struct{}{}:
	default:
	}
}

// Subscribe returns a channel receiving live telemetry updates and an unsubscribe func.
func (c *Collector) Subscribe() (<-chan LiveStatus, func()) {
	ch := make(chan LiveStatus, 4)
	c.mu.Lock()
	c.subscribers[ch] = struct{}{}
	c.mu.Unlock()
	return ch, func() {
		c.mu.Lock()
		delete(c.subscribers, ch)
		c.mu.Unlock()
	}
}

// Status returns the latest telemetry snapshot.
func (c *Collector) Status() LiveStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	hist := make([]SpeedPoint, len(c.speedHistory))
	copy(hist, c.speedHistory)
	return LiveStatus{
		Connected:       c.connected,
		ControllerAddr:  c.controllerAddr,
		LastError:       c.lastError,
		Discovery:       c.lastDiscovery,
		UpBps:           c.upBps,
		DownBps:         c.downBps,
		ActiveConns:     len(c.activeConns),
		CoreMemoryBytes: c.coreMemory,
		SpeedHistory:    hist,
		UpdatedAtUnix:   c.updatedAt.Unix(),
	}
}

// ActiveConnections returns the latest live active connections sorted by total bytes.
func (c *Collector) ActiveConnections(limit int) []LiveConnection {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if limit <= 0 || limit > len(c.activeConns) {
		limit = len(c.activeConns)
	}
	out := make([]LiveConnection, limit)
	copy(out, c.activeConns[:limit])
	return out
}

// Run starts the collector and periodic SQLite flush loop until ctx is canceled.
func (c *Collector) Run(ctx context.Context) {
	go c.flushLoop(ctx)

	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			_ = c.Flush(time.Now())
			return
		default:
		}

		addr, secret, disc := c.cfgMgr.EffectiveController()
		c.mu.Lock()
		c.controllerAddr = addr
		c.lastDiscovery = disc
		c.mu.Unlock()

		if secret == "" && c.cfgMgr.Get().AutoDiscover && !disc.Ready {
			c.setDisconnected(disc.Message)
			if !c.waitOrReconnect(ctx, 3*time.Second) {
				return
			}
			continue
		}

		err := c.streamOnce(ctx, addr, secret)
		if ctx.Err() != nil {
			_ = c.Flush(time.Now())
			return
		}
		if err != nil {
			c.setDisconnected(err.Error())
		} else {
			c.setDisconnected("连接已断开，正在重连...")
		}
		if !c.waitOrReconnect(ctx, backoff) {
			return
		}
		if backoff < 8*time.Second {
			backoff *= 2
		}
	}
}

func (c *Collector) waitOrReconnect(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-c.reconnectSignal:
		return true
	case <-timer.C:
		return true
	}
}

func (c *Collector) streamOnce(ctx context.Context, addr, secret string) error {
	cfg := c.cfgMgr.Get()
	wsURL := url.URL{
		Scheme: "ws",
		Host:   addr,
		Path:   "/connections",
	}
	q := wsURL.Query()
	q.Set("interval", fmt.Sprintf("%d", cfg.PollIntervalMs))
	if secret != "" {
		q.Set("token", secret)
	}
	wsURL.RawQuery = q.Encode()

	header := http.Header{}
	if secret != "" {
		header.Set("Authorization", "Bearer "+secret)
	}

	dialer := websocket.Dialer{
		HandshakeTimeout: 4 * time.Second,
		Proxy:            nil, // Never route loopback controller through proxy!
	}
	conn, resp, err := dialer.DialContext(ctx, wsURL.String(), header)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return fmt.Errorf("外部控制器鉴权失败 (HTTP 401)，请检查 Secret 是否与 FlClash 一致")
		}
		return fmt.Errorf("无法连接 FlClash 控制器 (%s): %v", addr, err)
	}
	defer conn.Close()

	// Cancel WS read when ctx is canceled or reconnect is requested.
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-c.reconnectSignal:
			_ = conn.Close()
		case <-done:
		}
	}()
	defer close(done)

	c.mu.Lock()
	c.connected = true
	c.lastError = ""
	c.hasPrevTotal = false
	c.tracked = make(map[string]trackedConn)
	c.mu.Unlock()
	c.broadcast()

	for {
		_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
		_, payload, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		var snap MihomoSnapshot
		if err := json.Unmarshal(payload, &snap); err != nil {
			continue
		}
		c.ProcessSnapshot(time.Now(), &snap)
	}
}

func (c *Collector) setDisconnected(reason string) {
	c.mu.Lock()
	c.connected = false
	c.lastError = reason
	c.upBps = 0
	c.downBps = 0
	c.activeConns = nil
	c.updatedAt = time.Now()
	c.mu.Unlock()
	c.broadcast()
}

// ProcessSnapshot ingests a single Mihomo /connections snapshot, updating in-memory
// deltas, active connection views, and live speed history.
func (c *Collector) ProcessSnapshot(now time.Time, snap *MihomoSnapshot) {
	cfg := c.cfgMgr.Get()
	c.mu.Lock()

	elapsedSec := 1.0
	if !c.lastSnapTime.IsZero() {
		dt := now.Sub(c.lastSnapTime).Seconds()
		if dt > 0.05 && dt < 30 {
			elapsedSec = dt
		}
	}

	var globalDeltaUp, globalDeltaDown int64
	if c.hasPrevTotal {
		if snap.UploadTotal >= c.prevTotalUp {
			globalDeltaUp = snap.UploadTotal - c.prevTotalUp
		} else {
			// Core restarted and counters reset to 0.
			globalDeltaUp = snap.UploadTotal
			c.tracked = make(map[string]trackedConn)
		}
		if snap.DownloadTotal >= c.prevTotalDown {
			globalDeltaDown = snap.DownloadTotal - c.prevTotalDown
		} else {
			globalDeltaDown = snap.DownloadTotal
			c.tracked = make(map[string]trackedConn)
		}
	}
	firstSnap := !c.hasPrevTotal
	c.prevTotalUp = snap.UploadTotal
	c.prevTotalDown = snap.DownloadTotal
	c.hasPrevTotal = true
	c.lastSnapTime = now
	c.coreMemory = snap.Memory

	nextTracked := make(map[string]trackedConn, len(snap.Connections))
	live := make([]LiveConnection, 0, len(snap.Connections))

	var attrDeltaUp, attrDeltaDown int64

	for _, mc := range snap.Connections {
		proc := cleanProcessName(mc.Metadata.Process, mc.Metadata.ProcessPath)
		host := cleanHost(mc.Metadata)
		outbound, group := parseChains(mc.Chains)
		outType := classifyOutbound(outbound, group, cfg.SelfHostedHints)
		rule := formatRule(mc.Rule, mc.RulePayload)

		prev, existed := c.tracked[mc.ID]
		var dUp, dDown int64
		var isNewConn bool
		if existed {
			if mc.Upload >= prev.upload {
				dUp = mc.Upload - prev.upload
			}
			if mc.Download >= prev.download {
				dDown = mc.Download - prev.download
			}
		} else if !firstSnap {
			// New connection opened since last snapshot: attribute its initial bytes.
			dUp = mc.Upload
			dDown = mc.Download
			isNewConn = true
		}

		upBps := int64(float64(dUp) / elapsedSec)
		downBps := int64(float64(dDown) / elapsedSec)

		nextTracked[mc.ID] = trackedConn{
			upload:   mc.Upload,
			download: mc.Download,
			upBps:    upBps,
			downBps:  downBps,
		}

		if dUp > 0 || dDown > 0 || isNewConn {
			attrDeltaUp += dUp
			attrDeltaDown += dDown
			k := deltaKey{
				process:       proc,
				host:          host,
				outbound:      outbound,
				outboundGroup: group,
				rule:          rule,
			}
			entry, ok := c.pending[k]
			if !ok {
				entry = &storage.TrafficDelta{
					Process:       proc,
					ProcessPath:   mc.Metadata.ProcessPath,
					Host:          host,
					Outbound:      outbound,
					OutboundGroup: group,
					OutboundType:  outType,
					Rule:          rule,
				}
				c.pending[k] = entry
			}
			entry.UploadBytes += dUp
			entry.DownloadBytes += dDown
			if isNewConn {
				entry.ConnCount++
			}
		}

		live = append(live, LiveConnection{
			ID:            mc.ID,
			Process:       proc,
			Host:          host,
			Network:       mc.Metadata.Network,
			Outbound:      outbound,
			OutboundGroup: group,
			OutboundType:  outType,
			Rule:          rule,
			Upload:        mc.Upload,
			Download:      mc.Download,
			UpBps:         upBps,
			DownBps:       downBps,
			Start:         mc.Start,
		})
	}

	c.tracked = nextTracked

	if !firstSnap {
		if globalDeltaUp < attrDeltaUp {
			globalDeltaUp = attrDeltaUp
		}
		if globalDeltaDown < attrDeltaDown {
			globalDeltaDown = attrDeltaDown
		}
		c.pendingUnattr.TotalUp += globalDeltaUp
		c.pendingUnattr.TotalDown += globalDeltaDown
		c.pendingUnattr.AttributedUp += attrDeltaUp
		c.pendingUnattr.AttributedDown += attrDeltaDown
		c.pendingUnattr.UnattrUp += globalDeltaUp - attrDeltaUp
		c.pendingUnattr.UnattrDown += globalDeltaDown - attrDeltaDown

		c.upBps = int64(float64(globalDeltaUp) / elapsedSec)
		c.downBps = int64(float64(globalDeltaDown) / elapsedSec)

		sec := now.Unix()
		if len(c.speedHistory) == 0 || c.speedHistory[len(c.speedHistory)-1].Unix != sec {
			c.speedHistory = append(c.speedHistory, SpeedPoint{
				Unix:    sec,
				UpBps:   c.upBps,
				DownBps: c.downBps,
				ConnCnt: len(live),
			})
			if len(c.speedHistory) > 60 {
				c.speedHistory = c.speedHistory[len(c.speedHistory)-60:]
			}
		} else {
			last := &c.speedHistory[len(c.speedHistory)-1]
			last.UpBps = (last.UpBps + c.upBps) / 2
			last.DownBps = (last.DownBps + c.downBps) / 2
			last.ConnCnt = len(live)
		}
	}

	sort.Slice(live, func(i, j int) bool {
		si := live[i].UpBps + live[i].DownBps
		sj := live[j].UpBps + live[j].DownBps
		if si != sj {
			return si > sj
		}
		return (live[i].Upload + live[i].Download) > (live[j].Upload + live[j].Download)
	})
	c.activeConns = live
	c.updatedAt = now
	c.mu.Unlock()

	c.broadcast()
}

// Flush writes accumulated deltas into SQLite.
func (c *Collector) Flush(now time.Time) error {
	c.mu.Lock()
	if len(c.pending) == 0 && c.pendingUnattr.TotalUp == 0 && c.pendingUnattr.TotalDown == 0 {
		c.mu.Unlock()
		return nil
	}
	batch := make([]storage.TrafficDelta, 0, len(c.pending))
	for _, v := range c.pending {
		batch = append(batch, *v)
	}
	unattr := c.pendingUnattr
	c.pending = make(map[deltaKey]*storage.TrafficDelta)
	c.pendingUnattr = storage.UnattributedDelta{}
	c.mu.Unlock()

	return c.store.RecordBatch(now, batch, unattr)
}

func (c *Collector) flushLoop(ctx context.Context) {
	pruneTicker := time.NewTicker(time.Hour)
	defer pruneTicker.Stop()

	for {
		interval := time.Duration(c.cfgMgr.Get().FlushIntervalSec) * time.Second
		if interval < 2*time.Second {
			interval = 10 * time.Second
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = c.Flush(time.Now())
			return
		case <-timer.C:
			_ = c.Flush(time.Now())
		case <-pruneTicker.C:
			timer.Stop()
			_ = c.store.Prune(time.Now(), c.cfgMgr.Get().RetentionDays)
		}
	}
}

func (c *Collector) broadcast() {
	status := c.Status()
	c.mu.RLock()
	for ch := range c.subscribers {
		select {
		case ch <- status:
		default:
		}
	}
	c.mu.RUnlock()
}

func cleanProcessName(proc, procPath string) string {
	p := strings.TrimSpace(proc)
	if p == "" && procPath != "" {
		p = filepath.Base(procPath)
	}
	if p == "" {
		return "(unknown)"
	}
	return p
}

func cleanHost(m MihomoMetadata) string {
	for _, cand := range []string{m.Host, m.SniffHost, m.DestinationIP} {
		if s := strings.TrimSpace(cand); s != "" {
			return strings.ToLower(s)
		}
	}
	return "(unknown)"
}

// parseChains extracts the leaf outbound node and top-level proxy group from Mihomo chains.
// Mihomo orders chains from leaf node [0] to outermost group [len-1].
func parseChains(chains []string) (outbound, group string) {
	if len(chains) == 0 {
		return "DIRECT", ""
	}
	outbound = strings.TrimSpace(chains[0])
	if outbound == "" {
		outbound = "DIRECT"
	}
	if len(chains) > 1 {
		group = strings.TrimSpace(chains[len(chains)-1])
	}
	return outbound, group
}

func classifyOutbound(outbound, group string, selfHostedHints []string) string {
	upper := strings.ToUpper(outbound)
	if upper == "DIRECT" || upper == "PASS" || upper == "COMPATIBLE" {
		return "direct"
	}
	if strings.HasPrefix(upper, "REJECT") || upper == "DROP" {
		return "reject"
	}
	for _, hint := range selfHostedHints {
		h := strings.TrimSpace(hint)
		if h == "" {
			continue
		}
		if strings.Contains(strings.ToLower(outbound), strings.ToLower(h)) {
			return "self_hosted"
		}
	}
	return "proxy"
}

func formatRule(rule, payload string) string {
	r := strings.TrimSpace(rule)
	p := strings.TrimSpace(payload)
	if r == "" {
		return ""
	}
	if p == "" {
		return r
	}
	return r + ":" + p
}
