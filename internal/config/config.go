package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// AppConfig holds persistent user settings for flclash-traffic-monitor.
type AppConfig struct {
	ListenAddr       string   `json:"listen_addr"`
	AutoDiscover     bool     `json:"auto_discover"`
	ControllerAddr   string   `json:"controller_addr"`
	ControllerSecret string   `json:"controller_secret"`
	PollIntervalMs   int      `json:"poll_interval_ms"`
	FlushIntervalSec int      `json:"flush_interval_sec"`
	ShowSpeedInTray  bool     `json:"show_speed_in_tray"`
	RetentionDays    int      `json:"retention_days"`
	SelfHostedHints  []string `json:"self_hosted_hints"`
}

// DefaultConfig returns sensible defaults tuned for low overhead and high accuracy.
func DefaultConfig() AppConfig {
	return AppConfig{
		ListenAddr:       "127.0.0.1:19090",
		AutoDiscover:     true,
		ControllerAddr:   "127.0.0.1:9090",
		ControllerSecret: "",
		PollIntervalMs:   500,
		FlushIntervalSec: 10,
		ShowSpeedInTray:  true,
		RetentionDays:    365,
		SelfHostedHints:  []string{"GCP-", "AWS-", "VPS-", "Self-"},
	}
}

// Manager provides thread-safe access to AppConfig persisted on disk.
type Manager struct {
	mu       sync.RWMutex
	cfg      AppConfig
	dataDir  string
	filePath string
	onChange []func(AppConfig)
}

// DefaultDataDir returns the OS-standard application data directory.
func DefaultDataDir() string {
	if custom := strings.TrimSpace(os.Getenv("FLCLASH_MONITOR_DATA_DIR")); custom != "" {
		return custom
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".flclash-traffic-monitor"
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "flclash-traffic-monitor")
	case "windows":
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "flclash-traffic-monitor")
		}
		return filepath.Join(home, "AppData", "Roaming", "flclash-traffic-monitor")
	default:
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			return filepath.Join(xdg, "flclash-traffic-monitor")
		}
		return filepath.Join(home, ".local", "share", "flclash-traffic-monitor")
	}
}

// NewManager loads or initializes configuration in dataDir.
func NewManager(dataDir string) (*Manager, error) {
	if dataDir == "" {
		dataDir = DefaultDataDir()
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	m := &Manager{
		cfg:      DefaultConfig(),
		dataDir:  dataDir,
		filePath: filepath.Join(dataDir, "settings.json"),
	}
	if err := m.load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return m, nil
}

func (m *Manager) load() error {
	raw, err := os.ReadFile(m.filePath)
	if err != nil {
		return err
	}
	cfg := DefaultConfig()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	normalize(&cfg)
	m.cfg = cfg
	return nil
}

func normalize(cfg *AppConfig) {
	if strings.TrimSpace(cfg.ListenAddr) == "" {
		cfg.ListenAddr = "127.0.0.1:19090"
	}
	if cfg.PollIntervalMs < 200 {
		cfg.PollIntervalMs = 200
	}
	if cfg.PollIntervalMs > 5000 {
		cfg.PollIntervalMs = 5000
	}
	if cfg.FlushIntervalSec < 2 {
		cfg.FlushIntervalSec = 2
	}
	if cfg.FlushIntervalSec > 120 {
		cfg.FlushIntervalSec = 120
	}
	if cfg.RetentionDays < 7 {
		cfg.RetentionDays = 7
	}
	if cfg.SelfHostedHints == nil {
		cfg.SelfHostedHints = []string{}
	}
}

func (m *Manager) DataDir() string {
	return m.dataDir
}

func (m *Manager) DBPath() string {
	return filepath.Join(m.dataDir, "traffic.db")
}

func (m *Manager) Get() AppConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.cfg
	cp.SelfHostedHints = append([]string(nil), m.cfg.SelfHostedHints...)
	return cp
}

func (m *Manager) Update(fn func(*AppConfig)) (AppConfig, error) {
	m.mu.Lock()
	next := m.cfg
	next.SelfHostedHints = append([]string(nil), m.cfg.SelfHostedHints...)
	fn(&next)
	normalize(&next)

	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		m.mu.Unlock()
		return AppConfig{}, err
	}
	tmp := m.filePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		m.mu.Unlock()
		return AppConfig{}, err
	}
	if err := os.Rename(tmp, m.filePath); err != nil {
		m.mu.Unlock()
		return AppConfig{}, err
	}
	m.cfg = next
	listeners := append([]func(AppConfig){}, m.onChange...)
	m.mu.Unlock()

	for _, cb := range listeners {
		cb(next)
	}
	return next, nil
}

func (m *Manager) OnChange(cb func(AppConfig)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onChange = append(m.onChange, cb)
}

// EffectiveController resolves the active controller address and secret using
// auto-discovery (when enabled) with manual overrides as fallback.
func (m *Manager) EffectiveController() (addr string, secret string, disc DiscoveryResult) {
	cfg := m.Get()
	disc = DiscoverFlClash()
	if cfg.AutoDiscover && disc.Ready {
		return disc.ControllerAddr, disc.Secret, disc
	}
	addr = strings.TrimSpace(cfg.ControllerAddr)
	if addr == "" && disc.ControllerAddr != "" {
		addr = disc.ControllerAddr
	}
	if addr == "" {
		addr = "127.0.0.1:9090"
	}
	secret = strings.TrimSpace(cfg.ControllerSecret)
	if secret == "" && disc.Secret != "" {
		secret = disc.Secret
	}
	return addr, secret, disc
}
