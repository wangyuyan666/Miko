package manager

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/wangyuyan666/Miko/internal/sysproxy"
)

// QuickToggles represents the current effective state of common Mihomo/OS toggles.
type QuickToggles struct {
	TUNEnabled      bool            `json:"tun_enabled"`
	TUNStack        string          `json:"tun_stack"`
	TailscaleBypass bool            `json:"tailscale_bypass"`
	SystemProxy     sysproxy.Status `json:"system_proxy"`
	AllowLAN        bool            `json:"allow_lan"`
	IPv6            bool            `json:"ipv6"`
	Mode            string          `json:"mode"`
	MixedPort       int             `json:"mixed_port"`
}

// TogglePatch specifies one or more quick toggles to update.
type TogglePatch struct {
	TUNEnabled      *bool   `json:"tun_enabled,omitempty"`
	TUNStack        *string `json:"tun_stack,omitempty"`
	TailscaleBypass *bool   `json:"tailscale_bypass,omitempty"`
	SystemProxy     *bool   `json:"system_proxy,omitempty"`
	AllowLAN        *bool   `json:"allow_lan,omitempty"`
	IPv6            *bool   `json:"ipv6,omitempty"`
	Mode            *string `json:"mode,omitempty"`
	MixedPort       *int    `json:"mixed_port,omitempty"`
}

var (
	tailscaleRouteExclude = []string{
		"100.64.0.0/10",
		"fd7a:115c:a1e0::/48",
	}
	tailscaleFakeIPFilter = []string{
		"+.ts.net",
		"+.tailscale.com",
		"+.tailscale.io",
	}
	tailscaleAllFakeIPFilter = []string{
		"+.ts.net",
		"+.tailscale.com",
		"+.tailscale.io",
		"*.ts.net",
		"tailscale.com",
		"*.tailscale.com",
		"*.tailscale.io",
	}
	tailscaleCommonRules = []string{
		"IP-CIDR,100.64.0.0/10,DIRECT,no-resolve",
		"IP-CIDR6,fd7a:115c:a1e0::/48,DIRECT,no-resolve",
		"DST-PORT,41641,DIRECT",
	}
	tailscaleAllProcessRules = []string{
		"PROCESS-NAME,tailscaled,DIRECT",
		"PROCESS-NAME,Tailscale,DIRECT",
		"PROCESS-NAME,IPNExtension,DIRECT",
		"PROCESS-NAME,tailscaled.exe,DIRECT",
		"PROCESS-NAME,tailscale-ipn.exe,DIRECT",
	}
)

func tailscaleRulesForOS(goos string) []string {
	rules := append([]string(nil), tailscaleCommonRules...)
	switch goos {
	case "darwin":
		rules = append(rules,
			"PROCESS-NAME,tailscaled,DIRECT",
			"PROCESS-NAME,Tailscale,DIRECT",
			"PROCESS-NAME,IPNExtension,DIRECT",
		)
	case "windows":
		rules = append(rules,
			"PROCESS-NAME,tailscaled.exe,DIRECT",
			"PROCESS-NAME,tailscale-ipn.exe,DIRECT",
		)
	default:
		rules = append(rules,
			"PROCESS-NAME,tailscaled,DIRECT",
		)
	}
	return rules
}

func allTailscaleRules() []string {
	all := make([]string, 0, len(tailscaleCommonRules)+len(tailscaleAllProcessRules))
	all = append(all, tailscaleCommonRules...)
	all = append(all, tailscaleAllProcessRules...)
	return all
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
		patch.TailscaleBypass != nil ||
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

		if patch.TailscaleBypass != nil {
			applyTailscaleBypass(doc, *patch.TailscaleBypass)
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
	if hasTailscaleBypass(doc) {
		dst.TailscaleBypass = true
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

func applyTailscaleBypass(doc map[string]any, enable bool) {
	if enable {
		tunMap, _ := doc["tun"].(map[string]any)
		if tunMap == nil {
			tunMap = map[string]any{}
		}
		tunMap["route-exclude-address+"] = addStringItems(tunMap["route-exclude-address+"], tailscaleRouteExclude)
		doc["tun"] = tunMap

		dnsMap, _ := doc["dns"].(map[string]any)
		if dnsMap == nil {
			dnsMap = map[string]any{}
		}
		dnsMap["fake-ip-filter+"] = addStringItems(dnsMap["fake-ip-filter+"], tailscaleFakeIPFilter)
		policyMap, _ := dnsMap["nameserver-policy"].(map[string]any)
		if policyMap == nil {
			policyMap = map[string]any{}
		}
		policyMap["+.ts.net"] = "100.100.100.100"
		dnsMap["nameserver-policy"] = policyMap
		doc["dns"] = dnsMap

		doc["+rules"] = addStringItems(doc["+rules"], tailscaleRulesForOS(runtime.GOOS))
		return
	}

	if tunMap, ok := doc["tun"].(map[string]any); ok {
		if rem := removeStringItems(tunMap["route-exclude-address+"], tailscaleRouteExclude); len(rem) > 0 {
			tunMap["route-exclude-address+"] = rem
		} else {
			delete(tunMap, "route-exclude-address+")
		}
		if len(tunMap) == 0 {
			delete(doc, "tun")
		}
	}

	if dnsMap, ok := doc["dns"].(map[string]any); ok {
		if rem := removeStringItems(dnsMap["fake-ip-filter+"], tailscaleAllFakeIPFilter); len(rem) > 0 {
			dnsMap["fake-ip-filter+"] = rem
		} else {
			delete(dnsMap, "fake-ip-filter+")
		}
		if policyMap, ok := dnsMap["nameserver-policy"].(map[string]any); ok {
			if v, exists := policyMap["+.ts.net"].(string); exists && v == "100.100.100.100" {
				delete(policyMap, "+.ts.net")
			}
			if len(policyMap) == 0 {
				delete(dnsMap, "nameserver-policy")
			}
		}
		if len(dnsMap) == 0 {
			delete(doc, "dns")
		}
	}

	if rem := removeStringItems(doc["+rules"], allTailscaleRules()); len(rem) > 0 {
		doc["+rules"] = rem
	} else {
		delete(doc, "+rules")
	}
}

func hasTailscaleBypass(doc map[string]any) bool {
	tunMap, _ := doc["tun"].(map[string]any)
	hasRoute := sliceContainsString(tunMap["route-exclude-address+"], "100.64.0.0/10") ||
		sliceContainsString(tunMap["route-exclude-address"], "100.64.0.0/10")
	hasRule := sliceContainsString(doc["+rules"], "IP-CIDR,100.64.0.0/10,DIRECT,no-resolve") ||
		sliceContainsString(doc["rules"], "IP-CIDR,100.64.0.0/10,DIRECT,no-resolve")
	return hasRoute && hasRule
}

func toStringSlice(v any) []string {
	switch s := v.(type) {
	case []string:
		return append([]string(nil), s...)
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if str, ok := item.(string); ok {
				out = append(out, str)
			}
		}
		return out
	default:
		return nil
	}
}

func sliceContainsString(v any, target string) bool {
	for _, s := range toStringSlice(v) {
		if s == target {
			return true
		}
	}
	return false
}

func addStringItems(existing any, additions []string) []string {
	cur := toStringSlice(existing)
	seen := make(map[string]struct{}, len(cur)+len(additions))
	out := make([]string, 0, len(cur)+len(additions))
	for _, s := range cur {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	for _, s := range additions {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func removeStringItems(existing any, removals []string) []string {
	cur := toStringSlice(existing)
	if len(cur) == 0 {
		return nil
	}
	drop := make(map[string]struct{}, len(removals))
	for _, s := range removals {
		drop[s] = struct{}{}
	}
	out := make([]string, 0, len(cur))
	for _, s := range cur {
		if _, ok := drop[s]; ok {
			continue
		}
		out = append(out, s)
	}
	return out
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
