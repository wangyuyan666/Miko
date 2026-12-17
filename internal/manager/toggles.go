package manager

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/wangyuyan666/Miko/internal/sysproxy"
)

// QuickToggles represents the current effective state of common Mihomo/OS toggles.
type QuickToggles struct {
	TUNEnabled  bool            `json:"tun_enabled"`
	TUNStack    string          `json:"tun_stack"`
	SystemProxy sysproxy.Status `json:"system_proxy"`
	AllowLAN    bool            `json:"allow_lan"`
	IPv6        bool            `json:"ipv6"`
	Mode        string          `json:"mode"`
	MixedPort   int             `json:"mixed_port"`
}

// TogglePatch specifies one or more quick toggles to update.
type TogglePatch struct {
	TUNEnabled  *bool   `json:"tun_enabled,omitempty"`
	TUNStack    *string `json:"tun_stack,omitempty"`
	SystemProxy *bool   `json:"system_proxy,omitempty"`
	AllowLAN    *bool   `json:"allow_lan,omitempty"`
	IPv6        *bool   `json:"ipv6,omitempty"`
	Mode        *string `json:"mode,omitempty"`
	MixedPort   *int    `json:"mixed_port,omitempty"`
}

// ToggleResult returns the new toggle states and any config apply result.
type ToggleResult struct {
	Toggles QuickToggles `json:"toggles"`
	Applied *ApplyResult `json:"applied,omitempty"`
}

// GetQuickToggles inspects the active target_config + override.yaml and OS system proxy state.
func (m *Manager) GetQuickToggles() (QuickToggles, error) {
	m.mu.Lock()
	cfg, err := m.Store.LoadSettings()
	if err != nil {
		m.mu.Unlock()
		return QuickToggles{}, err
	}
	overrideRaw, _ := m.Store.ReadOverride()
	m.mu.Unlock()

	toggles := QuickToggles{
		TUNStack:    "mips",
		Mode:        "rule",
		MixedPort:   7890,
		SystemProxy: sysproxy.GetStatus(),
	}

	// Read target_config first as baseline, then overlay override.yaml.
	if targetRaw, err := os.ReadFile(cfg.TargetConfig); err == nil {
		readTogglesFromYAML(targetRaw, &toggles)
	}
	if len(overrideRaw) > 0 {
		readTogglesFromYAML(overrideRaw, &toggles)
	}

	// Overlay live runtime state from Mihomo API when online so changes made in Zashboard stay in sync.
	rctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if live, err := m.Mihomo.GetConfigs(rctx, cfg.APIURL, cfg.Secret); err == nil {
		if strings.TrimSpace(live.Mode) != "" {
			toggles.Mode = strings.ToLower(strings.TrimSpace(live.Mode))
		}
		toggles.AllowLAN = live.AllowLAN
		toggles.IPv6 = live.IPv6
		if live.MixedPort > 0 {
			toggles.MixedPort = live.MixedPort
		} else if live.Port > 0 {
			toggles.MixedPort = live.Port
		}
		toggles.TUNEnabled = live.TUN.Enable
		if strings.TrimSpace(live.TUN.Stack) != "" {
			toggles.TUNStack = strings.ToLower(strings.TrimSpace(live.TUN.Stack))
		}
	}
	return toggles, nil
}

// ApplyQuickToggles updates override.yaml (for YAML-backed fields) and/or OS system proxy, then applies.
func (m *Manager) ApplyQuickToggles(ctx context.Context, patch TogglePatch) (ToggleResult, error) {
	var applied *ApplyResult

	hasYAMLChange := patch.TUNEnabled != nil ||
		patch.TUNStack != nil ||
		patch.AllowLAN != nil ||
		patch.IPv6 != nil ||
		patch.Mode != nil ||
		patch.MixedPort != nil

	if hasYAMLChange {
		m.mu.Lock()
		overrideRaw, err := m.Store.ReadOverride()
		if err != nil {
			m.mu.Unlock()
			return ToggleResult{}, err
		}
		doc := map[string]any{}
		if len(strings.TrimSpace(string(overrideRaw))) > 0 {
			if err := yaml.Unmarshal(overrideRaw, &doc); err != nil {
				m.mu.Unlock()
				return ToggleResult{}, fmt.Errorf("parse existing override.yaml: %w", err)
			}
			if doc == nil {
				doc = map[string]any{}
			}
		}

		if patch.TUNEnabled != nil || patch.TUNStack != nil {
			tunMap, _ := doc["tun"].(map[string]any)
			if tunMap == nil {
				tunMap = map[string]any{}
			}
			if patch.TUNEnabled != nil {
				tunMap["enable"] = *patch.TUNEnabled
				if *patch.TUNEnabled {
					if _, ok := tunMap["stack"]; !ok {
						tunMap["stack"] = "mips"
					}
					if _, ok := tunMap["auto-route"]; !ok {
						tunMap["auto-route"] = true
					}
					if _, ok := tunMap["auto-detect-interface"]; !ok {
						tunMap["auto-detect-interface"] = true
					}
					if _, ok := tunMap["dns-hijack"]; !ok {
						tunMap["dns-hijack"] = []string{"any:53", "tcp://any:53"}
					}
				}
			}
			if patch.TUNStack != nil {
				stack := strings.ToLower(strings.TrimSpace(*patch.TUNStack))
				switch stack {
				case "mips", "mixed", "system", "gvisor":
					tunMap["stack"] = stack
				default:
					m.mu.Unlock()
					return ToggleResult{}, fmt.Errorf("invalid tun_stack %q (expected: mips, mixed, system, gvisor)", *patch.TUNStack)
				}
			}
			doc["tun"] = tunMap
		}

		if patch.AllowLAN != nil {
			doc["allow-lan"] = *patch.AllowLAN
		}
		if patch.IPv6 != nil {
			doc["ipv6"] = *patch.IPv6
		}
		if patch.Mode != nil {
			mode := strings.ToLower(strings.TrimSpace(*patch.Mode))
			switch mode {
			case "rule", "global", "direct":
				doc["mode"] = mode
			default:
				m.mu.Unlock()
				return ToggleResult{}, fmt.Errorf("invalid mode %q (expected: rule, global, direct)", *patch.Mode)
			}
		}
		if patch.MixedPort != nil {
			if *patch.MixedPort < 1 || *patch.MixedPort > 65535 {
				m.mu.Unlock()
				return ToggleResult{}, fmt.Errorf("invalid mixed_port %d", *patch.MixedPort)
			}
			doc["mixed-port"] = *patch.MixedPort
		}

		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(doc); err != nil {
			_ = enc.Close()
			m.mu.Unlock()
			return ToggleResult{}, fmt.Errorf("encode override.yaml: %w", err)
		}
		_ = enc.Close()

		if err := m.Store.WriteOverride(buf.Bytes()); err != nil {
			m.mu.Unlock()
			return ToggleResult{}, err
		}

		cfg, err := m.Store.LoadSettings()
		if err != nil {
			m.mu.Unlock()
			return ToggleResult{}, err
		}
		st, err := m.Store.LoadState()
		if err != nil {
			m.mu.Unlock()
			return ToggleResult{}, err
		}
		if st.ActiveProfile != "" {
			res, err := m.applyLocked(ctx, cfg, &st, st.ActiveProfile)
			if err != nil {
				m.mu.Unlock()
				return ToggleResult{}, err
			}
			applied = &res
		}
		m.mu.Unlock()
	}

	if !m.SkipSystemHooks && patch.TUNEnabled != nil {
		if *patch.TUNEnabled {
			_, _ = sysproxy.SetTUNDNS("198.18.0.2")
		} else {
			_, _ = sysproxy.ResetDNS()
		}
	}

	if !m.SkipSystemHooks && patch.SystemProxy != nil {
		cur, _ := m.GetQuickToggles()
		port := cur.MixedPort
		if port <= 0 {
			port = 7890
		}
		if *patch.SystemProxy {
			if _, err := sysproxy.Enable("127.0.0.1", port); err != nil {
				return ToggleResult{Applied: applied}, err
			}
		} else {
			if _, err := sysproxy.Disable(); err != nil {
				return ToggleResult{Applied: applied}, err
			}
		}
	}

	updated, err := m.GetQuickToggles()
	if err != nil {
		return ToggleResult{Applied: applied}, err
	}
	return ToggleResult{
		Toggles: updated,
		Applied: applied,
	}, nil
}

func readTogglesFromYAML(raw []byte, dst *QuickToggles) {
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil || doc == nil {
		return
	}
	if tun, ok := doc["tun"].(map[string]any); ok {
		if en, ok := tun["enable"].(bool); ok {
			dst.TUNEnabled = en
		}
		if st, ok := tun["stack"].(string); ok && strings.TrimSpace(st) != "" {
			dst.TUNStack = strings.ToLower(strings.TrimSpace(st))
		}
	}
	if v, ok := doc["allow-lan"].(bool); ok {
		dst.AllowLAN = v
	}
	if v, ok := doc["ipv6"].(bool); ok {
		dst.IPv6 = v
	}
	if v, ok := doc["mode"].(string); ok && strings.TrimSpace(v) != "" {
		dst.Mode = strings.ToLower(strings.TrimSpace(v))
	}
	if p := parseYAMLInt(doc["mixed-port"]); p > 0 {
		dst.MixedPort = p
	} else if p := parseYAMLInt(doc["port"]); p > 0 && dst.MixedPort == 7890 {
		dst.MixedPort = p
	}
}

func parseYAMLInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}
