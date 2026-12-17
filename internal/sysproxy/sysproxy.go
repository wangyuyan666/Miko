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

// GetStatus returns the current system proxy state (macOS via networksetup).
func GetStatus() Status {
	if runtime.GOOS != "darwin" {
		return Status{Supported: false}
	}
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

// Enable turns on macOS HTTP, HTTPS, and SOCKS system proxy pointing to host:port.
func Enable(host string, port int) (Status, error) {
	if runtime.GOOS != "darwin" {
		return Status{Supported: false}, fmt.Errorf("system proxy toggle is currently supported on macOS only")
	}
	if strings.TrimSpace(host) == "" {
		host = "127.0.0.1"
	}
	if port <= 0 {
		port = 7890
	}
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

// Disable turns off macOS HTTP, HTTPS, and SOCKS system proxy.
func Disable() (Status, error) {
	if runtime.GOOS != "darwin" {
		return Status{Supported: false}, fmt.Errorf("system proxy toggle is currently supported on macOS only")
	}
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
