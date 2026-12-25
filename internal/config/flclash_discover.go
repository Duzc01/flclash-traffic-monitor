package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

// DiscoveryStatus describes the state of local FlClash controller detection.
type DiscoveryStatus string

const (
	DiscoveryReady            DiscoveryStatus = "ready"
	DiscoveryDisabled         DiscoveryStatus = "controller_disabled"
	DiscoveryMissingSecret    DiscoveryStatus = "missing_secret"
	DiscoveryConfigNotFound   DiscoveryStatus = "config_not_found"
	DiscoveryConfigParseError DiscoveryStatus = "parse_error"
)

// DiscoveryResult contains details read from FlClash's running config.yaml.
type DiscoveryResult struct {
	Status          DiscoveryStatus `json:"status"`
	Ready           bool            `json:"ready"`
	ConfigPath      string          `json:"config_path"`
	ControllerAddr  string          `json:"controller_addr"`
	Secret          string          `json:"-"`
	HasSecret       bool            `json:"has_secret"`
	FindProcessMode string          `json:"find_process_mode"`
	Message         string          `json:"message"`
}

type flclashYAML struct {
	ExternalController string `yaml:"external-controller"`
	Secret             string `yaml:"secret"`
	FindProcessMode    string `yaml:"find-process-mode"`
}

// CandidateFlClashConfigPaths returns known FlClash config.yaml locations for the current OS.
func CandidateFlClashConfigPaths() []string {
	var paths []string
	if env := strings.TrimSpace(os.Getenv("FLCLASH_CONFIG_PATH")); env != "" {
		paths = append(paths, env)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return paths
	}
	switch runtime.GOOS {
	case "darwin":
		paths = append(paths,
			filepath.Join(home, "Library", "Application Support", "com.follow.clash", "config.yaml"),
		)
	case "windows":
		appData := os.Getenv("APPDATA")
		localAppData := os.Getenv("LOCALAPPDATA")
		if appData != "" {
			paths = append(paths,
				filepath.Join(appData, "com.follow", "clash", "config.yaml"),
				filepath.Join(appData, "com.follow.clash", "config.yaml"),
				filepath.Join(appData, "FlClash", "config.yaml"),
			)
		}
		if localAppData != "" {
			paths = append(paths,
				filepath.Join(localAppData, "com.follow", "clash", "config.yaml"),
				filepath.Join(localAppData, "com.follow.clash", "config.yaml"),
			)
		}
		paths = append(paths,
			filepath.Join(home, "AppData", "Roaming", "com.follow", "clash", "config.yaml"),
		)
	default:
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			paths = append(paths, filepath.Join(xdg, "com.follow.clash", "config.yaml"))
		}
		paths = append(paths,
			filepath.Join(home, ".local", "share", "com.follow.clash", "config.yaml"),
			filepath.Join(home, ".config", "FlClash", "config.yaml"),
		)
	}
	return paths
}

// DiscoverFlClash locates and parses FlClash's active config.yaml without modifying it.
func DiscoverFlClash() DiscoveryResult {
	for _, p := range CandidateFlClashConfigPaths() {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		return ParseFlClashConfigFile(p)
	}
	return DiscoveryResult{
		Status:  DiscoveryConfigNotFound,
		Message: "未找到 FlClash 配置文件，请确认 FlClash 已运行或在设置中手动填写控制器地址。",
	}
}

// ParseFlClashConfigFile parses an explicit FlClash config.yaml path.
func ParseFlClashConfigFile(path string) DiscoveryResult {
	raw, err := os.ReadFile(path)
	if err != nil {
		return DiscoveryResult{
			Status:     DiscoveryConfigParseError,
			ConfigPath: path,
			Message:    "无法读取 FlClash 配置文件: " + err.Error(),
		}
	}
	var parsed flclashYAML
	if err := yaml.Unmarshal(raw, &parsed); err != nil {
		return DiscoveryResult{
			Status:     DiscoveryConfigParseError,
			ConfigPath: path,
			Message:    "解析 FlClash 配置失败: " + err.Error(),
		}
	}

	addr := normalizeControllerAddr(parsed.ExternalController)
	secret := strings.TrimSpace(parsed.Secret)
	res := DiscoveryResult{
		ConfigPath:      path,
		ControllerAddr:  addr,
		Secret:          secret,
		HasSecret:       secret != "",
		FindProcessMode: strings.TrimSpace(parsed.FindProcessMode),
	}

	if addr == "" {
		res.Status = DiscoveryDisabled
		res.Message = "FlClash 尚未开启外部控制器。请在 FlClash「设置 → 通用」中打开「外部控制器」开关。"
		return res
	}
	if secret == "" {
		res.Status = DiscoveryMissingSecret
		res.Message = "FlClash 外部控制器密钥为空，请在 FlClash「设置 → 通用 → 外部控制器密钥」中填写任意密钥。"
		return res
	}
	res.Status = DiscoveryReady
	res.Ready = true
	res.Message = "已自动读取 FlClash 外部控制器配置 (" + addr + ")"
	return res
}

func normalizeControllerAddr(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "ws://")
	s = strings.TrimPrefix(s, "wss://")
	s = strings.TrimRight(s, "/")
	if strings.HasPrefix(s, ":") {
		s = "127.0.0.1" + s
	}
	if strings.HasPrefix(s, "0.0.0.0:") {
		s = "127.0.0.1:" + strings.TrimPrefix(s, "0.0.0.0:")
	}
	return s
}
