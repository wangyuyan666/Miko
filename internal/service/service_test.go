package service

import (
	"strings"
	"testing"
)

func TestSelectMihomoAsset(t *testing.T) {
	assets := []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	}{
		{Name: "mihomo-darwin-arm64-go120-v1.19.0.gz", BrowserDownloadURL: "https://example.com/go120"},
		{Name: "mihomo-darwin-arm64-v1.19.0.gz", BrowserDownloadURL: "https://example.com/arm64"},
		{Name: "mihomo-linux-amd64-v3-v1.19.0.gz", BrowserDownloadURL: "https://example.com/v3"},
		{Name: "mihomo-linux-amd64-compatible-v1.19.0.gz", BrowserDownloadURL: "https://example.com/compat"},
		{Name: "mihomo-windows-amd64-compatible-v1.19.0.zip", BrowserDownloadURL: "https://example.com/win"},
	}

	name, url, err := selectMihomoAsset(assets, "darwin", "arm64")
	if err != nil {
		t.Fatalf("darwin/arm64: %v", err)
	}
	if name != "mihomo-darwin-arm64-v1.19.0.gz" || url != "https://example.com/arm64" {
		t.Fatalf("unexpected darwin/arm64 pick: %s %s", name, url)
	}

	name, url, err = selectMihomoAsset(assets, "linux", "amd64")
	if err != nil {
		t.Fatalf("linux/amd64: %v", err)
	}
	if name != "mihomo-linux-amd64-compatible-v1.19.0.gz" || url != "https://example.com/compat" {
		t.Fatalf("unexpected linux/amd64 pick: %s %s", name, url)
	}

	name, url, err = selectMihomoAsset(assets, "windows", "amd64")
	if err != nil {
		t.Fatalf("windows/amd64: %v", err)
	}
	if name != "mihomo-windows-amd64-compatible-v1.19.0.zip" || url != "https://example.com/win" {
		t.Fatalf("unexpected windows/amd64 pick: %s %s", name, url)
	}
}

func TestRenderUnits(t *testing.T) {
	plist := renderDarwinPlist("/usr/local/bin/mihomo", "/etc/mihomo", "/etc/mihomo/config.yaml", "/etc/mihomo/mihomo.log")
	for _, want := range []string{"com.miko.mihomo", "/usr/local/bin/mihomo", "/etc/mihomo/config.yaml", "<true/>"} {
		if !strings.Contains(plist, want) {
			t.Fatalf("plist missing %q", want)
		}
	}

	unit := renderSystemdUnit("/usr/local/bin/mihomo", "/etc/mihomo", "/etc/mihomo/config.yaml")
	for _, want := range []string{"ExecStart=/usr/local/bin/mihomo -d /etc/mihomo -f /etc/mihomo/config.yaml", "Restart=on-failure"} {
		if !strings.Contains(unit, want) {
			t.Fatalf("systemd unit missing %q", want)
		}
	}
}
