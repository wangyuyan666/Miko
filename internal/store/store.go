package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/wangyuyan666/Miko/internal/config"
)

const (
	ProfileTypeLocal  = "local"
	ProfileTypeRemote = "remote"

	ProxyModeAuto   = "auto"
	ProxyModeProxy  = "proxy"
	ProxyModeDirect = "direct"
)

var validNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// Profile represents a managed mihomo configuration source.
type Profile struct {
	Name            string    `json:"name"`
	Type            string    `json:"type"`
	Source          string    `json:"source"`
	ProxyMode       string    `json:"proxy_mode,omitempty"`
	UserAgent       string    `json:"user_agent,omitempty"`
	AutoUpdateHours int       `json:"auto_update_hours,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
	Size            int64     `json:"size"`
	Hash            string    `json:"hash"`
	LastError       string    `json:"last_error,omitempty"`
}

// State holds the persisted profile registry and active selection.
type State struct {
	ActiveProfile string            `json:"active_profile"`
	Profiles      []Profile         `json:"profiles"`
	RuleNotes     map[string]string `json:"rule_notes,omitempty"`
	UpdatedAt     time.Time         `json:"updated_at"`
}

// Backup represents a saved snapshot of the applied target config.
type Backup struct {
	ID          string    `json:"id"`
	Filename    string    `json:"filename"`
	ProfileName string    `json:"profile_name"`
	CreatedAt   time.Time `json:"created_at"`
	Size        int64     `json:"size"`
}

// Store manages miko's on-disk directory structure.
type Store struct {
	Root string
}

// New creates a Store rooted at dataDir and ensures required subdirectories exist.
func New(dataDir string) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = config.DefaultDataDir()
	}
	s := &Store{Root: config.ExpandPath(dataDir)}
	for _, dir := range []string{s.Root, s.ProfilesDir(), s.BackupsDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create dir %s: %w", dir, err)
		}
	}
	return s, nil
}

func (s *Store) SettingsPath() string { return filepath.Join(s.Root, "settings.json") }
func (s *Store) StatePath() string    { return filepath.Join(s.Root, "state.json") }
func (s *Store) OverridePath() string { return filepath.Join(s.Root, "override.yaml") }
func (s *Store) ProfilesDir() string  { return filepath.Join(s.Root, "profiles") }
func (s *Store) BackupsDir() string   { return filepath.Join(s.Root, "backups") }

func (s *Store) ProfilePath(name string) string {
	return filepath.Join(s.ProfilesDir(), name+".yaml")
}

func (s *Store) BackupPath(id string) string {
	name := strings.TrimSuffix(id, ".yaml")
	return filepath.Join(s.BackupsDir(), name+".yaml")
}

// ValidateName checks that a profile name is safe for filenames and URLs.
func ValidateName(name string) error {
	if !validNameRe.MatchString(name) {
		return fmt.Errorf("invalid profile name %q: use 1-64 chars of [a-zA-Z0-9._-], starting with letter or digit", name)
	}
	return nil
}

// LoadSettings reads settings.json or returns defaults if not yet created.
func (s *Store) LoadSettings() (config.Settings, error) {
	cfg := config.DefaultSettings()
	data, err := os.ReadFile(s.SettingsPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg.Normalize()
			return cfg, nil
		}
		return cfg, fmt.Errorf("read settings: %w", err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse settings: %w", err)
	}
	cfg.Normalize()
	return cfg, nil
}

// SaveSettings writes settings.json atomically.
func (s *Store) SaveSettings(cfg config.Settings) error {
	cfg.Normalize()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(s.SettingsPath(), append(data, '\n'), 0o644)
}

// LoadState reads state.json or returns an empty State if missing.
func (s *Store) LoadState() (State, error) {
	var st State
	data, err := os.ReadFile(s.StatePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return State{Profiles: []Profile{}}, nil
		}
		return st, fmt.Errorf("read state: %w", err)
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("parse state: %w", err)
	}
	if st.Profiles == nil {
		st.Profiles = []Profile{}
	}
	return st, nil
}

// SaveState writes state.json atomically.
func (s *Store) SaveState(st State) error {
	st.UpdatedAt = time.Now()
	if st.Profiles == nil {
		st.Profiles = []Profile{}
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(s.StatePath(), append(data, '\n'), 0o644)
}

// ReadProfileContent reads the raw YAML content of a stored profile.
func (s *Store) ReadProfileContent(name string) ([]byte, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	return os.ReadFile(s.ProfilePath(name))
}

// WriteProfileContent saves raw YAML for a profile and returns its size and sha256 prefix.
func (s *Store) WriteProfileContent(name string, content []byte) (int64, string, error) {
	if err := ValidateName(name); err != nil {
		return 0, "", err
	}
	if err := WriteFileAtomic(s.ProfilePath(name), content, 0o644); err != nil {
		return 0, "", err
	}
	sum := sha256.Sum256(content)
	return int64(len(content)), hex.EncodeToString(sum[:8]), nil
}

// DeleteProfileContent removes the stored YAML file for a profile.
func (s *Store) DeleteProfileContent(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	err := os.Remove(s.ProfilePath(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ReadOverride reads override.yaml, returning empty bytes if not present.
func (s *Store) ReadOverride() ([]byte, error) {
	data, err := os.ReadFile(s.OverridePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// WriteOverride saves override.yaml atomically.
func (s *Store) WriteOverride(content []byte) error {
	return WriteFileAtomic(s.OverridePath(), content, 0o644)
}

// CreateBackup snapshots data into backups/ and prunes older entries beyond maxBackups.
func (s *Store) CreateBackup(profileName string, data []byte, maxBackups int) (Backup, error) {
	if profileName == "" {
		profileName = "manual"
	}
	ts := time.Now().Format("20060102-150405.000")
	id := fmt.Sprintf("%s-%s", ts, profileName)
	filename := id + ".yaml"
	fullPath := filepath.Join(s.BackupsDir(), filename)
	if err := WriteFileAtomic(fullPath, data, 0o644); err != nil {
		return Backup{}, err
	}
	if maxBackups > 0 {
		_ = s.pruneBackups(maxBackups)
	}
	return Backup{
		ID:          id,
		Filename:    filename,
		ProfileName: profileName,
		CreatedAt:   time.Now(),
		Size:        int64(len(data)),
	}, nil
}

// ListBackups returns backups sorted newest first.
func (s *Store) ListBackups() ([]Backup, error) {
	entries, err := os.ReadDir(s.BackupsDir())
	if err != nil {
		return nil, err
	}
	backups := make([]Backup, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".yaml")
		profileName := parseBackupProfile(id)
		backups = append(backups, Backup{
			ID:          id,
			Filename:    e.Name(),
			ProfileName: profileName,
			CreatedAt:   info.ModTime(),
			Size:        info.Size(),
		})
	}
	sort.Slice(backups, func(i, j int) bool {
		return backups[i].ID > backups[j].ID
	})
	return backups, nil
}

// ReadBackup reads the content of a backup by ID.
func (s *Store) ReadBackup(id string) ([]byte, error) {
	clean := filepath.Base(strings.TrimSuffix(id, ".yaml"))
	if clean == "." || clean == ".." || clean == "" {
		return nil, fmt.Errorf("invalid backup id %q", id)
	}
	return os.ReadFile(s.BackupPath(clean))
}

// DeleteBackup removes a backup file by ID.
func (s *Store) DeleteBackup(id string) error {
	clean := filepath.Base(strings.TrimSuffix(id, ".yaml"))
	if clean == "." || clean == ".." || clean == "" {
		return fmt.Errorf("invalid backup id %q", id)
	}
	if err := os.Remove(s.BackupPath(clean)); err != nil {
		return fmt.Errorf("delete backup %q: %w", id, err)
	}
	return nil
}

func (s *Store) pruneBackups(maxBackups int) error {
	backups, err := s.ListBackups()
	if err != nil || len(backups) <= maxBackups {
		return err
	}
	for _, b := range backups[maxBackups:] {
		_ = os.Remove(filepath.Join(s.BackupsDir(), b.Filename))
	}
	return nil
}

func parseBackupProfile(id string) string {
	// Format: YYYYMMDD-HHMMSS.mmm-<profile>
	parts := strings.SplitN(id, "-", 3)
	if len(parts) == 3 {
		return parts[2]
	}
	return "unknown"
}

// WriteFileAtomic writes data to a temporary file in the same directory and renames it into place.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".miko-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp file to %s: %w", path, err)
	}
	cleanup = false
	return nil
}
