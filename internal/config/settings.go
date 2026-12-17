package config

import (
	"os"
	"path/filepath"
	"strings"
)

// Settings holds miko's runtime configuration.
type Settings struct {
	MihomoBinary    string `json:"mihomo_binary"`
	WorkDir         string `json:"work_dir"`
	TargetConfig    string `json:"target_config"`
	APIURL          string `json:"api_url"`
	Secret          string `json:"secret"`
	WebUIURL        string `json:"webui_url"`
	ListenAddr      string `json:"listen_addr"`
	ProxyURL        string `json:"proxy_url"`
	UserAgent       string `json:"user_agent"`
	MaxBackups      int    `json:"max_backups"`
	ValidateOnApply bool   `json:"validate_on_apply"`
	ReloadOnApply   bool   `json:"reload_on_apply"`
}

// DefaultDataDir returns the directory where miko stores profiles, backups, and settings.
func DefaultDataDir() string {
	if env := strings.TrimSpace(os.Getenv("MIKO_HOME")); env != "" {
		return ExpandPath(env)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".miko"
	}
	return filepath.Join(home, ".config", "miko")
}

// DefaultSettings returns sensible defaults for a local mihomo bare-core setup.
func DefaultSettings() Settings {
	home, _ := os.UserHomeDir()
	workDir := filepath.Join(home, ".config", "mihomo")
	return Settings{
		MihomoBinary:    "mihomo",
		WorkDir:         workDir,
		TargetConfig:    filepath.Join(workDir, "config.yaml"),
		APIURL:          "http://127.0.0.1:9090",
		Secret:          "",
		WebUIURL:        "http://127.0.0.1:9090/ui",
		ListenAddr:      "127.0.0.1:9099",
		ProxyURL:        "",
		UserAgent:       "clash.meta",
		MaxBackups:      10,
		ValidateOnApply: true,
		ReloadOnApply:   true,
	}
}

// Normalize fills in zero-value defaults and expands ~ paths.
func (s *Settings) Normalize() {
	def := DefaultSettings()
	if strings.TrimSpace(s.MihomoBinary) == "" {
		s.MihomoBinary = def.MihomoBinary
	}
	if strings.TrimSpace(s.WorkDir) == "" {
		s.WorkDir = def.WorkDir
	}
	if strings.TrimSpace(s.TargetConfig) == "" {
		s.TargetConfig = filepath.Join(s.WorkDir, "config.yaml")
	}
	if strings.TrimSpace(s.APIURL) == "" {
		s.APIURL = def.APIURL
	}
	s.APIURL = strings.TrimRight(strings.TrimSpace(s.APIURL), "/")
	if strings.TrimSpace(s.WebUIURL) == "" {
		s.WebUIURL = s.APIURL + "/ui"
	}
	if strings.TrimSpace(s.ListenAddr) == "" {
		s.ListenAddr = def.ListenAddr
	}
	if strings.TrimSpace(s.UserAgent) == "" {
		s.UserAgent = def.UserAgent
	}
	if s.MaxBackups <= 0 {
		s.MaxBackups = def.MaxBackups
	}
	s.WorkDir = ExpandPath(s.WorkDir)
	s.TargetConfig = ExpandPath(s.TargetConfig)
	if strings.HasPrefix(s.MihomoBinary, "~") {
		s.MihomoBinary = ExpandPath(s.MihomoBinary)
	}
}

// ExpandPath expands leading ~/ to the user's home directory.
func ExpandPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return p
	}
	if p == "~" {
		home, err := os.UserHomeDir()
		if err == nil {
			return home
		}
		return p
	}
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
