package config

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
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

// DiscoveryResult contains details read from FlClash's running preferences or config.yaml.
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
// FlClash hot-toggles external-controller in Flutter shared_preferences (patchClashConfig) without
// immediately rewriting config.yaml, so preferences are checked first and config.yaml serves as fallback.
func DiscoverFlClash() DiscoveryResult {
	var prefRes *DiscoveryResult
	if res, ok := discoverFromPreferences(); ok {
		if res.Ready {
			return res
		}
		prefRes = &res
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
		if prefRes != nil {
			return *prefRes
		}
		return cfgRes
	}

	if prefRes != nil {
		return *prefRes
	}
	return DiscoveryResult{
		Status:  DiscoveryConfigNotFound,
		Message: "未找到 FlClash 配置文件，请确认 FlClash 已运行或在设置中手动填写控制器地址。",
	}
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
	// Export live preferences via macOS defaults (captures cfprefsd memory cache immediately).
	plistPath := ""
	if cands := CandidateFlClashPrefsPaths(); len(cands) > 0 {
		plistPath = cands[0]
	}

	exportCmd := exec.Command("/usr/bin/defaults", "export", "com.follow.clash", "-")
	plistBytes, err := exportCmd.Output()
	if err == nil && len(plistBytes) > 0 {
		plutil := exec.Command("/usr/bin/plutil", "-convert", "json", "-o", "-", "-")
		plutil.Stdin = bytes.NewReader(plistBytes)
		if jsonBytes, err := plutil.Output(); err == nil {
			if res, ok := ParseSharedPreferencesJSON(jsonBytes, plistPath); ok {
				return res, true
			}
		}
	}

	// Fallback: convert plist file directly if present.
	if plistPath != "" {
		if _, err := os.Stat(plistPath); err == nil {
			plutil := exec.Command("/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath)
			if jsonBytes, err := plutil.Output(); err == nil {
				if res, ok := ParseSharedPreferencesJSON(jsonBytes, plistPath); ok {
					return res, true
				}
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

	var flutterCfg struct {
		PatchClashConfig flclashPatchConfig `json:"patchClashConfig"`
	}
	switch v := cfgRaw.(type) {
	case string:
		if err := json.Unmarshal([]byte(v), &flutterCfg); err != nil {
			return DiscoveryResult{}, false
		}
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return DiscoveryResult{}, false
		}
		if err := json.Unmarshal(b, &flutterCfg); err != nil {
			return DiscoveryResult{}, false
		}
	}

	return buildDiscoveryResult(
		sourcePath,
		flutterCfg.PatchClashConfig.ExternalController,
		flutterCfg.PatchClashConfig.Secret,
		flutterCfg.PatchClashConfig.FindProcessMode,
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
