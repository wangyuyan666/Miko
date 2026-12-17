package merge

import (
	"strings"
	"testing"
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
