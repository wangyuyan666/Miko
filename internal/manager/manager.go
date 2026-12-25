package manager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wangyuyan666/Miko/internal/config"
	"github.com/wangyuyan666/Miko/internal/merge"
	"github.com/wangyuyan666/Miko/internal/mihomo"
	"github.com/wangyuyan666/Miko/internal/store"
)

// Manager orchestrates profile storage, merging, validation, backups, and mihomo hot-reload.
type Manager struct {
	Store           *store.Store
	Mihomo          *mihomo.Client
	SkipSystemHooks bool
	mu              sync.Mutex
}

// New creates a Manager backed by dataDir.
func New(dataDir string) (*Manager, error) {
	st, err := store.New(dataDir)
	if err != nil {
		return nil, err
	}
	return &Manager{
		Store:  st,
		Mihomo: mihomo.NewClient(),
	}, nil
}

// StatusInfo summarizes the current state of miko and mihomo.
type StatusInfo struct {
	MikoVersion   string          `json:"miko_version,omitempty"`
	DataDir       string          `json:"data_dir"`
	ActiveProfile  string          `json:"active_profile"`
	ProfileCount   int             `json:"profile_count"`
	BackupCount    int             `json:"backup_count"`
	TargetConfig   string          `json:"target_config"`
	TargetExists   bool            `json:"target_exists"`
	TargetModTime  *time.Time      `json:"target_mod_time,omitempty"`
	MihomoOnline   bool            `json:"mihomo_online"`
	MihomoVersion  string          `json:"mihomo_version,omitempty"`
	MihomoError    string          `json:"mihomo_error,omitempty"`
	WebUIURL       string          `json:"webui_url"`
	Settings       config.Settings `json:"settings"`
}

// ApplyResult describes the outcome of applying a config to target_config.
type ApplyResult struct {
	ProfileName   string `json:"profile_name"`
	TargetConfig  string `json:"target_config"`
	BackupID      string `json:"backup_id,omitempty"`
	Validated     bool   `json:"validated"`
	Reloaded      bool   `json:"reloaded"`
	ReloadWarning string `json:"reload_warning,omitempty"`
}

// AddProfileInput defines parameters for adding a new local or remote profile.
type AddProfileInput struct {
	Name            string `json:"name"`
	Type            string `json:"type"`   // "local" or "remote" (auto-detected if empty)
	Source          string `json:"source"` // URL or local file path
	Content         string `json:"content"`
	ProxyMode       string `json:"proxy_mode"`
	UserAgent       string `json:"user_agent"`
	AutoUpdateHours int    `json:"auto_update_hours"`
	Activate        bool   `json:"activate"`
}

// ReplaceProfileInput defines parameters for replacing an existing profile's content or source.
type ReplaceProfileInput struct {
	Name            string `json:"name"`
	Type            string `json:"type"`
	Source          string `json:"source"`
	Content         string `json:"content"`
	ProxyMode       string `json:"proxy_mode"`
	UserAgent       string `json:"user_agent"`
	AutoUpdateHours *int   `json:"auto_update_hours,omitempty"`
	Apply           bool   `json:"apply"`
}

// UpdateResult reports the result of updating a single profile.
type UpdateResult struct {
	Profile store.Profile `json:"profile"`
	Changed bool          `json:"changed"`
	Applied *ApplyResult  `json:"applied,omitempty"`
	Error   string        `json:"error,omitempty"`
}

// SubscriptionUpdateResult reports the outcome of refreshing HTTP proxy providers.
type SubscriptionUpdateResult struct {
	Updated int      `json:"updated"`
	Failed  []string `json:"failed,omitempty"`
}

// Status returns overall miko + mihomo status.
func (m *Manager) Status(ctx context.Context) (StatusInfo, error) {
	m.mu.Lock()
	cfg, err := m.Store.LoadSettings()
	if err != nil {
		m.mu.Unlock()
		return StatusInfo{}, err
	}
	st, err := m.Store.LoadState()
	if err != nil {
		m.mu.Unlock()
		return StatusInfo{}, err
	}
	backups, _ := m.Store.ListBackups()
	m.mu.Unlock()

	info := StatusInfo{
		DataDir:       m.Store.Root,
		ActiveProfile: st.ActiveProfile,
		ProfileCount:  len(st.Profiles),
		BackupCount:   len(backups),
		TargetConfig:  cfg.TargetConfig,
		WebUIURL:      cfg.WebUIURL,
		Settings:      cfg,
	}

	if fi, err := os.Stat(cfg.TargetConfig); err == nil {
		info.TargetExists = true
		mt := fi.ModTime()
		info.TargetModTime = &mt
	}

	vctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if ver, err := m.Mihomo.Version(vctx, cfg.APIURL, cfg.Secret); err == nil {
		info.MihomoOnline = true
		info.MihomoVersion = ver.Version
	} else {
		info.MihomoOnline = false
		info.MihomoError = err.Error()
	}

	return info, nil
}

// ListProfiles returns the active profile name and all managed profiles.
func (m *Manager) ListProfiles() (string, []store.Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.Store.LoadState()
	if err != nil {
		return "", nil, err
	}
	return st.ActiveProfile, st.Profiles, nil
}

// GetProfile returns a profile's metadata and raw YAML content.
func (m *Manager) GetProfile(name string) (store.Profile, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.Store.LoadState()
	if err != nil {
		return store.Profile{}, nil, err
	}
	idx := findProfileIndex(st.Profiles, name)
	if idx < 0 {
		return store.Profile{}, nil, fmt.Errorf("profile %q not found", name)
	}
	raw, err := m.Store.ReadProfileContent(name)
	if err != nil {
		return store.Profile{}, nil, err
	}
	return st.Profiles[idx], raw, nil
}

// AddProfile creates a new local or remote profile and optionally activates it.
func (m *Manager) AddProfile(ctx context.Context, in AddProfileInput) (store.Profile, *ApplyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := store.ValidateName(in.Name); err != nil {
		return store.Profile{}, nil, err
	}
	cfg, err := m.Store.LoadSettings()
	if err != nil {
		return store.Profile{}, nil, err
	}
	st, err := m.Store.LoadState()
	if err != nil {
		return store.Profile{}, nil, err
	}
	if findProfileIndex(st.Profiles, in.Name) >= 0 {
		return store.Profile{}, nil, fmt.Errorf("profile %q already exists (use replace to overwrite)", in.Name)
	}

	pType := normalizeProfileType(in.Type, in.Source)
	proxyMode := normalizeProxyMode(in.ProxyMode)

	var content []byte
	var src string
	switch pType {
	case store.ProfileTypeRemote:
		src = strings.TrimSpace(in.Source)
		if !isHTTPURL(src) {
			return store.Profile{}, nil, fmt.Errorf("remote profile requires an http(s) URL")
		}
		ua := firstNonEmpty(in.UserAgent, cfg.UserAgent)
		content, err = fetchRemote(ctx, src, cfg.ProxyURL, proxyMode, ua)
		if err != nil {
			return store.Profile{}, nil, fmt.Errorf("fetch remote profile: %w", err)
		}
	case store.ProfileTypeLocal:
		if strings.TrimSpace(in.Content) != "" {
			content = []byte(in.Content)
			src = strings.TrimSpace(in.Source)
		} else if strings.TrimSpace(in.Source) != "" {
			absPath, err := filepath.Abs(config.ExpandPath(in.Source))
			if err != nil {
				absPath = config.ExpandPath(in.Source)
			}
			content, err = os.ReadFile(absPath)
			if err != nil {
				return store.Profile{}, nil, fmt.Errorf("read local file %s: %w", absPath, err)
			}
			src = absPath
		} else {
			return store.Profile{}, nil, fmt.Errorf("local profile requires either a file path or YAML content")
		}
	default:
		return store.Profile{}, nil, fmt.Errorf("unsupported profile type %q", pType)
	}

	if err := merge.ValidateYAMLSyntax(content, false); err != nil {
		return store.Profile{}, nil, fmt.Errorf("profile YAML invalid: %w", err)
	}

	size, hash, err := m.Store.WriteProfileContent(in.Name, content)
	if err != nil {
		return store.Profile{}, nil, err
	}

	prof := store.Profile{
		Name:            in.Name,
		Type:            pType,
		Source:          src,
		ProxyMode:       proxyMode,
		UserAgent:       strings.TrimSpace(in.UserAgent),
		AutoUpdateHours: in.AutoUpdateHours,
		UpdatedAt:       time.Now(),
		Size:            size,
		Hash:            hash,
	}
	st.Profiles = append(st.Profiles, prof)
	if err := m.Store.SaveState(st); err != nil {
		return store.Profile{}, nil, err
	}

	var applied *ApplyResult
	if in.Activate {
		res, err := m.applyLocked(ctx, cfg, &st, in.Name)
		if err != nil {
			return prof, nil, err
		}
		applied = &res
	}
	return prof, applied, nil
}

// UseProfile activates the named profile by running the full merge -> validate -> backup -> write -> reload pipeline.
func (m *Manager) UseProfile(ctx context.Context, name string) (ApplyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg, err := m.Store.LoadSettings()
	if err != nil {
		return ApplyResult{}, err
	}
	st, err := m.Store.LoadState()
	if err != nil {
		return ApplyResult{}, err
	}
	if findProfileIndex(st.Profiles, name) < 0 {
		return ApplyResult{}, fmt.Errorf("profile %q not found", name)
	}
	return m.applyLocked(ctx, cfg, &st, name)
}

// UpdateProfile refreshes a remote profile (or re-reads a local profile from its source path).
// If name is empty, updates the active profile.
func (m *Manager) UpdateProfile(ctx context.Context, name string) (UpdateResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg, err := m.Store.LoadSettings()
	if err != nil {
		return UpdateResult{}, err
	}
	st, err := m.Store.LoadState()
	if err != nil {
		return UpdateResult{}, err
	}
	if strings.TrimSpace(name) == "" {
		name = st.ActiveProfile
	}
	if name == "" {
		return UpdateResult{}, fmt.Errorf("no profile specified and no active profile set")
	}
	return m.updateOneLocked(ctx, cfg, &st, name)
}

// UpdateProfileSubscriptions refreshes HTTP proxy providers for the active profile.
func (m *Manager) UpdateProfileSubscriptions(ctx context.Context, name string) (SubscriptionUpdateResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.Store.LoadState()
	if err != nil {
		return SubscriptionUpdateResult{}, err
	}
	if name == "" || name != st.ActiveProfile {
		return SubscriptionUpdateResult{}, fmt.Errorf("activate profile %q before updating its subscriptions", name)
	}
	cfg, err := m.Store.LoadSettings()
	if err != nil {
		return SubscriptionUpdateResult{}, err
	}
	providers, err := m.Mihomo.GetHTTPProxyProviders(ctx, cfg.APIURL, cfg.Secret)
	if err != nil {
		return SubscriptionUpdateResult{}, err
	}

	var result SubscriptionUpdateResult
	for _, provider := range providers {
		if err := m.Mihomo.UpdateProxyProvider(ctx, cfg.APIURL, cfg.Secret, provider); err != nil {
			result.Failed = append(result.Failed, provider)
		} else {
			result.Updated++
		}
	}
	return result, nil
}

// UpdateAllRemote refreshes every remote profile.
func (m *Manager) UpdateAllRemote(ctx context.Context) ([]UpdateResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg, err := m.Store.LoadSettings()
	if err != nil {
		return nil, err
	}
	st, err := m.Store.LoadState()
	if err != nil {
		return nil, err
	}

	var results []UpdateResult
	for _, p := range st.Profiles {
		if p.Type != store.ProfileTypeRemote {
			continue
		}
		res, err := m.updateOneLocked(ctx, cfg, &st, p.Name)
		if err != nil {
			res.Profile = p
			res.Error = err.Error()
		}
		results = append(results, res)
	}
	return results, nil
}

func (m *Manager) updateOneLocked(ctx context.Context, cfg config.Settings, st *store.State, name string) (UpdateResult, error) {
	idx := findProfileIndex(st.Profiles, name)
	if idx < 0 {
		return UpdateResult{}, fmt.Errorf("profile %q not found", name)
	}
	p := st.Profiles[idx]
	oldHash := p.Hash

	var content []byte
	var err error
	switch p.Type {
	case store.ProfileTypeRemote:
		ua := firstNonEmpty(p.UserAgent, cfg.UserAgent)
		content, err = fetchRemote(ctx, p.Source, cfg.ProxyURL, normalizeProxyMode(p.ProxyMode), ua)
	case store.ProfileTypeLocal:
		if strings.TrimSpace(p.Source) == "" {
			return UpdateResult{Profile: p}, fmt.Errorf("local profile %q has no source file path to sync from (use replace instead)", name)
		}
		content, err = os.ReadFile(p.Source)
	default:
		err = fmt.Errorf("unsupported profile type %q", p.Type)
	}
	if err != nil {
		p.LastError = err.Error()
		st.Profiles[idx] = p
		_ = m.Store.SaveState(*st)
		return UpdateResult{Profile: p, Error: err.Error()}, err
	}

	if err := merge.ValidateYAMLSyntax(content, false); err != nil {
		p.LastError = err.Error()
		st.Profiles[idx] = p
		_ = m.Store.SaveState(*st)
		return UpdateResult{Profile: p, Error: err.Error()}, fmt.Errorf("updated YAML invalid: %w", err)
	}

	size, hash, err := m.Store.WriteProfileContent(name, content)
	if err != nil {
		return UpdateResult{Profile: p}, err
	}
	p.Size = size
	p.Hash = hash
	p.UpdatedAt = time.Now()
	p.LastError = ""
	st.Profiles[idx] = p
	if err := m.Store.SaveState(*st); err != nil {
		return UpdateResult{Profile: p}, err
	}

	res := UpdateResult{
		Profile: p,
		Changed: hash != oldHash,
	}

	if st.ActiveProfile == name {
		applied, err := m.applyLocked(ctx, cfg, st, name)
		if err != nil {
			res.Error = err.Error()
			return res, err
		}
		res.Applied = &applied
	}
	return res, nil
}

// ReplaceProfile overwrites an existing profile's content and/or metadata.
func (m *Manager) ReplaceProfile(ctx context.Context, in ReplaceProfileInput) (store.Profile, *ApplyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg, err := m.Store.LoadSettings()
	if err != nil {
		return store.Profile{}, nil, err
	}
	st, err := m.Store.LoadState()
	if err != nil {
		return store.Profile{}, nil, err
	}
	idx := findProfileIndex(st.Profiles, in.Name)
	if idx < 0 {
		return store.Profile{}, nil, fmt.Errorf("profile %q not found", in.Name)
	}
	p := st.Profiles[idx]

	if strings.TrimSpace(in.ProxyMode) != "" {
		p.ProxyMode = normalizeProxyMode(in.ProxyMode)
	}
	if in.UserAgent != "" {
		p.UserAgent = strings.TrimSpace(in.UserAgent)
	}
	if in.AutoUpdateHours != nil {
		p.AutoUpdateHours = *in.AutoUpdateHours
	}

	var content []byte
	hasNewContent := false

	switch {
	case strings.TrimSpace(in.Content) != "":
		content = []byte(in.Content)
		hasNewContent = true
		if strings.TrimSpace(in.Type) != "" {
			p.Type = normalizeProfileType(in.Type, in.Source)
		}
		if strings.TrimSpace(in.Source) != "" {
			p.Source = strings.TrimSpace(in.Source)
		}
	case strings.TrimSpace(in.Source) != "":
		newType := normalizeProfileType(in.Type, in.Source)
		if newType == store.ProfileTypeRemote {
			src := strings.TrimSpace(in.Source)
			ua := firstNonEmpty(p.UserAgent, cfg.UserAgent)
			content, err = fetchRemote(ctx, src, cfg.ProxyURL, normalizeProxyMode(p.ProxyMode), ua)
			if err != nil {
				return store.Profile{}, nil, fmt.Errorf("fetch replacement URL: %w", err)
			}
			p.Type = store.ProfileTypeRemote
			p.Source = src
			hasNewContent = true
		} else {
			absPath, err := filepath.Abs(config.ExpandPath(in.Source))
			if err != nil {
				absPath = config.ExpandPath(in.Source)
			}
			content, err = os.ReadFile(absPath)
			if err != nil {
				return store.Profile{}, nil, fmt.Errorf("read replacement file %s: %w", absPath, err)
			}
			p.Type = store.ProfileTypeLocal
			p.Source = absPath
			hasNewContent = true
		}
	}

	if hasNewContent {
		if err := merge.ValidateYAMLSyntax(content, false); err != nil {
			return store.Profile{}, nil, fmt.Errorf("replacement YAML invalid: %w", err)
		}
		size, hash, err := m.Store.WriteProfileContent(in.Name, content)
		if err != nil {
			return store.Profile{}, nil, err
		}
		p.Size = size
		p.Hash = hash
		p.UpdatedAt = time.Now()
		p.LastError = ""
	}

	st.Profiles[idx] = p
	if err := m.Store.SaveState(st); err != nil {
		return store.Profile{}, nil, err
	}

	var applied *ApplyResult
	if in.Apply || (hasNewContent && st.ActiveProfile == in.Name) {
		res, err := m.applyLocked(ctx, cfg, &st, in.Name)
		if err != nil {
			return p, nil, err
		}
		applied = &res
	}
	return p, applied, nil
}

// RemoveProfile deletes a profile from disk and state.
func (m *Manager) RemoveProfile(name string, force bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.Store.LoadState()
	if err != nil {
		return err
	}
	idx := findProfileIndex(st.Profiles, name)
	if idx < 0 {
		return fmt.Errorf("profile %q not found", name)
	}
	if st.ActiveProfile == name && !force {
		return fmt.Errorf("profile %q is currently active; switch to another profile first or use --force", name)
	}
	if err := m.Store.DeleteProfileContent(name); err != nil {
		return err
	}
	st.Profiles = append(st.Profiles[:idx], st.Profiles[idx+1:]...)
	if st.ActiveProfile == name {
		st.ActiveProfile = ""
	}
	return m.Store.SaveState(st)
}

// ListBackups returns all saved config snapshots.
func (m *Manager) ListBackups() ([]store.Backup, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Store.ListBackups()
}

// GetBackupContent returns the YAML content of a backup.
func (m *Manager) GetBackupContent(id string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Store.ReadBackup(id)
}

// DeleteBackup removes a saved backup snapshot by ID.
func (m *Manager) DeleteBackup(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Store.DeleteBackup(id)
}

// Rollback restores a backup snapshot (newest if backupID is empty) to target_config and reloads mihomo.
func (m *Manager) Rollback(ctx context.Context, backupID string) (ApplyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg, err := m.Store.LoadSettings()
	if err != nil {
		return ApplyResult{}, err
	}
	if strings.TrimSpace(backupID) == "" {
		backups, err := m.Store.ListBackups()
		if err != nil {
			return ApplyResult{}, err
		}
		if len(backups) == 0 {
			return ApplyResult{}, fmt.Errorf("no backups available to rollback")
		}
		backupID = backups[0].ID
	}

	raw, err := m.Store.ReadBackup(backupID)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("read backup %q: %w", backupID, err)
	}
	return m.writeAndReloadLocked(ctx, cfg, "rollback-"+backupID, raw)
}

// GetOverride returns the current override.yaml content.
func (m *Manager) GetOverride() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Store.ReadOverride()
}

// GetTargetConfig returns the path and raw YAML content of the actual merged config.yaml running in Mihomo.
func (m *Manager) GetTargetConfig() (string, []byte, error) {
	m.mu.Lock()
	cfg, err := m.Store.LoadSettings()
	m.mu.Unlock()
	if err != nil {
		return "", nil, err
	}
	raw, err := os.ReadFile(cfg.TargetConfig)
	if err != nil {
		return cfg.TargetConfig, nil, fmt.Errorf("read active config %s: %w", cfg.TargetConfig, err)
	}
	return cfg.TargetConfig, raw, nil
}

// SaveOverride writes override.yaml and optionally re-applies the active profile.
func (m *Manager) SaveOverride(ctx context.Context, content []byte, applyNow bool) (*ApplyResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := merge.ValidateYAMLSyntax(content, true); err != nil {
		return nil, fmt.Errorf("invalid override YAML: %w", err)
	}
	if err := m.Store.WriteOverride(content); err != nil {
		return nil, err
	}
	if !applyNow {
		return nil, nil
	}
	cfg, err := m.Store.LoadSettings()
	if err != nil {
		return nil, err
	}
	st, err := m.Store.LoadState()
	if err != nil {
		return nil, err
	}
	if st.ActiveProfile == "" {
		return nil, nil
	}
	res, err := m.applyLocked(ctx, cfg, &st, st.ActiveProfile)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// GetSettings returns current miko settings.
func (m *Manager) GetSettings() (config.Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Store.LoadSettings()
}

// SaveSettings updates settings.json.
func (m *Manager) SaveSettings(cfg config.Settings) (config.Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg.Normalize()
	if err := m.Store.SaveSettings(cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// ReloadMihomo manually triggers PUT /configs?force=true for the current target_config.
func (m *Manager) ReloadMihomo(ctx context.Context) error {
	m.mu.Lock()
	cfg, err := m.Store.LoadSettings()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return m.Mihomo.Reload(ctx, cfg.APIURL, cfg.Secret, cfg.TargetConfig)
}

// StartAutoUpdater runs a background loop checking profiles with auto_update_hours > 0.
func (m *Manager) StartAutoUpdater(ctx context.Context, logf func(format string, args ...any)) {
	ticker := time.NewTicker(15 * time.Minute)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.checkAutoUpdates(ctx, logf)
			}
		}
	}()
}

func (m *Manager) checkAutoUpdates(ctx context.Context, logf func(format string, args ...any)) {
	_, profiles, err := m.ListProfiles()
	if err != nil {
		return
	}
	for _, p := range profiles {
		if p.Type != store.ProfileTypeRemote || p.AutoUpdateHours <= 0 {
			continue
		}
		if time.Since(p.UpdatedAt) < time.Duration(p.AutoUpdateHours)*time.Hour {
			continue
		}
		res, err := m.UpdateProfile(ctx, p.Name)
		if err != nil {
			if logf != nil {
				logf("auto-update %s failed: %v", p.Name, err)
			}
			continue
		}
		if logf != nil {
			logf("auto-updated %s (changed=%v)", p.Name, res.Changed)
		}
	}
}

func (m *Manager) applyLocked(ctx context.Context, cfg config.Settings, st *store.State, name string) (ApplyResult, error) {
	base, err := m.Store.ReadProfileContent(name)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("read profile %q: %w", name, err)
	}
	override, err := m.Store.ReadOverride()
	if err != nil {
		return ApplyResult{}, fmt.Errorf("read override: %w", err)
	}
	merged, err := merge.MergeYAML(base, override)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("merge override: %w", err)
	}

	defaults := buildControllerDefaults(cfg)
	merged, err = merge.EnsureDefaults(merged, defaults)
	if err != nil {
		return ApplyResult{}, fmt.Errorf("apply controller defaults: %w", err)
	}

	res, err := m.writeAndReloadLocked(ctx, cfg, name, merged)
	if err != nil {
		return ApplyResult{}, err
	}
	st.ActiveProfile = name
	if err := m.Store.SaveState(*st); err != nil {
		return res, err
	}
	return res, nil
}

func (m *Manager) writeAndReloadLocked(ctx context.Context, cfg config.Settings, label string, content []byte) (ApplyResult, error) {
	res := ApplyResult{
		ProfileName:  label,
		TargetConfig: cfg.TargetConfig,
	}

	if cfg.ValidateOnApply {
		tmpFile, err := os.CreateTemp(m.Store.Root, ".miko-validate-*.yaml")
		if err != nil {
			return res, fmt.Errorf("create validation temp file: %w", err)
		}
		tmpPath := tmpFile.Name()
		_, writeErr := tmpFile.Write(content)
		closeErr := tmpFile.Close()
		defer os.Remove(tmpPath)
		if writeErr != nil {
			return res, writeErr
		}
		if closeErr != nil {
			return res, closeErr
		}
		if err := m.Mihomo.Validate(ctx, cfg.MihomoBinary, cfg.WorkDir, tmpPath); err != nil {
			return res, err
		}
		res.Validated = true
	}

	if existing, err := os.ReadFile(cfg.TargetConfig); err == nil && len(existing) > 0 {
		if b, err := m.Store.CreateBackup(label, existing, cfg.MaxBackups); err == nil {
			res.BackupID = b.ID
		}
	}

	if err := store.WriteFileAtomic(cfg.TargetConfig, content, 0o644); err != nil {
		return res, fmt.Errorf("write target config %s: %w", cfg.TargetConfig, err)
	}

	if cfg.ReloadOnApply {
		if err := m.Mihomo.Reload(ctx, cfg.APIURL, cfg.Secret, cfg.TargetConfig); err != nil {
			res.Reloaded = false
			res.ReloadWarning = err.Error()
		} else {
			res.Reloaded = true
		}
	}
	return res, nil
}

func fetchRemote(ctx context.Context, rawURL, proxyURL, proxyMode, userAgent string) ([]byte, error) {
	doFetch := func(useProxy string) ([]byte, error) {
		transport := &http.Transport{
			Proxy: http.ProxyFromEnvironment,
		}
		if useProxy == "direct" {
			transport.Proxy = nil
		} else if useProxy != "" {
			parsed, err := url.Parse(useProxy)
			if err != nil {
				return nil, fmt.Errorf("invalid proxy_url %q: %w", useProxy, err)
			}
			transport.Proxy = http.ProxyURL(parsed)
		}
		client := &http.Client{
			Transport: transport,
			Timeout:   25 * time.Second,
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		if userAgent != "" {
			req.Header.Set("User-Agent", userAgent)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()

		data, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20)) // 20 MiB cap
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			snippet := strings.TrimSpace(string(data))
			if len(snippet) > 200 {
				snippet = snippet[:200]
			}
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
		}
		return data, nil
	}

	switch proxyMode {
	case store.ProxyModeProxy:
		if strings.TrimSpace(proxyURL) == "" {
			return nil, errors.New("proxy_mode is 'proxy' but settings.proxy_url is empty")
		}
		return doFetch(proxyURL)
	case store.ProxyModeDirect:
		return doFetch("direct")
	default: // auto: try configured proxy first (if set), fallback to direct
		if strings.TrimSpace(proxyURL) != "" {
			data, err := doFetch(proxyURL)
			if err == nil {
				return data, nil
			}
			directData, directErr := doFetch("direct")
			if directErr == nil {
				return directData, nil
			}
			return nil, fmt.Errorf("via proxy (%v); direct fallback (%v)", err, directErr)
		}
		return doFetch("direct")
	}
}

func findProfileIndex(profiles []store.Profile, name string) int {
	for i, p := range profiles {
		if p.Name == name {
			return i
		}
	}
	return -1
}

func isHTTPURL(s string) bool {
	ls := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(ls, "http://") || strings.HasPrefix(ls, "https://")
}

func normalizeProfileType(explicit, source string) string {
	switch strings.ToLower(strings.TrimSpace(explicit)) {
	case store.ProfileTypeRemote:
		return store.ProfileTypeRemote
	case store.ProfileTypeLocal:
		return store.ProfileTypeLocal
	default:
		if isHTTPURL(source) {
			return store.ProfileTypeRemote
		}
		return store.ProfileTypeLocal
	}
}

func normalizeProxyMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case store.ProxyModeProxy:
		return store.ProxyModeProxy
	case store.ProxyModeDirect:
		return store.ProxyModeDirect
	default:
		return store.ProxyModeAuto
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func buildControllerDefaults(cfg config.Settings) map[string]any {
	defaults := map[string]any{}
	if u, err := url.Parse(cfg.APIURL); err == nil && u.Host != "" {
		defaults["external-controller"] = u.Host
	}
	if strings.TrimSpace(cfg.Secret) != "" {
		defaults["secret"] = cfg.Secret
	}
	uiDir := filepath.Join(cfg.WorkDir, "ui")
	if fi, err := os.Stat(uiDir); err == nil && fi.IsDir() {
		defaults["external-ui"] = "ui"
	}
	return defaults
}
