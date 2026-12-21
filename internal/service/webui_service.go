package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/wangyuyan666/Miko/internal/config"
)

const (
	darwinWebUILabel = "com.miko.webui"
	linuxWebUIName   = "miko-webui"
	windowsWebUITask = "MikoWebUI"
)

// GetWebUIStatus inspects whether the miko Web UI background service is installed and running.
func GetWebUIStatus(dataDir string) Status {
	logPath := filepath.Join(config.ExpandPath(dataDir), "miko-web.log")
	switch runtime.GOOS {
	case "darwin":
		home, _ := os.UserHomeDir()
		plist := filepath.Join(home, "Library", "LaunchAgents", darwinWebUILabel+".plist")
		if !fileExists(plist) {
			return Status{Installed: false, Mode: "none", LogPath: logPath}
		}
		target := fmt.Sprintf("gui/%d/%s", os.Getuid(), darwinWebUILabel)
		out, err := exec.Command("launchctl", "print", target).CombinedOutput()
		running := err == nil && strings.Contains(string(out), "state = running")
		detail := "stopped"
		if running {
			detail = "running"
		} else if err == nil {
			detail = "loaded (not running)"
		}
		return Status{
			Installed: true,
			Running:   running,
			Mode:      "LaunchAgent",
			UnitPath:  plist,
			LogPath:   logPath,
			Detail:    detail,
		}
	case "linux":
		unitPath := "/etc/systemd/system/" + linuxWebUIName + ".service"
		if !fileExists(unitPath) {
			return Status{Installed: false, Mode: "none", LogPath: logPath}
		}
		out, err := exec.Command("systemctl", "is-active", linuxWebUIName).CombinedOutput()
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
		vbsPath := filepath.Join(config.ExpandPath(dataDir), "run-miko-web.vbs")
		if !windowsTaskExists(windowsWebUITask) && !fileExists(vbsPath) {
			return Status{Installed: false, Mode: "none", LogPath: logPath}
		}
		running := windowsTaskRunning(windowsWebUITask)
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

// InstallWebUIService registers and starts `miko serve` as a background auto-start service.
func InstallWebUIService(dataDir, listenAddr string) (Status, error) {
	execPath, err := os.Executable()
	if err != nil {
		return Status{}, fmt.Errorf("locate miko executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		execPath = resolved
	}
	dataDir = config.ExpandPath(dataDir)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return Status{}, err
	}
	logPath := filepath.Join(dataDir, "miko-web.log")

	switch runtime.GOOS {
	case "darwin":
		home, _ := os.UserHomeDir()
		plistPath := filepath.Join(home, "Library", "LaunchAgents", darwinWebUILabel+".plist")
		if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
			return Status{}, err
		}
		plist := renderDarwinWebUIPlist(execPath, dataDir, listenAddr, logPath)
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		_ = runCmd(false, "launchctl", "bootout", domain+"/"+darwinWebUILabel)
		if err := os.WriteFile(plistPath, []byte(plist), 0o644); err != nil {
			return Status{}, err
		}
		if err := runCmd(false, "launchctl", "bootstrap", domain, plistPath); err != nil {
			if err2 := runCmd(false, "launchctl", "load", "-w", plistPath); err2 != nil {
				return Status{}, fmt.Errorf("load Web UI LaunchAgent: %w", err)
			}
		}
		_ = runCmd(false, "launchctl", "kickstart", "-k", domain+"/"+darwinWebUILabel)
		return GetWebUIStatus(dataDir), nil

	case "linux":
		unitPath := "/etc/systemd/system/" + linuxWebUIName + ".service"
		unit := renderLinuxWebUIUnit(execPath, dataDir, listenAddr)
		tmpFile, err := os.CreateTemp("", "miko-webui-unit-*")
		if err != nil {
			return Status{}, err
		}
		tmpPath := tmpFile.Name()
		defer os.Remove(tmpPath)
		_, _ = tmpFile.WriteString(unit)
		_ = tmpFile.Close()

		needSudo := os.Geteuid() != 0
		if err := installFileWithSudoFallback(tmpPath, unitPath, 0o644); err != nil {
			return Status{}, err
		}
		if err := runCmd(needSudo, "systemctl", "daemon-reload"); err != nil {
			return Status{}, err
		}
		if err := runCmd(needSudo, "systemctl", "enable", "--now", linuxWebUIName); err != nil {
			return Status{}, err
		}
		return GetWebUIStatus(dataDir), nil

	case "windows":
		vbsPath := filepath.Join(dataDir, "run-miko-web.vbs")
		vbs := renderWindowsHiddenVBS(fmt.Sprintf(`"%s" --home "%s" serve --addr "%s"`, execPath, dataDir, listenAddr), logPath)
		if err := os.WriteFile(vbsPath, []byte(vbs), 0o644); err != nil {
			return Status{}, err
		}
		tr := fmt.Sprintf(`wscript.exe "%s"`, vbsPath)
		if err := runCmd(false, "schtasks", "/Create", "/F", "/TN", windowsWebUITask, "/SC", "ONLOGON", "/TR", tr); err != nil {
			return Status{}, fmt.Errorf("register Web UI scheduled task: %w", err)
		}
		stopWindowsWebUIProcess()
		_ = runCmd(false, "schtasks", "/Run", "/TN", windowsWebUITask)
		return GetWebUIStatus(dataDir), nil

	default:
		return Status{}, fmt.Errorf("background Web UI service is not supported on %s", runtime.GOOS)
	}
}

// RestartWebUIService restarts the already-installed background Web UI service.
func RestartWebUIService(dataDir, listenAddr string) (Status, error) {
	st := GetWebUIStatus(dataDir)
	if !st.Installed {
		return Status{}, fmt.Errorf("background Web UI service is not installed (run `miko serve --daemon` first)")
	}
	switch st.Mode {
	case "LaunchAgent":
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		if err := runCmd(false, "launchctl", "kickstart", "-k", domain+"/"+darwinWebUILabel); err != nil {
			return InstallWebUIService(dataDir, listenAddr)
		}
		return GetWebUIStatus(dataDir), nil
	case "systemd":
		needSudo := os.Geteuid() != 0
		if err := runCmd(needSudo, "systemctl", "restart", linuxWebUIName); err != nil {
			return Status{}, err
		}
		return GetWebUIStatus(dataDir), nil
	case "TaskScheduler":
		_ = runCmd(false, "schtasks", "/End", "/TN", windowsWebUITask)
		stopWindowsWebUIProcess()
		if err := runCmd(false, "schtasks", "/Run", "/TN", windowsWebUITask); err != nil {
			return Status{}, err
		}
		return GetWebUIStatus(dataDir), nil
	default:
		return Status{}, fmt.Errorf("unsupported Web UI service mode %q", st.Mode)
	}
}

// UninstallWebUIService stops and removes the background Web UI service.
func UninstallWebUIService(dataDir string) error {
	st := GetWebUIStatus(dataDir)
	if !st.Installed {
		return nil
	}
	switch st.Mode {
	case "LaunchAgent":
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		_ = runCmd(false, "launchctl", "bootout", domain+"/"+darwinWebUILabel)
		return os.Remove(st.UnitPath)
	case "systemd":
		needSudo := os.Geteuid() != 0
		_ = runCmd(needSudo, "systemctl", "disable", "--now", linuxWebUIName)
		if err := runCmd(needSudo, "rm", "-f", st.UnitPath); err != nil {
			return err
		}
		return runCmd(needSudo, "systemctl", "daemon-reload")
	case "TaskScheduler":
		_ = runCmd(false, "schtasks", "/End", "/TN", windowsWebUITask)
		stopWindowsWebUIProcess()
		_ = runCmd(false, "schtasks", "/Delete", "/F", "/TN", windowsWebUITask)
		_ = os.Remove(st.UnitPath)
		return nil
	default:
		return nil
	}
}

// OpenInBrowser opens url in the default OS browser.
func OpenInBrowser(rawURL string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", rawURL).Start()
	case "linux":
		return exec.Command("xdg-open", rawURL).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL).Start()
	default:
		return fmt.Errorf("open browser not supported on %s (visit %s)", runtime.GOOS, rawURL)
	}
}

func windowsTaskRunning(taskName string) bool {
	out, err := exec.Command("schtasks", "/Query", "/TN", taskName, "/FO", "LIST").CombinedOutput()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), "running")
}

// stopWindowsWebUIProcess terminates background `miko.exe ... serve` processes without killing the current CLI process.
func stopWindowsWebUIProcess() {
	psCmd := fmt.Sprintf(
		`Get-CimInstance Win32_Process -Filter "Name='miko.exe'" | Where-Object { $_.ProcessId -ne %d -and $_.CommandLine -match '\bserve\b' -and $_.CommandLine -notmatch '--(restart|stop|daemon)' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }`,
		os.Getpid(),
	)
	_ = exec.Command("powershell", "-NoProfile", "-Command", psCmd).Run()
}

func renderDarwinWebUIPlist(mikoBin, dataDir, listenAddr, logPath string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>--home</string>
    <string>%s</string>
    <string>serve</string>
    <string>--addr</string>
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
`, darwinWebUILabel, mikoBin, dataDir, listenAddr, logPath, logPath)
}

func renderLinuxWebUIUnit(mikoBin, dataDir, listenAddr string) string {
	return fmt.Sprintf(`[Unit]
Description=Miko Web UI (managed by miko)
After=network-online.target

[Service]
Type=simple
ExecStart=%s --home %s serve --addr %s
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
`, mikoBin, dataDir, listenAddr)
}
