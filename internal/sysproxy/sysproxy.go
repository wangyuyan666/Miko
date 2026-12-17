package sysproxy

import (
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// Status represents the current OS system proxy state.
type Status struct {
	Supported bool   `json:"supported"`
	Enabled   bool   `json:"enabled"`
	Service   string `json:"service,omitempty"`
	Host      string `json:"host,omitempty"`
	Port      int    `json:"port,omitempty"`
}

var defaultBypassDomains = []string{
	"127.0.0.1",
	"localhost",
	"*.local",
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"100.64.0.0/10",
	"::1",
}

const windowsInternetSettingsKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// GetStatus returns the current system proxy state (macOS via networksetup, Windows via registry).
func GetStatus() Status {
	switch runtime.GOOS {
	case "darwin":
		return getDarwinStatus()
	case "windows":
		return getWindowsStatus()
	default:
		return Status{Supported: false}
	}
}

func getDarwinStatus() Status {
	svc, err := activeDarwinService()
	if err != nil {
		return Status{Supported: true, Enabled: false}
	}
	out, err := exec.Command("networksetup", "-getwebproxy", svc).CombinedOutput()
	if err != nil {
		return Status{Supported: true, Service: svc, Enabled: false}
	}
	st := Status{Supported: true, Service: svc}
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		v := strings.TrimSpace(parts[1])
		switch k {
		case "Enabled":
			st.Enabled = strings.EqualFold(v, "Yes")
		case "Server":
			st.Host = v
		case "Port":
			if p, err := strconv.Atoi(v); err == nil {
				st.Port = p
			}
		}
	}
	return st
}

func getWindowsStatus() Status {
	st := Status{Supported: true, Service: "Windows"}
	out, err := exec.Command("reg", "query", windowsInternetSettingsKey, "/v", "ProxyEnable").CombinedOutput()
	if err == nil {
		lower := strings.ToLower(string(out))
		st.Enabled = strings.Contains(lower, "0x1")
	}
	if srvOut, err := exec.Command("reg", "query", windowsInternetSettingsKey, "/v", "ProxyServer").CombinedOutput(); err == nil {
		for _, line := range strings.Split(string(srvOut), "\n") {
			if strings.Contains(line, "REG_SZ") {
				fields := strings.Fields(line)
				if len(fields) >= 3 {
					hp := fields[len(fields)-1]
					if idx := strings.LastIndex(hp, ":"); idx > 0 {
						st.Host = hp[:idx]
						if p, err := strconv.Atoi(hp[idx+1:]); err == nil {
							st.Port = p
						}
					}
				}
			}
		}
	}
	return st
}

// Enable turns on OS HTTP/HTTPS/SOCKS system proxy pointing to host:port.
func Enable(host string, port int) (Status, error) {
	if strings.TrimSpace(host) == "" {
		host = "127.0.0.1"
	}
	if port <= 0 {
		port = 7890
	}
	switch runtime.GOOS {
	case "darwin":
		return enableDarwin(host, port)
	case "windows":
		return enableWindows(host, port)
	default:
		return Status{Supported: false}, fmt.Errorf("system proxy toggle is supported on macOS and Windows only")
	}
}

func enableDarwin(host string, port int) (Status, error) {
	svc, err := activeDarwinService()
	if err != nil {
		return Status{Supported: true}, err
	}
	portStr := strconv.Itoa(port)
	cmds := [][]string{
		{"-setwebproxy", svc, host, portStr},
		{"-setsecurewebproxy", svc, host, portStr},
		{"-setsocksfirewallproxy", svc, host, portStr},
		{"-setwebproxystate", svc, "on"},
		{"-setsecurewebproxystate", svc, "on"},
		{"-setsocksfirewallproxystate", svc, "on"},
	}
	for _, args := range cmds {
		if out, err := exec.Command("networksetup", args...).CombinedOutput(); err != nil {
			return GetStatus(), fmt.Errorf("networksetup %s: %s", args[0], strings.TrimSpace(string(out)))
		}
	}
	bypassArgs := append([]string{"-setproxybypassdomains", svc}, defaultBypassDomains...)
	_ = exec.Command("networksetup", bypassArgs...).Run()
	return GetStatus(), nil
}

func enableWindows(host string, port int) (Status, error) {
	addr := fmt.Sprintf("%s:%d", host, port)
	override := "localhost;127.*;10.*;172.16.*;192.168.*;<local>"
	cmds := [][]string{
		{"add", windowsInternetSettingsKey, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "1", "/f"},
		{"add", windowsInternetSettingsKey, "/v", "ProxyServer", "/t", "REG_SZ", "/d", addr, "/f"},
		{"add", windowsInternetSettingsKey, "/v", "ProxyOverride", "/t", "REG_SZ", "/d", override, "/f"},
	}
	for _, args := range cmds {
		if out, err := exec.Command("reg", args...).CombinedOutput(); err != nil {
			return GetStatus(), fmt.Errorf("reg %s: %s", args[2], strings.TrimSpace(string(out)))
		}
	}
	return GetStatus(), nil
}

// Disable turns off OS system proxy.
func Disable() (Status, error) {
	switch runtime.GOOS {
	case "darwin":
		return disableDarwin()
	case "windows":
		return disableWindows()
	default:
		return Status{Supported: false}, fmt.Errorf("system proxy toggle is supported on macOS and Windows only")
	}
}

func disableDarwin() (Status, error) {
	svc, err := activeDarwinService()
	if err != nil {
		return Status{Supported: true}, err
	}
	cmds := [][]string{
		{"-setwebproxystate", svc, "off"},
		{"-setsecurewebproxystate", svc, "off"},
		{"-setsocksfirewallproxystate", svc, "off"},
	}
	for _, args := range cmds {
		if out, err := exec.Command("networksetup", args...).CombinedOutput(); err != nil {
			return GetStatus(), fmt.Errorf("networksetup %s: %s", args[0], strings.TrimSpace(string(out)))
		}
	}
	return GetStatus(), nil
}

func disableWindows() (Status, error) {
	if out, err := exec.Command("reg", "add", windowsInternetSettingsKey, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "0", "/f").CombinedOutput(); err != nil {
		return GetStatus(), fmt.Errorf("reg ProxyEnable: %s", strings.TrimSpace(string(out)))
	}
	return GetStatus(), nil
}

// SetTUNDNS sets the active macOS physical network service(s) DNS to dnsIP (default 198.18.0.2)
// so DNS queries route through Mihomo's TUN interface instead of leaking to the LAN router.
func SetTUNDNS(dnsIP string) ([]string, error) {
	if runtime.GOOS != "darwin" {
		return nil, nil
	}
	if strings.TrimSpace(dnsIP) == "" {
		dnsIP = "198.18.0.2"
	}
	svcs, err := activeDarwinServices()
	if err != nil {
		return nil, err
	}
	var updated []string
	for _, svc := range svcs {
		if out, err := exec.Command("networksetup", "-setdnsservers", svc, dnsIP).CombinedOutput(); err != nil {
			return updated, fmt.Errorf("set DNS on %s: %s", svc, strings.TrimSpace(string(out)))
		}
		updated = append(updated, svc)
	}
	return updated, nil
}

// ResetDNS restores macOS active physical network service(s) DNS back to DHCP ("empty").
func ResetDNS() ([]string, error) {
	if runtime.GOOS != "darwin" {
		return nil, nil
	}
	svcs, err := activeDarwinServices()
	if err != nil {
		return nil, err
	}
	var restored []string
	for _, svc := range svcs {
		if out, err := exec.Command("networksetup", "-setdnsservers", svc, "empty").CombinedOutput(); err != nil {
			return restored, fmt.Errorf("reset DNS on %s: %s", svc, strings.TrimSpace(string(out)))
		}
		restored = append(restored, svc)
	}
	return restored, nil
}

func activeDarwinServices() ([]string, error) {
	hwOut, err := exec.Command("networksetup", "-listnetworkserviceorder").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("list network services: %w", err)
	}

	type svcDev struct {
		service string
		device  string
	}
	var all []svcDev
	var curSvc string
	for _, line := range strings.Split(string(hwOut), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "(") && !strings.HasPrefix(trimmed, "(Hardware") {
			if strings.HasPrefix(trimmed, "(*)") {
				curSvc = ""
				continue
			}
			if idx := strings.Index(trimmed, ") "); idx > 0 {
				curSvc = strings.TrimSpace(trimmed[idx+2:])
			}
		} else if curSvc != "" && strings.Contains(trimmed, "Device: ") {
			if idx := strings.Index(trimmed, "Device: "); idx >= 0 {
				dev := strings.TrimSuffix(strings.TrimSpace(trimmed[idx+len("Device: "):]), ")")
				all = append(all, svcDev{service: curSvc, device: dev})
			}
			curSvc = ""
		}
	}

	var active []string
	for _, item := range all {
		if item.device == "" {
			continue
		}
		out, err := exec.Command("ipconfig", "getifaddr", item.device).CombinedOutput()
		if err == nil && strings.TrimSpace(string(out)) != "" {
			active = append(active, item.service)
		}
	}
	if len(active) > 0 {
		return active, nil
	}
	// Fallback to single activeDarwinService if ipconfig returned nothing.
	svc, err := activeDarwinService()
	if err != nil {
		return nil, err
	}
	return []string{svc}, nil
}

func activeDarwinService() (string, error) {
	// Detect the default route interface (e.g. en0), then map it to a networksetup service name.
	out, err := exec.Command("route", "-n", "get", "default").CombinedOutput()
	var iface string
	if err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "interface:") {
				iface = strings.TrimSpace(strings.TrimPrefix(line, "interface:"))
				break
			}
		}
	}

	hwOut, err := exec.Command("networksetup", "-listnetworkserviceorder").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("list network services: %w", err)
	}

	var currentService string
	var fallbackService string
	for _, line := range strings.Split(string(hwOut), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "(") && !strings.HasPrefix(trimmed, "(Hardware") {
			// e.g. "(1) Wi-Fi" or "(*) Disabled Service"
			if strings.HasPrefix(trimmed, "(*)") {
				currentService = ""
				continue
			}
			if idx := strings.Index(trimmed, ") "); idx > 0 {
				currentService = strings.TrimSpace(trimmed[idx+2:])
				if fallbackService == "" && (currentService == "Wi-Fi" || strings.Contains(currentService, "Ethernet") || strings.Contains(currentService, "LAN")) {
					fallbackService = currentService
				}
			}
		} else if currentService != "" && iface != "" && strings.Contains(trimmed, "Device: "+iface+")") {
			return currentService, nil
		}
	}
	if fallbackService != "" {
		return fallbackService, nil
	}
	return "Wi-Fi", nil
}
