package service

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wangyuyan666/Miko/internal/config"
)

const (
	darwinServiceLabel = "com.miko.mihomo"
	linuxServiceName   = "miko-mihomo"
	windowsTaskName    = "MikoMihomo"
	mihomoReleaseAPI   = "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest"
	zashboardZipURL    = "https://github.com/Zephyruso/zashboard/releases/latest/download/dist.zip"
)

// Status describes the installed system service state.
type Status struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Mode      string `json:"mode"` // "LaunchDaemon", "LaunchAgent", "systemd", "none"
	UnitPath  string `json:"unit_path,omitempty"`
	LogPath   string `json:"log_path,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// InstallOptions controls how the system service is registered.
type InstallOptions struct {
	Daemon bool // macOS: install as root LaunchDaemon (needed for TUN); ignored on Linux (always systemd)
}

// ResolveBinaryPath resolves where the mihomo binary lives (or should be installed).
func ResolveBinaryPath(configured string) string {
	configured = strings.TrimSpace(configured)
	if configured == "" || configured == "mihomo" || configured == "mihomo.exe" {
		binName := "mihomo"
		if runtime.GOOS == "windows" {
			binName = "mihomo.exe"
		}
		if p, err := exec.LookPath(binName); err == nil {
			return p
		}
		if runtime.GOOS == "windows" {
			return filepath.Join(config.DefaultDataDir(), "bin", "mihomo.exe")
		}
		return "/usr/local/bin/mihomo"
	}
	return config.ExpandPath(configured)
}

// InstallCore downloads the latest official Mihomo release binary for the current OS/arch.
func InstallCore(ctx context.Context, targetPath, proxyURL string) (string, string, error) {
	if strings.TrimSpace(targetPath) == "" || targetPath == "mihomo" || targetPath == "mihomo.exe" {
		if runtime.GOOS == "windows" {
			targetPath = filepath.Join(config.DefaultDataDir(), "bin", "mihomo.exe")
		} else {
			targetPath = "/usr/local/bin/mihomo"
		}
	} else {
		targetPath = config.ExpandPath(targetPath)
	}

	releaseData, err := fetchWithFallback(ctx, mihomoReleaseAPI, proxyURL)
	if err != nil {
		return "", "", fmt.Errorf("fetch mihomo release metadata: %w", err)
	}

	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(releaseData, &rel); err != nil {
		return "", "", fmt.Errorf("parse release metadata: %w", err)
	}

	assetName, downloadURL, err := selectMihomoAsset(rel.Assets, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", "", err
	}

	fmt.Printf("Downloading %s (%s)...\n", assetName, rel.TagName)
	archiveBytes, err := fetchWithFallback(ctx, downloadURL, proxyURL)
	if err != nil {
		return "", "", fmt.Errorf("download %s: %w", assetName, err)
	}

	tmpFile, err := os.CreateTemp("", "miko-mihomo-bin-*")
	if err != nil {
		return "", "", err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if strings.HasSuffix(assetName, ".zip") {
		binBytes, err := extractExeFromZip(archiveBytes)
		if err != nil {
			_ = tmpFile.Close()
			return "", "", fmt.Errorf("extract %s: %w", assetName, err)
		}
		if _, err := tmpFile.Write(binBytes); err != nil {
			_ = tmpFile.Close()
			return "", "", fmt.Errorf("write binary: %w", err)
		}
	} else {
		gzr, err := gzip.NewReader(bytes.NewReader(archiveBytes))
		if err != nil {
			_ = tmpFile.Close()
			return "", "", fmt.Errorf("decompress %s: %w", assetName, err)
		}
		_, copyErr := io.Copy(tmpFile, gzr)
		_ = gzr.Close()
		if copyErr != nil {
			_ = tmpFile.Close()
			return "", "", fmt.Errorf("extract binary: %w", copyErr)
		}
	}

	if err := tmpFile.Close(); err != nil {
		return "", "", err
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return "", "", err
	}

	if err := installFileWithSudoFallback(tmpPath, targetPath, 0o755); err != nil {
		return "", "", fmt.Errorf("install mihomo binary to %s: %w", targetPath, err)
	}
	return rel.TagName, targetPath, nil
}

// InstallWebUI downloads Zashboard dist.zip and extracts it into <workDir>/ui.
func InstallWebUI(ctx context.Context, workDir, proxyURL string) (string, error) {
	uiDir := filepath.Join(config.ExpandPath(workDir), "ui")
	fmt.Printf("Downloading Zashboard WebUI...\n")
	zipBytes, err := fetchWithFallback(ctx, zashboardZipURL, proxyURL)
	if err != nil {
		return "", fmt.Errorf("download zashboard: %w", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return "", fmt.Errorf("open zashboard zip: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "miko-zashboard-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	for _, f := range zr.File {
		relName := strings.TrimPrefix(f.Name, "dist/")
		relName = strings.TrimPrefix(relName, "./")
		if relName == "" || strings.HasPrefix(relName, "__MACOSX") {
			continue
		}
		cleanRel := filepath.Clean(relName)
		if strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) {
			continue
		}
		dest := filepath.Join(tmpDir, cleanRel)
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return "", err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return "", err
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = rc.Close()
			return "", err
		}
		_, copyErr := io.Copy(out, rc)
		_ = rc.Close()
		_ = out.Close()
		if copyErr != nil {
			return "", copyErr
		}
	}

	if err := os.Chmod(tmpDir, 0o755); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(uiDir), 0o755); err != nil {
		return "", err
	}
	if fileExists(uiDir) {
		_ = RemoveDirWithSudoFallback(uiDir)
	}
	if err := os.Rename(tmpDir, uiDir); err != nil {
		// Cross-device rename fallback
		if err := copyDir(tmpDir, uiDir); err != nil {
			return "", fmt.Errorf("install WebUI to %s: %w", uiDir, err)
		}
	}
	return uiDir, nil
}

// GetStatus inspects whether the mihomo system service is installed and running.
func GetStatus(cfg config.Settings) Status {
	logPath := filepath.Join(cfg.WorkDir, "mihomo.log")
	switch runtime.GOOS {
	case "darwin":
		daemonPlist := "/Library/LaunchDaemons/" + darwinServiceLabel + ".plist"
		home, _ := os.UserHomeDir()
		agentPlist := filepath.Join(home, "Library", "LaunchAgents", darwinServiceLabel+".plist")

		if fileExists(daemonPlist) {
			running, detail := darwinServiceRunning(true)
			return Status{
				Installed: true,
				Running:   running,
				Mode:      "LaunchDaemon",
				UnitPath:  daemonPlist,
				LogPath:   logPath,
				Detail:    detail,
			}
		}
		if fileExists(agentPlist) {
			running, detail := darwinServiceRunning(false)
			return Status{
				Installed: true,
				Running:   running,
				Mode:      "LaunchAgent",
				UnitPath:  agentPlist,
				LogPath:   logPath,
				Detail:    detail,
			}
		}
		return Status{Installed: false, Mode: "none", LogPath: logPath}

	case "linux":
		unitPath := "/etc/systemd/system/" + linuxServiceName + ".service"
		if !fileExists(unitPath) {
			return Status{Installed: false, Mode: "none", LogPath: logPath}
		}
		out, err := exec.Command("systemctl", "is-active", linuxServiceName).CombinedOutput()
		state := strings.TrimSpace(string(out))
		return Status{
			Installed: true,
			Running:   err == nil && state == "active",
			Mode:      "systemd",
			UnitPath:  unitPath,
			LogPath:   logPath,
			Detail:    state,
		}
	case "windows":
		vbsPath := filepath.Join(cfg.WorkDir, "run-mihomo.vbs")
		if !windowsTaskExists(windowsTaskName) && !fileExists(vbsPath) {
			return Status{Installed: false, Mode: "none", LogPath: logPath}
		}
		running := windowsProcessRunning("mihomo.exe")
		detail := "stopped"
		if running {
			detail = "running"
		}
		return Status{
			Installed: true,
			Running:   running,
			Mode:      "TaskScheduler",
			UnitPath:  vbsPath,
			LogPath:   logPath,
			Detail:    detail,
		}
	default:
		return Status{Installed: false, Mode: "unsupported", Detail: runtime.GOOS}
	}
}

// Install registers and starts the mihomo background service.
func Install(cfg config.Settings, opts InstallOptions) (Status, error) {
	binPath := ResolveBinaryPath(cfg.MihomoBinary)
	if !fileExists(binPath) {
		return Status{}, fmt.Errorf("mihomo binary not found at %s (install core first via `miko core install`)", binPath)
	}
	if err := os.MkdirAll(cfg.WorkDir, 0o755); err != nil {
		return Status{}, fmt.Errorf("create work_dir %s: %w", cfg.WorkDir, err)
	}
	logPath := filepath.Join(cfg.WorkDir, "mihomo.log")

	switch runtime.GOOS {
	case "darwin":
		plistContent := renderDarwinPlist(binPath, cfg.WorkDir, cfg.TargetConfig, logPath)
		tmpFile, err := os.CreateTemp("", "miko-plist-*")
		if err != nil {
			return Status{}, err
		}
		tmpPath := tmpFile.Name()
		defer os.Remove(tmpPath)
		if _, err := tmpFile.WriteString(plistContent); err != nil {
			_ = tmpFile.Close()
			return Status{}, err
		}
		_ = tmpFile.Close()

		if opts.Daemon {
			plistPath := "/Library/LaunchDaemons/" + darwinServiceLabel + ".plist"
			_ = runCmd(true, "launchctl", "bootout", "system/"+darwinServiceLabel)
			if err := installFileWithSudoFallback(tmpPath, plistPath, 0o644); err != nil {
				return Status{}, err
			}
			_ = runCmd(true, "chown", "root:wheel", plistPath)
			if err := runCmd(true, "launchctl", "bootstrap", "system", plistPath); err != nil {
				// Fallback to legacy load -w
				if err2 := runCmd(true, "launchctl", "load", "-w", plistPath); err2 != nil {
					return Status{}, fmt.Errorf("load LaunchDaemon: %w", err)
				}
			}
			_ = runCmd(true, "launchctl", "kickstart", "-k", "system/"+darwinServiceLabel)
		} else {
			home, _ := os.UserHomeDir()
			plistPath := filepath.Join(home, "Library", "LaunchAgents", darwinServiceLabel+".plist")
			if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
				return Status{}, err
			}
			domain := fmt.Sprintf("gui/%d", os.Getuid())
			_ = runCmd(false, "launchctl", "bootout", domain+"/"+darwinServiceLabel)
			if err := os.WriteFile(plistPath, []byte(plistContent), 0o644); err != nil {
				return Status{}, err
			}
			if err := runCmd(false, "launchctl", "bootstrap", domain, plistPath); err != nil {
				if err2 := runCmd(false, "launchctl", "load", "-w", plistPath); err2 != nil {
					return Status{}, fmt.Errorf("load LaunchAgent: %w", err)
				}
			}
			_ = runCmd(false, "launchctl", "kickstart", "-k", domain+"/"+darwinServiceLabel)
		}
		return GetStatus(cfg), nil

	case "linux":
		unitContent := renderSystemdUnit(binPath, cfg.WorkDir, cfg.TargetConfig)
		unitPath := "/etc/systemd/system/" + linuxServiceName + ".service"
		tmpFile, err := os.CreateTemp("", "miko-unit-*")
		if err != nil {
			return Status{}, err
		}
		tmpPath := tmpFile.Name()
		defer os.Remove(tmpPath)
		if _, err := tmpFile.WriteString(unitContent); err != nil {
			_ = tmpFile.Close()
			return Status{}, err
		}
		_ = tmpFile.Close()

		needSudo := os.Geteuid() != 0
		if err := installFileWithSudoFallback(tmpPath, unitPath, 0o644); err != nil {
			return Status{}, err
		}
		if err := runCmd(needSudo, "systemctl", "daemon-reload"); err != nil {
			return Status{}, err
		}
		if err := runCmd(needSudo, "systemctl", "enable", "--now", linuxServiceName); err != nil {
			return Status{}, err
		}
		return GetStatus(cfg), nil

	case "windows":
		vbsPath := filepath.Join(cfg.WorkDir, "run-mihomo.vbs")
		vbs := renderWindowsHiddenVBS(fmt.Sprintf(`"%s" -d "%s" -f "%s"`, binPath, cfg.WorkDir, cfg.TargetConfig), logPath)
		if err := os.WriteFile(vbsPath, []byte(vbs), 0o644); err != nil {
			return Status{}, err
		}
		tr := fmt.Sprintf(`wscript.exe "%s"`, vbsPath)
		if err := runCmd(false, "schtasks", "/Create", "/F", "/TN", windowsTaskName, "/SC", "ONLOGON", "/RL", "HIGHEST", "/TR", tr); err != nil {
			// Fallback without /RL HIGHEST if current user is not elevated.
			if err2 := runCmd(false, "schtasks", "/Create", "/F", "/TN", windowsTaskName, "/SC", "ONLOGON", "/TR", tr); err2 != nil {
				return Status{}, fmt.Errorf("register scheduled task: %w", err)
			}
		}
		_ = runCmd(false, "taskkill", "/F", "/IM", "mihomo.exe")
		if err := runCmd(false, "schtasks", "/Run", "/TN", windowsTaskName); err != nil {
			_ = exec.Command("wscript.exe", vbsPath).Start()
		}
		return GetStatus(cfg), nil

	default:
		return Status{}, fmt.Errorf("service installation is not supported on %s", runtime.GOOS)
	}
}

// Start starts the installed mihomo service.
func Start(cfg config.Settings) error {
	st := GetStatus(cfg)
	if !st.Installed {
		return errors.New("mihomo service is not installed (run `miko service install` first)")
	}
	switch st.Mode {
	case "LaunchDaemon":
		if err := runCmd(true, "launchctl", "bootstrap", "system", st.UnitPath); err != nil {
			return runCmd(true, "launchctl", "kickstart", "-k", "system/"+darwinServiceLabel)
		}
		return nil
	case "LaunchAgent":
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		if err := runCmd(false, "launchctl", "bootstrap", domain, st.UnitPath); err != nil {
			return runCmd(false, "launchctl", "kickstart", "-k", domain+"/"+darwinServiceLabel)
		}
		return nil
	case "systemd":
		return runCmd(os.Geteuid() != 0, "systemctl", "start", linuxServiceName)
	case "TaskScheduler":
		if err := runCmd(false, "schtasks", "/Run", "/TN", windowsTaskName); err != nil {
			return exec.Command("wscript.exe", st.UnitPath).Start()
		}
		return nil
	default:
		return fmt.Errorf("unsupported service mode %q", st.Mode)
	}
}

// Stop stops the installed mihomo service.
func Stop(cfg config.Settings) error {
	st := GetStatus(cfg)
	if !st.Installed {
		return errors.New("mihomo service is not installed")
	}
	switch st.Mode {
	case "LaunchDaemon":
		if err := runCmd(true, "launchctl", "bootout", "system/"+darwinServiceLabel); err != nil {
			return runCmd(true, "launchctl", "unload", st.UnitPath)
		}
		return nil
	case "LaunchAgent":
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		if err := runCmd(false, "launchctl", "bootout", domain+"/"+darwinServiceLabel); err != nil {
			return runCmd(false, "launchctl", "unload", st.UnitPath)
		}
		return nil
	case "systemd":
		return runCmd(os.Geteuid() != 0, "systemctl", "stop", linuxServiceName)
	case "TaskScheduler":
		_ = runCmd(false, "schtasks", "/End", "/TN", windowsTaskName)
		_ = runCmd(false, "taskkill", "/F", "/IM", "mihomo.exe")
		return nil
	default:
		return fmt.Errorf("unsupported service mode %q", st.Mode)
	}
}

// Restart restarts the installed mihomo service.
func Restart(cfg config.Settings) error {
	st := GetStatus(cfg)
	if !st.Installed {
		return errors.New("mihomo service is not installed (run `miko service install` first)")
	}
	switch st.Mode {
	case "LaunchDaemon":
		if err := runCmd(true, "launchctl", "kickstart", "-k", "system/"+darwinServiceLabel); err != nil {
			_ = Stop(cfg)
			return Start(cfg)
		}
		return nil
	case "LaunchAgent":
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		if err := runCmd(false, "launchctl", "kickstart", "-k", domain+"/"+darwinServiceLabel); err != nil {
			_ = Stop(cfg)
			return Start(cfg)
		}
		return nil
	case "systemd":
		return runCmd(os.Geteuid() != 0, "systemctl", "restart", linuxServiceName)
	case "TaskScheduler":
		_ = Stop(cfg)
		return Start(cfg)
	default:
		return fmt.Errorf("unsupported service mode %q", st.Mode)
	}
}

// Uninstall stops and removes the registered mihomo service unit.
func Uninstall(cfg config.Settings) error {
	st := GetStatus(cfg)
	if !st.Installed {
		return errors.New("mihomo service is not installed")
	}
	_ = Stop(cfg)
	switch st.Mode {
	case "LaunchDaemon":
		return runCmd(true, "rm", "-f", st.UnitPath)
	case "LaunchAgent":
		return os.Remove(st.UnitPath)
	case "systemd":
		needSudo := os.Geteuid() != 0
		_ = runCmd(needSudo, "systemctl", "disable", linuxServiceName)
		if err := runCmd(needSudo, "rm", "-f", st.UnitPath); err != nil {
			return err
		}
		return runCmd(needSudo, "systemctl", "daemon-reload")
	case "TaskScheduler":
		_ = runCmd(false, "schtasks", "/Delete", "/F", "/TN", windowsTaskName)
		_ = os.Remove(st.UnitPath)
		return nil
	default:
		return fmt.Errorf("unsupported service mode %q", st.Mode)
	}
}

// TailLogs returns the last N lines of the mihomo service log (reading at most the trailing 64 KiB).
func TailLogs(cfg config.Settings, lines int) (string, error) {
	if lines <= 0 {
		lines = 40
	}
	if runtime.GOOS == "linux" {
		out, err := exec.Command("journalctl", "-u", linuxServiceName, "-n", fmt.Sprintf("%d", lines), "--no-pager").CombinedOutput()
		if err == nil {
			return string(out), nil
		}
	}
	logPath := filepath.Join(cfg.WorkDir, "mihomo.log")
	data, truncated, err := readTailFile(logPath, 64<<10)
	if err != nil {
		return "", fmt.Errorf("read log %s: %w", logPath, err)
	}
	text := string(data)
	if truncated {
		if idx := strings.IndexByte(text, '\n'); idx >= 0 {
			text = text[idx+1:]
		}
	}
	all := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n") + "\n", nil
}

func readTailFile(path string, maxBytes int64) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	size := info.Size()
	if size == 0 {
		return nil, false, nil
	}
	truncated := false
	if size > maxBytes {
		if _, err := f.Seek(size-maxBytes, io.SeekStart); err != nil {
			return nil, false, err
		}
		truncated = true
	}
	data, err := io.ReadAll(f)
	return data, truncated, err
}

func darwinServiceRunning(daemon bool) (bool, string) {
	target := fmt.Sprintf("gui/%d/%s", os.Getuid(), darwinServiceLabel)
	if daemon {
		target = "system/" + darwinServiceLabel
	}
	out, err := exec.Command("launchctl", "print", target).CombinedOutput()
	if err != nil {
		return false, "stopped"
	}
	text := string(out)
	if strings.Contains(text, "state = running") {
		return true, "running"
	}
	return false, "loaded (not running)"
}

func renderDarwinPlist(binary, workDir, configPath, logPath string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>-d</string>
    <string>%s</string>
    <string>-f</string>
    <string>%s</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>%s</string>
  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, darwinServiceLabel, binary, workDir, configPath, logPath, logPath)
}

func renderSystemdUnit(binary, workDir, configPath string) string {
	return fmt.Sprintf(`[Unit]
Description=Mihomo Core (managed by miko)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s -d %s -f %s
Restart=on-failure
RestartSec=3
LimitNOFILE=1048576

[Install]
WantedBy=multi-user.target
`, binary, workDir, configPath)
}

func selectMihomoAsset(assets []struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}, goos, goarch string) (string, string, error) {
	prefix := fmt.Sprintf("mihomo-%s-%s-", goos, goarch)
	ext := ".gz"
	if goos == "windows" {
		ext = ".zip"
	}
	// Prefer compatible / v1 builds on amd64, avoid go120/go122 legacy variants.
	var candidates []struct{ name, url string }
	for _, a := range assets {
		if !strings.HasPrefix(a.Name, prefix) || !strings.HasSuffix(a.Name, ext) {
			continue
		}
		if strings.Contains(a.Name, "go120") || strings.Contains(a.Name, "go122") || strings.Contains(a.Name, "go123") {
			continue
		}
		candidates = append(candidates, struct{ name, url string }{a.Name, a.BrowserDownloadURL})
	}
	if len(candidates) == 0 {
		return "", "", fmt.Errorf("no mihomo release asset found for %s/%s", goos, goarch)
	}
	for _, c := range candidates {
		if strings.Contains(c.name, "-compatible-") || !strings.Contains(c.name, "-v3-") {
			return c.name, c.url, nil
		}
	}
	return candidates[0].name, candidates[0].url, nil
}

func extractExeFromZip(data []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if strings.HasSuffix(strings.ToLower(f.Name), ".exe") {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(io.LimitReader(rc, 100<<20))
		}
	}
	return nil, errors.New("no .exe binary found in zip archive")
}

func renderWindowsHiddenVBS(command, logPath string) string {
	// Wrap cmd.exe /C so stdout/stderr go to logPath with window style 0 (hidden).
	escapedCmd := strings.ReplaceAll(command, `"`, `""`)
	escapedLog := strings.ReplaceAll(logPath, `"`, `""`)
	return fmt.Sprintf("Set WshShell = CreateObject(\"WScript.Shell\")\r\nWshShell.Run \"cmd.exe /c %s > \"\"%s\"\" 2>&1\", 0, False\r\n", escapedCmd, escapedLog)
}

func windowsTaskExists(taskName string) bool {
	return exec.Command("schtasks", "/Query", "/TN", taskName).Run() == nil
}

func windowsProcessRunning(imageName string) bool {
	out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq "+imageName).CombinedOutput()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), strings.ToLower(imageName))
}

func fetchWithFallback(ctx context.Context, rawURL, proxyURL string) ([]byte, error) {
	do := func(useProxy string) ([]byte, error) {
		tr := &http.Transport{Proxy: nil}
		if useProxy != "" {
			u, err := url.Parse(useProxy)
			if err != nil {
				return nil, err
			}
			tr.Proxy = http.ProxyURL(u)
		}
		client := &http.Client{Transport: tr, Timeout: 60 * time.Second}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "miko")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 100<<20))
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return body, nil
	}
	if strings.TrimSpace(proxyURL) != "" {
		if data, err := do(proxyURL); err == nil {
			return data, nil
		}
	}
	return do("")
}

func installFileWithSudoFallback(src, dst string, mode os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err == nil {
		if data, err := os.ReadFile(src); err == nil {
			if runtime.GOOS == "windows" {
				// Windows cannot overwrite a running executable directly; rename old binary first.
				oldPath := dst + ".old"
				_ = os.Remove(oldPath)
				if fileExists(dst) {
					_ = os.Rename(dst, oldPath)
				}
			}
			if err := os.WriteFile(dst, data, mode); err == nil {
				return nil
			}
		}
	}
	if runtime.GOOS == "windows" {
		return fmt.Errorf("permission denied writing %s (try running terminal as Administrator)", dst)
	}
	fmt.Printf("Elevated permission required to write %s (running sudo)...\n", dst)
	if err := runCmd(true, "mkdir", "-p", dir); err != nil {
		return err
	}
	return runCmd(true, "install", "-m", fmt.Sprintf("%o", mode), src, dst)
}

func runCmd(useSudo bool, name string, args ...string) error {
	var cmd *exec.Cmd
	if useSudo {
		all := append([]string{name}, args...)
		cmd = exec.Command("sudo", all...)
	} else {
		cmd = exec.Command(name, args...)
	}
	cmd.Stdin = os.Stdin
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%s: %s", name, msg)
		}
		return err
	}
	return nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode())
	})
}
