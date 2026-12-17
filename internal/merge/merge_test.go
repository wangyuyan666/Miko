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
