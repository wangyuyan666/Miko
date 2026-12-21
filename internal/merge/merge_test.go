package merge

import (
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestMergeYAML_EmptyOverridePreservesBase(t *testing.T) {
	base := []byte("# comment\nport: 7890\nmode: rule\n")
	out, err := MergeYAML(base, []byte("   \n# just comment\n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(out) != string(base) {
		t.Fatalf("expected base preserved, got %q", string(out))
	}
}

func TestMergeYAML_DeepMerge(t *testing.T) {
	base := []byte(`port: 7890
dns:
  enable: true
  nameserver:
    - 223.5.5.5
tun:
  enable: false
  stack: system
`)
	override := []byte(`external-controller: 127.0.0.1:9090
tun:
  enable: true
`)
	out, err := MergeYAML(base, override)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	for _, want := range []string{
		"external-controller: 127.0.0.1:9090",
		"enable: true",
		"stack: system",
		"port: 7890",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("merged output missing %q:\n%s", want, s)
		}
	}
}

func TestEnsureDefaults(t *testing.T) {
	base := []byte("port: 7890\nexternal-controller: 0.0.0.0:9091\n")
	out, err := EnsureDefaults(base, map[string]any{
		"external-controller": "127.0.0.1:9090",
		"external-ui":         "ui",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !strings.Contains(s, "external-controller: 0.0.0.0:9091") {
		t.Fatalf("expected existing external-controller preserved, got:\n%s", s)
	}
	if !strings.Contains(s, "external-ui: ui") {
		t.Fatalf("expected missing external-ui added, got:\n%s", s)
	}
}

func TestMergeYAML_SlicePrependAndAppend(t *testing.T) {
	base := []byte(`dns:
  enhanced-mode: fake-ip
  fake-ip-filter:
    - "*.lan"
    - "*.local"
rules:
  - DOMAIN-SUFFIX,google.com,PROXY
  - MATCH,PROXY
`)
	override := []byte(`tun:
  enable: true
  route-exclude-address+:
    - 100.64.0.0/10
    - fd7a:115c:a1e0::/48
dns:
  fake-ip-filter+:
    - "*.local"
    - "*.ts.net"
  nameserver-policy:
    "+.ts.net": 100.100.100.100
    "+.corp.internal":
      - 10.0.0.1
+rules:
  - IP-CIDR,100.64.0.0/10,DIRECT,no-resolve
  - DOMAIN-SUFFIX,google.com,PROXY
rules+:
  - DOMAIN-SUFFIX,tailscale.com,DIRECT
`)
	out, err := MergeYAML(base, override)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("unmarshal merged yaml: %v", err)
	}

	// Verify +rules prepended, deduplicated (keeping prepended priority), and rules+ appended.
	wantRules := []any{
		"IP-CIDR,100.64.0.0/10,DIRECT,no-resolve",
		"DOMAIN-SUFFIX,google.com,PROXY",
		"MATCH,PROXY",
		"DOMAIN-SUFFIX,tailscale.com,DIRECT",
	}
	if !reflect.DeepEqual(doc["rules"], wantRules) {
		t.Fatalf("rules mismatch:\ngot:  %#v\nwant: %#v", doc["rules"], wantRules)
	}
	if _, ok := doc["+rules"]; ok {
		t.Fatalf("unexpected leftover +rules key in output")
	}
	if _, ok := doc["rules+"]; ok {
		t.Fatalf("unexpected leftover rules+ key in output")
	}

	// Verify nested tun (absent in base) resolves route-exclude-address+ cleanly.
	tunMap, ok := doc["tun"].(map[string]any)
	if !ok {
		t.Fatalf("expected tun map, got %T", doc["tun"])
	}
	wantExclude := []any{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}
	if !reflect.DeepEqual(tunMap["route-exclude-address"], wantExclude) {
		t.Fatalf("route-exclude-address mismatch:\ngot:  %#v\nwant: %#v", tunMap["route-exclude-address"], wantExclude)
	}
	if _, ok := tunMap["route-exclude-address+"]; ok {
		t.Fatalf("unexpected leftover route-exclude-address+ key")
	}

	// Verify dns.fake-ip-filter+ appended and deduplicated, and "+.domain" keys preserved.
	dnsMap, ok := doc["dns"].(map[string]any)
	if !ok {
		t.Fatalf("expected dns map, got %T", doc["dns"])
	}
	wantFilter := []any{"*.lan", "*.local", "*.ts.net"}
	if !reflect.DeepEqual(dnsMap["fake-ip-filter"], wantFilter) {
		t.Fatalf("fake-ip-filter mismatch:\ngot:  %#v\nwant: %#v", dnsMap["fake-ip-filter"], wantFilter)
	}
	policyMap, ok := dnsMap["nameserver-policy"].(map[string]any)
	if !ok {
		t.Fatalf("expected nameserver-policy map, got %T", dnsMap["nameserver-policy"])
	}
	if policyMap["+.ts.net"] != "100.100.100.100" {
		t.Fatalf("expected +.ts.net preserved, got %#v", policyMap)
	}
	if !reflect.DeepEqual(policyMap["+.corp.internal"], []any{"10.0.0.1"}) {
		t.Fatalf("expected +.corp.internal slice preserved, got %#v", policyMap["+.corp.internal"])
	}
}

func TestMergeYAML_SliceDirectiveWithMapItems(t *testing.T) {
	base := []byte(`proxies:
  - name: node-a
    type: ss
`)
	override := []byte(`+proxies:
  - name: node-direct
    type: direct
  - name: node-a
    type: ss
`)
	out, err := MergeYAML(base, override)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("unmarshal merged yaml: %v", err)
	}
	proxies, ok := doc["proxies"].([]any)
	if !ok || len(proxies) != 2 {
		t.Fatalf("expected 2 deduplicated proxies, got %#v", doc["proxies"])
	}
	first, _ := proxies[0].(map[string]any)
	if first["name"] != "node-direct" {
		t.Fatalf("expected node-direct first, got %#v", first)
	}
}
