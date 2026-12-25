package mihomo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// VersionInfo represents the response from GET /version.
type VersionInfo struct {
	Version string `json:"version"`
	Meta    bool   `json:"meta"`
}

// RuntimeConfig represents the subset of live fields returned by GET /configs.
type RuntimeConfig struct {
	Mode      string `json:"mode"`
	AllowLAN  bool   `json:"allow-lan"`
	IPv6      bool   `json:"ipv6"`
	MixedPort int    `json:"mixed-port"`
	Port      int    `json:"port"`
	TUN       struct {
		Enable bool   `json:"enable"`
		Stack  string `json:"stack"`
	} `json:"tun"`
}

// Client interacts with the local mihomo binary and REST controller API.
type Client struct {
	HTTPClient *http.Client
}

// NewClient creates a Client with sensible timeouts.
func NewClient() *Client {
	return &Client{
		HTTPClient: &http.Client{Timeout: 8 * time.Second},
	}
}

// Validate runs `mihomo -t -d <workDir> -f <configPath>` to verify config validity.
func (c *Client) Validate(ctx context.Context, binary, workDir, configPath string) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
	}
	args := []string{"-t"}
	if strings.TrimSpace(workDir) != "" {
		args = append(args, "-d", workDir)
	}
	args = append(args, "-f", configPath)

	cmd := exec.CommandContext(ctx, binary, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(err.Error(), "executable file not found") || strings.Contains(err.Error(), "no such file or directory") {
			return fmt.Errorf("mihomo binary %q not found (run `miko start` or `miko core install` first)", binary)
		}
		msg := strings.TrimSpace(string(output))
		if msg == "" {
			return fmt.Errorf("mihomo validation failed: %w", err)
		}
		return fmt.Errorf("mihomo validation failed: %s", msg)
	}
	return nil
}

// Version queries GET /version on the mihomo controller API.
func (c *Client) Version(ctx context.Context, apiURL, secret string) (VersionInfo, error) {
	var info VersionInfo
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(apiURL, "/")+"/version", nil)
	if err != nil {
		return info, err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return info, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return info, fmt.Errorf("mihomo API returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return info, fmt.Errorf("decode version response: %w", err)
	}
	return info, nil
}

// GetConfigs queries GET /configs on the mihomo controller API for live runtime values.
func (c *Client) GetConfigs(ctx context.Context, apiURL, secret string) (RuntimeConfig, error) {
	var rc RuntimeConfig
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(apiURL, "/")+"/configs", nil)
	if err != nil {
		return rc, err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return rc, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return rc, fmt.Errorf("mihomo API returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, &rc); err != nil {
		return rc, fmt.Errorf("decode configs response: %w", err)
	}
	return rc, nil
}

// GetPolicyGroups queries GET /proxies and returns available policy group names (Selector/Fallback/URLTest/LoadBalance).
func (c *Client) GetPolicyGroups(ctx context.Context, apiURL, secret string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(apiURL, "/")+"/proxies", nil)
	if err != nil {
		return nil, err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mihomo API returned %d", resp.StatusCode)
	}
	var parsed struct {
		Proxies map[string]struct {
			Type string `json:"type"`
		} `json:"proxies"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	var groups []string
	for name, info := range parsed.Proxies {
		if name == "GLOBAL" {
			continue
		}
		switch info.Type {
		case "Selector", "URLTest", "Fallback", "LoadBalance":
			groups = append(groups, name)
		}
	}
	return groups, nil
}

// GetHTTPProxyProviders returns the names of the running HTTP proxy providers.
func (c *Client) GetHTTPProxyProviders(ctx context.Context, apiURL, secret string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(apiURL, "/")+"/providers/proxies", nil)
	if err != nil {
		return nil, err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("list Mihomo proxy providers: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("list Mihomo proxy providers: HTTP %d", resp.StatusCode)
	}

	var parsed struct {
		Providers map[string]struct {
			VehicleType string `json:"vehicleType"`
		} `json:"providers"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode Mihomo proxy providers: %w", err)
	}
	var names []string
	for name, info := range parsed.Providers {
		if info.VehicleType == "HTTP" {
			names = append(names, name)
		}
	}
	return names, nil
}

// UpdateProxyProvider asks Mihomo to refresh a named provider.
func (c *Client) UpdateProxyProvider(ctx context.Context, apiURL, secret, name string) error {
	endpoint := strings.TrimRight(apiURL, "/") + "/providers/proxies/" + url.PathEscape(name)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, nil)
	if err != nil {
		return err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("update Mihomo proxy provider %q: HTTP %d", name, resp.StatusCode)
	}
	return nil
}

// Reload instructs a running mihomo instance to hot-reload targetConfigPath via PUT /configs?force=true.
func (c *Client) Reload(ctx context.Context, apiURL, secret, targetConfigPath string) error {
	absPath, err := filepath.Abs(targetConfigPath)
	if err != nil {
		absPath = targetConfigPath
	}
	payload, err := json.Marshal(map[string]string{"path": absPath})
	if err != nil {
		return err
	}
	url := strings.TrimRight(apiURL, "/") + "/configs?force=true"
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("reload request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("mihomo reload returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}
