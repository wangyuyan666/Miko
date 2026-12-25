package manager

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestUpdateProfileSubscriptions(t *testing.T) {
	const listPath = "/providers/proxies"
	tests := []struct {
		name        string
		profile     string
		providers   string
		updatePaths []string
		offline     bool
		wantUpdated int
		wantFailed  []string
		wantError   string
	}{
		{
			name:        "refresh HTTP providers only",
			profile:     "active",
			providers:   `{"providers":{"North/Asia":{"vehicleType":"HTTP"},"file":{"vehicleType":"File"},"compatible":{"vehicleType":"Compatible"},"inline":{"vehicleType":"Inline"}}}`,
			updatePaths: []string{"/providers/proxies/North%2FAsia"},
			wantUpdated: 1,
		},
		{
			name:        "report partial failure",
			profile:     "active",
			providers:   `{"providers":{"working":{"vehicleType":"HTTP"},"unavailable":{"vehicleType":"HTTP"}}}`,
			updatePaths: []string{"/providers/proxies/working", "/providers/proxies/unavailable"},
			wantUpdated: 1,
			wantFailed:  []string{"unavailable"},
		},
		{
			name:      "no subscriptions",
			profile:   "active",
			providers: `{"providers":{}}`,
		},
		{
			name:      "Mihomo offline",
			profile:   "active",
			offline:   true,
			wantError: "list Mihomo proxy providers",
		},
		{
			name:      "inactive profile",
			profile:   "inactive",
			wantError: `activate profile "inactive"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var requests []string
			fakeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Authorization"); got != "Bearer test-secret" {
					t.Errorf("Authorization = %q", got)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				mu.Lock()
				requests = append(requests, r.Method+" "+r.RequestURI)
				mu.Unlock()
				switch {
				case r.Method == http.MethodGet && r.RequestURI == listPath:
					_, _ = w.Write([]byte(tt.providers))
				case r.Method == http.MethodPut && slices.Contains(tt.updatePaths, r.RequestURI):
					if r.URL.Path == "/providers/proxies/unavailable" {
						w.WriteHeader(http.StatusServiceUnavailable)
					} else {
						w.WriteHeader(http.StatusNoContent)
					}
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.RequestURI)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(fakeSrv.Close)
			if tt.offline {
				fakeSrv.Close()
			}

			mgr, err := New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := mgr.GetSettings()
			if err != nil {
				t.Fatal(err)
			}
			cfg.WorkDir = t.TempDir()
			cfg.TargetConfig = filepath.Join(cfg.WorkDir, "config.yaml")
			cfg.APIURL = fakeSrv.URL
			cfg.Secret = "test-secret"
			cfg.ValidateOnApply = false
			cfg.ReloadOnApply = false
			mgr.SkipSystemHooks = true
			if _, err := mgr.SaveSettings(cfg); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			for _, name := range []string{"active", "inactive"} {
				if _, _, err := mgr.AddProfile(ctx, AddProfileInput{
					Name: name, Content: "mode: rule\n", Activate: name == "active",
				}); err != nil {
					t.Fatal(err)
				}
			}

			result, err := mgr.UpdateProfileSubscriptions(ctx, tt.profile)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("UpdateProfileSubscriptions error = %v, want %q", err, tt.wantError)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if result.Updated != tt.wantUpdated || !slices.Equal(result.Failed, tt.wantFailed) {
				t.Errorf("UpdateProfileSubscriptions = %+v, want %d updated and %v failed", result, tt.wantUpdated, tt.wantFailed)
			}

			var wantRequests []string
			if tt.wantError == "" {
				wantRequests = append(wantRequests, "GET "+listPath)
			}
			for _, path := range tt.updatePaths {
				wantRequests = append(wantRequests, "PUT "+path)
			}
			mu.Lock()
			defer mu.Unlock()
			slices.Sort(requests)
			slices.Sort(wantRequests)
			if !slices.Equal(requests, wantRequests) {
				t.Errorf("requests = %v, want %v", requests, wantRequests)
			}
		})
	}
}

func TestManagerLifecycle_LocalRemoteOverrideRollback(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "miko")
	targetCfg := filepath.Join(tmp, "mihomo", "config.yaml")

	var reloadedPath string
	remoteYAML := "port: 7890\nmode: rule\n"
	fakeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/sub.yaml":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(remoteYAML))
		case r.URL.Path == "/version":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"version":"v1.19.test","meta":true}`))
		case r.URL.Path == "/configs" && r.Method == http.MethodPut:
			reloadedPath = r.URL.RawQuery
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer fakeSrv.Close()

	mgr, err := New(dataDir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	mgr.SkipSystemHooks = true
	cfg, err := mgr.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	cfg.TargetConfig = targetCfg
	cfg.WorkDir = filepath.Dir(targetCfg)
	cfg.APIURL = fakeSrv.URL
	cfg.ValidateOnApply = false // unit test without invoking external binary
	cfg.ReloadOnApply = true
	if _, err := mgr.SaveSettings(cfg); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	// 1. Add remote profile and activate
	prof, applied, err := mgr.AddProfile(ctx, AddProfileInput{
		Name:     "remote-main",
		Source:   fakeSrv.URL + "/sub.yaml",
		Activate: true,
	})
	if err != nil {
		t.Fatalf("AddProfile remote: %v", err)
	}
	if prof.Type != "remote" || applied == nil || !applied.Reloaded {
		t.Fatalf("unexpected add result: prof=%+v applied=%+v", prof, applied)
	}
	if reloadedPath != "force=true" {
		t.Fatalf("expected reload force=true, got %q", reloadedPath)
	}

	// 2. Save override and apply
	ovRes, err := mgr.SaveOverride(ctx, []byte("external-controller: 127.0.0.1:9090\n"), true)
	if err != nil {
		t.Fatalf("SaveOverride: %v", err)
	}
	if ovRes == nil || ovRes.BackupID == "" {
		t.Fatalf("expected backup created on override apply, got %+v", ovRes)
	}
	rawTarget, err := os.ReadFile(targetCfg)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if !strings.Contains(string(rawTarget), "external-controller: 127.0.0.1:9090") {
		t.Fatalf("override not merged into target:\n%s", string(rawTarget))
	}

	// 3. Update remote profile after remote content changes
	remoteYAML = "port: 7891\nmode: global\n"
	upd, err := mgr.UpdateProfile(ctx, "remote-main")
	if err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	if !upd.Changed || upd.Applied == nil {
		t.Fatalf("expected changed & applied, got %+v", upd)
	}
	rawTarget, _ = os.ReadFile(targetCfg)
	if !strings.Contains(string(rawTarget), "port: 7891") || !strings.Contains(string(rawTarget), "external-controller") {
		t.Fatalf("updated target missing expected content:\n%s", string(rawTarget))
	}

	// 4. Rollback to previous snapshot (before port 7891)
	rb, err := mgr.Rollback(ctx, "")
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if !rb.Reloaded {
		t.Fatalf("expected rollback reload")
	}
	rawTarget, _ = os.ReadFile(targetCfg)
	if !strings.Contains(string(rawTarget), "port: 7890") {
		t.Fatalf("expected rolled back port 7890, got:\n%s", string(rawTarget))
	}

	// 5. Status check
	st, err := mgr.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !st.MihomoOnline || st.MihomoVersion != "v1.19.test" {
		t.Fatalf("unexpected status: %+v", st)
	}

	// 6. Quick toggles (TUN on -> AllowLAN on -> TUN off) while preserving existing override keys
	on := true
	off := false
	modeGlobal := "global"
	tRes, err := mgr.ApplyQuickToggles(ctx, TogglePatch{TUNEnabled: &on, AllowLAN: &on, Mode: &modeGlobal})
	if err != nil {
		t.Fatalf("ApplyQuickToggles on: %v", err)
	}
	if !tRes.Toggles.TUNEnabled || !tRes.Toggles.AllowLAN || tRes.Toggles.Mode != "global" {
		t.Fatalf("unexpected toggles state: %+v", tRes.Toggles)
	}
	ovAfter, _ := mgr.GetOverride()
	if !strings.Contains(string(ovAfter), "external-controller: 127.0.0.1:9090") || !strings.Contains(string(ovAfter), "auto-route: true") {
		t.Fatalf("override.yaml missing preserved or tun keys:\n%s", string(ovAfter))
	}
	tRes2, err := mgr.ApplyQuickToggles(ctx, TogglePatch{TUNEnabled: &off})
	if err != nil {
		t.Fatalf("ApplyQuickToggles off: %v", err)
	}
	if tRes2.Toggles.TUNEnabled {
		t.Fatalf("expected TUN off, got %+v", tRes2.Toggles)
	}

	// 7. Tailscale Bypass toggle ON -> verify override & merged target -> OFF -> verify clean removal
	tsOn, err := mgr.ApplyQuickToggles(ctx, TogglePatch{TailscaleBypass: &on})
	if err != nil {
		t.Fatalf("ApplyQuickToggles tailscale on: %v", err)
	}
	if !tsOn.Toggles.TailscaleBypass {
		t.Fatalf("expected tailscale_bypass true, got %+v", tsOn.Toggles)
	}
	ovTS, _ := mgr.GetOverride()
	for _, want := range []string{"route-exclude-address+:", "100.64.0.0/10", "fake-ip-filter+:", "+.ts.net: 100.100.100.100", "+rules:"} {
		if !strings.Contains(string(ovTS), want) {
			t.Fatalf("override.yaml missing %q:\n%s", want, string(ovTS))
		}
	}
	rawTarget, _ = os.ReadFile(targetCfg)
	for _, want := range []string{"route-exclude-address:", "100.64.0.0/10", "fake-ip-filter:", "IP-CIDR,100.64.0.0/10,DIRECT,no-resolve"} {
		if !strings.Contains(string(rawTarget), want) {
			t.Fatalf("merged target missing %q:\n%s", want, string(rawTarget))
		}
	}

	tsOff, err := mgr.ApplyQuickToggles(ctx, TogglePatch{TailscaleBypass: &off})
	if err != nil {
		t.Fatalf("ApplyQuickToggles tailscale off: %v", err)
	}
	if tsOff.Toggles.TailscaleBypass {
		t.Fatalf("expected tailscale_bypass false, got %+v", tsOff.Toggles)
	}
	ovTSOff, _ := mgr.GetOverride()
	if strings.Contains(string(ovTSOff), "100.64.0.0/10") || strings.Contains(string(ovTSOff), "+rules") {
		t.Fatalf("expected tailscale entries removed from override.yaml:\n%s", string(ovTSOff))
	}
	if !strings.Contains(string(ovTSOff), "external-controller: 127.0.0.1:9090") {
		t.Fatalf("expected unrelated override keys preserved:\n%s", string(ovTSOff))
	}

	// 8. Local rules add (simple + logical AND with note) -> verify in override & merged target -> delete
	addRes, err := mgr.AddLocalRule(ctx, AddLocalRuleInput{
		Type:   "DOMAIN-SUFFIX",
		Value:  "internal.corp",
		Policy: "DIRECT",
		Note:   "Company intranet",
	})
	if err != nil {
		t.Fatalf("AddLocalRule: %v", err)
	}
	if len(addRes.Rules) != 1 || addRes.Rules[0] != "DOMAIN-SUFFIX,internal.corp,DIRECT" {
		t.Fatalf("unexpected local rules after add: %+v", addRes.Rules)
	}
	if addRes.Notes["DOMAIN-SUFFIX,internal.corp,DIRECT"] != "Company intranet" {
		t.Fatalf("expected rule note persisted, got %+v", addRes.Notes)
	}
	andRes, err := mgr.AddLocalRule(ctx, AddLocalRuleInput{
		Type:   "AND",
		Policy: "REJECT",
		Note:   "Block QUIC",
		Conditions: []RuleCondition{
			{Type: "NETWORK", Value: "UDP"},
			{Type: "DST-PORT", Value: "443"},
		},
	})
	if err != nil {
		t.Fatalf("AddLocalRule AND: %v", err)
	}
	wantAND := "AND,((NETWORK,UDP),(DST-PORT,443)),REJECT"
	if andRes.Rule != wantAND {
		t.Fatalf("expected %q, got %q", wantAND, andRes.Rule)
	}
	rawTarget, _ = os.ReadFile(targetCfg)
	if !strings.Contains(string(rawTarget), "DOMAIN-SUFFIX,internal.corp,DIRECT") || !strings.Contains(string(rawTarget), wantAND) {
		t.Fatalf("merged target missing local rules:\n%s", string(rawTarget))
	}
	if _, err := mgr.DeleteLocalRule(ctx, wantAND); err != nil {
		t.Fatalf("DeleteLocalRule AND: %v", err)
	}
	delRes, err := mgr.DeleteLocalRule(ctx, "DOMAIN-SUFFIX,internal.corp,DIRECT")
	if err != nil {
		t.Fatalf("DeleteLocalRule: %v", err)
	}
	if len(delRes.Rules) != 0 || len(delRes.Notes) != 0 {
		t.Fatalf("expected 0 local rules/notes after delete, got rules=%+v notes=%+v", delRes.Rules, delRes.Notes)
	}
}

func TestTailscaleRulesForOS(t *testing.T) {
	macRules := strings.Join(tailscaleRulesForOS("darwin"), "\n")
	if !strings.Contains(macRules, "PROCESS-NAME,IPNExtension,DIRECT") || strings.Contains(macRules, ".exe") {
		t.Fatalf("unexpected darwin rules:\n%s", macRules)
	}

	winRules := strings.Join(tailscaleRulesForOS("windows"), "\n")
	if !strings.Contains(winRules, "PROCESS-NAME,tailscaled.exe,DIRECT") ||
		!strings.Contains(winRules, "PROCESS-NAME,tailscale-ipn.exe,DIRECT") ||
		strings.Contains(winRules, "IPNExtension") {
		t.Fatalf("unexpected windows rules:\n%s", winRules)
	}

	linuxRules := strings.Join(tailscaleRulesForOS("linux"), "\n")
	if !strings.Contains(linuxRules, "PROCESS-NAME,tailscaled,DIRECT") ||
		strings.Contains(linuxRules, ".exe") ||
		strings.Contains(linuxRules, "IPNExtension") {
		t.Fatalf("unexpected linux rules:\n%s", linuxRules)
	}
}
