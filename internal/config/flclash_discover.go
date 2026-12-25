package config

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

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

// DiscoveryResult contains details read from FlClash's running preferences, config.yaml, or live probe.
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

type flclashPatchConfig struct {
	ExternalController string `json:"external-controller"`
	Secret             string `json:"secret"`
	FindProcessMode    string `json:"find-process-mode"`
}

// probeControllerFunc is replaceable in tests.
var probeControllerFunc = probeControllerHTTP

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
			filepath.Join(home, "Library", "Containers", "com.follow.clash", "Data", "Library", "Application Support", "com.follow.clash", "config.yaml"),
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

// CandidateFlClashPrefsPaths returns known FlClash shared_preferences locations.
func CandidateFlClashPrefsPaths() []string {
	var paths []string
	home, err := os.UserHomeDir()
	if err != nil {
		return paths
	}
	switch runtime.GOOS {
	case "darwin":
		paths = append(paths,
			filepath.Join(home, "Library", "Preferences", "com.follow.clash.plist"),
			filepath.Join(home, "Library", "Containers", "com.follow.clash", "Data", "Library", "Preferences", "com.follow.clash.plist"),
		)
	case "windows":
		appData := os.Getenv("APPDATA")
		localAppData := os.Getenv("LOCALAPPDATA")
		if appData != "" {
			paths = append(paths,
				filepath.Join(appData, "com.follow", "clash", "shared_preferences.json"),
				filepath.Join(appData, "com.follow.clash", "shared_preferences.json"),
			)
		}
		if localAppData != "" {
			paths = append(paths,
				filepath.Join(localAppData, "com.follow", "clash", "shared_preferences.json"),
			)
		}
		paths = append(paths,
			filepath.Join(home, "AppData", "Roaming", "com.follow", "clash", "shared_preferences.json"),
		)
	default:
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			paths = append(paths, filepath.Join(xdg, "com.follow.clash", "shared_preferences.json"))
		}
		paths = append(paths,
			filepath.Join(home, ".local", "share", "com.follow.clash", "shared_preferences.json"),
		)
	}
	return paths
}

// DiscoverFlClash locates and parses FlClash's active controller configuration without modifying it.
// Order:
//  1. Live Flutter shared_preferences (FlClash hot-writes external-controller & secret here).
//  2. FlClash config.yaml.
//  3. Live HTTP probe on detected addr (or default 127.0.0.1:9090) so secret-free older FlClash
//     versions connect immediately and auth-required controllers give an accurate diagnostic.
func DiscoverFlClash() DiscoveryResult {
	var best *DiscoveryResult

	if res, ok := discoverFromPreferences(); ok {
		if res.Ready {
			return res
		}
		best = &res
	}

	for _, p := range CandidateFlClashConfigPaths() {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		cfgRes := ParseFlClashConfigFile(p)
		if cfgRes.Ready {
			return cfgRes
		}
		if best == nil || (best.ControllerAddr == "" && cfgRes.ControllerAddr != "") {
			cp := cfgRes
			best = &cp
		}
	}

	// Probe live controller endpoint (handles secret-free FlClash 0.8.x or unparsed plist layouts).
	probeAddr := "127.0.0.1:9090"
	if best != nil && best.ControllerAddr != "" {
		probeAddr = best.ControllerAddr
	}
	statusCode := probeControllerFunc(probeAddr)
	if statusCode == http.StatusOK {
		cfgPath := ""
		findProc := ""
		if best != nil {
			cfgPath = best.ConfigPath
			findProc = best.FindProcessMode
		}
		return DiscoveryResult{
			Status:          DiscoveryReady,
			Ready:           true,
			ConfigPath:      cfgPath,
			ControllerAddr:  probeAddr,
			Secret:          "",
			HasSecret:       false,
			FindProcessMode: findProc,
			Message:         "已检测到本机免密外部控制器 (" + probeAddr + ")",
		}
	}
	if statusCode == http.StatusUnauthorized {
		cfgPath := ""
		findProc := ""
		if best != nil {
			cfgPath = best.ConfigPath
			findProc = best.FindProcessMode
		}
		return DiscoveryResult{
			Status:          DiscoveryMissingSecret,
			Ready:           false,
			ConfigPath:      cfgPath,
			ControllerAddr:  probeAddr,
			HasSecret:       false,
			FindProcessMode: findProc,
			Message:         "已检测到外部控制器正在运行 (" + probeAddr + ")，但未能自动读取密钥。请在「设置」中手动粘贴 FlClash 的外部控制器密钥。",
		}
	}

	if best != nil {
		return *best
	}
	return DiscoveryResult{
		Status:  DiscoveryConfigNotFound,
		Message: "未找到 FlClash 配置文件，请确认 FlClash 已运行并在「设置 → 通用」打开「外部控制器」开关。",
	}
}

func probeControllerHTTP(addr string) int {
	client := &http.Client{
		Timeout: 800 * time.Millisecond,
		Transport: &http.Transport{
			Proxy: nil,
		},
	}
	resp, err := client.Get("http://" + addr + "/version")
	if err != nil {
		return 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func discoverFromPreferences() (DiscoveryResult, bool) {
	if runtime.GOOS == "darwin" {
		if res, ok := discoverDarwinPreferences(); ok {
			return res, true
		}
	}
	for _, p := range CandidateFlClashPrefsPaths() {
		if strings.HasSuffix(p, ".plist") {
			continue
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if res, ok := ParseSharedPreferencesJSON(raw, p); ok {
			return res, true
		}
	}
	return DiscoveryResult{}, false
}

func discoverDarwinPreferences() (DiscoveryResult, bool) {
	cands := CandidateFlClashPrefsPaths()
	primaryPath := ""
	if len(cands) > 0 {
		primaryPath = cands[0]
	}

	// 1. Read only the `flutter.config` string key via `defaults read`.
	// This avoids `plutil -convert json` failing whenever macOS adds NSDate/NSData keys
	// (such as Sparkle update timestamps or window frame blobs) to the plist.
	for _, domain := range []string{"com.follow.clash"} {
		out, err := exec.Command("/usr/bin/defaults", "read", domain, "flutter.config").Output()
		if err == nil {
			trimmed := bytes.TrimSpace(out)
			if len(trimmed) > 0 {
				if res, ok := ParseFlutterConfigJSON(trimmed, primaryPath); ok {
					return res, true
				}
			}
		}
	}

	// 2. Fallback: extract `flutter.config` directly from plist files (handles sandboxed Containers).
	for _, plistPath := range cands {
		if _, err := os.Stat(plistPath); err != nil {
			continue
		}
		out, err := exec.Command("/usr/bin/plutil", "-extract", `flutter\.config`, "raw", "-o", "-", plistPath).Output()
		if err == nil {
			trimmed := bytes.TrimSpace(out)
			if len(trimmed) > 0 {
				if res, ok := ParseFlutterConfigJSON(trimmed, plistPath); ok {
					return res, true
				}
			}
		}
		// 3. Final fallback: convert full plist to JSON (works when no NSDate/NSData keys exist).
		if jsonBytes, err := exec.Command("/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath).Output(); err == nil {
			if res, ok := ParseSharedPreferencesJSON(jsonBytes, plistPath); ok {
				return res, true
			}
		}
	}
	return DiscoveryResult{}, false
}

// ParseSharedPreferencesJSON extracts patchClashConfig from Flutter's shared_preferences JSON.
func ParseSharedPreferencesJSON(raw []byte, sourcePath string) (DiscoveryResult, bool) {
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return DiscoveryResult{}, false
	}

	cfgRaw, ok := root["flutter.config"]
	if !ok {
		return DiscoveryResult{}, false
	}

	switch v := cfgRaw.(type) {
	case string:
		return ParseFlutterConfigJSON([]byte(v), sourcePath)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return DiscoveryResult{}, false
		}
		return ParseFlutterConfigJSON(b, sourcePath)
	}
}

// ParseFlutterConfigJSON extracts external-controller & secret from FlClash's `flutter.config` JSON string.
func ParseFlutterConfigJSON(raw []byte, sourcePath string) (DiscoveryResult, bool) {
	var flutterCfg struct {
		PatchClashConfig *flclashPatchConfig `json:"patchClashConfig"`
		ClashConfig      *flclashPatchConfig `json:"clashConfig"`
	}
	if err := json.Unmarshal(raw, &flutterCfg); err != nil {
		return DiscoveryResult{}, false
	}

	patch := flutterCfg.PatchClashConfig
	if patch == nil {
		patch = flutterCfg.ClashConfig
	}
	if patch == nil {
		return DiscoveryResult{}, false
	}

	return buildDiscoveryResult(
		sourcePath,
		patch.ExternalController,
		patch.Secret,
		patch.FindProcessMode,
	), true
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
	return buildDiscoveryResult(path, parsed.ExternalController, parsed.Secret, parsed.FindProcessMode)
}

func buildDiscoveryResult(sourcePath, rawAddr, rawSecret, findProcess string) DiscoveryResult {
	addr := normalizeControllerAddr(rawAddr)
	secret := strings.TrimSpace(rawSecret)
	res := DiscoveryResult{
		ConfigPath:      sourcePath,
		ControllerAddr:  addr,
		Secret:          secret,
		HasSecret:       secret != "",
		FindProcessMode: strings.TrimSpace(findProcess),
	}

	if addr == "" {
		res.Status = DiscoveryDisabled
		res.Message = "FlClash 尚未开启外部控制器。请在 FlClash「设置 → 通用」中打开「外部控制器」开关。"
		return res
	}
	if secret == "" {
		res.Status = DiscoveryMissingSecret
		res.Message = "已检测到外部控制器配置 (" + addr + ")，但密钥为空。如果新版 FlClash 需要密钥，请检查「外部控制器密钥」设置。"
		return res
	}
	res.Status = DiscoveryReady
	res.Ready = true
	res.Message = "已自动读取 FlClash 外部控制器配置 (" + addr + ")"
	return res
}

func normalizeControllerAddr(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "close") || strings.EqualFold(s, "false") {
		return ""
	}
	if strings.EqualFold(s, "open") || strings.EqualFold(s, "true") {
		return "127.0.0.1:9090"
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
