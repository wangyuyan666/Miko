package server

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/wangyuyan666/Miko/internal/config"
	"github.com/wangyuyan666/Miko/internal/manager"
)

//go:embed web/*
var webFS embed.FS

// Server exposes miko's JSON API and embedded Web UI.
type Server struct {
	mgr     *manager.Manager
	version string
	mux     *http.ServeMux
}

// New creates a configured Server.
func New(mgr *manager.Manager, version string) (*Server, error) {
	s := &Server{
		mgr:     mgr,
		version: version,
		mux:     http.NewServeMux(),
	}
	if err := s.registerRoutes(); err != nil {
		return nil, err
	}
	return s, nil
}

// Handler returns the root http.Handler.
func (s *Server) Handler() http.Handler {
	return s.mux
}

// ListenAndServe starts the HTTP server and graceful shutdown on ctx cancel.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	s.mgr.StartAutoUpdater(ctx, log.Printf)

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           s.mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("miko web UI listening on http://%s", addr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutCtx)
	case err := <-errCh:
		return err
	}
}

func (s *Server) registerRoutes() error {
	s.mux.HandleFunc("GET /api/status", s.handleStatus)
	s.mux.HandleFunc("GET /api/active-config", s.handleGetActiveConfig)

	s.mux.HandleFunc("GET /api/profiles", s.handleListProfiles)
	s.mux.HandleFunc("POST /api/profiles", s.handleAddProfile)
	s.mux.HandleFunc("POST /api/profiles/update-all", s.handleUpdateAll)
	s.mux.HandleFunc("GET /api/profiles/{name}", s.handleGetProfile)
	s.mux.HandleFunc("PUT /api/profiles/{name}", s.handleReplaceProfile)
	s.mux.HandleFunc("DELETE /api/profiles/{name}", s.handleDeleteProfile)
	s.mux.HandleFunc("POST /api/profiles/{name}/use", s.handleUseProfile)
	s.mux.HandleFunc("POST /api/profiles/{name}/update", s.handleUpdateProfile)
	s.mux.HandleFunc("POST /api/profiles/{name}/subscriptions/update", s.handleUpdateProfileSubscriptions)

	s.mux.HandleFunc("GET /api/backups", s.handleListBackups)
	s.mux.HandleFunc("GET /api/backups/{id}", s.handleGetBackup)
	s.mux.HandleFunc("DELETE /api/backups/{id}", s.handleDeleteBackup)
	s.mux.HandleFunc("POST /api/backups/{id}/rollback", s.handleRollback)

	s.mux.HandleFunc("GET /api/override", s.handleGetOverride)
	s.mux.HandleFunc("PUT /api/override", s.handleSaveOverride)

	s.mux.HandleFunc("GET /api/toggles", s.handleGetToggles)
	s.mux.HandleFunc("PUT /api/toggles", s.handlePutToggles)

	s.mux.HandleFunc("GET /api/rules", s.handleGetRules)
	s.mux.HandleFunc("POST /api/rules", s.handleAddRule)
	s.mux.HandleFunc("DELETE /api/rules", s.handleDeleteRule)

	s.mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/settings", s.handleSaveSettings)

	s.mux.HandleFunc("POST /api/reload", s.handleReload)

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		return fmt.Errorf("embed web fs: %w", err)
	}
	fileServer := http.FileServer(http.FS(sub))
	s.mux.Handle("GET /", fileServer)
	return nil
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	info, err := s.mgr.Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	info.MikoVersion = s.version
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleGetActiveConfig(w http.ResponseWriter, r *http.Request) {
	path, raw, err := s.mgr.GetTargetConfig()
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    path,
		"content": string(raw),
	})
}

func (s *Server) handleListProfiles(w http.ResponseWriter, r *http.Request) {
	active, profiles, err := s.mgr.ListProfiles()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active_profile": active,
		"profiles":       profiles,
	})
}

func (s *Server) handleAddProfile(w http.ResponseWriter, r *http.Request) {
	var in manager.AddProfileInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	prof, applied, err := s.mgr.AddProfile(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"profile": prof,
		"applied": applied,
	})
}

func (s *Server) handleGetProfile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	prof, raw, err := s.mgr.GetProfile(name)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"profile": prof,
		"content": string(raw),
	})
}

func (s *Server) handleReplaceProfile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var in manager.ReplaceProfileInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	in.Name = name
	prof, applied, err := s.mgr.ReplaceProfile(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"profile": prof,
		"applied": applied,
	})
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	force := r.URL.Query().Get("force") == "true"
	if err := s.mgr.RemoveProfile(name, force); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": name})
}

func (s *Server) handleUseProfile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	res, err := s.mgr.UseProfile(r.Context(), name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	res, err := s.mgr.UpdateProfile(r.Context(), name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUpdateProfileSubscriptions(w http.ResponseWriter, r *http.Request) {
	res, err := s.mgr.UpdateProfileSubscriptions(r.Context(), r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUpdateAll(w http.ResponseWriter, r *http.Request) {
	results, err := s.mgr.UpdateAllRemote(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	backups, err := s.mgr.ListBackups()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": backups})
}

func (s *Server) handleGetBackup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	raw, err := s.mgr.GetBackupContent(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      id,
		"content": string(raw),
	})
}

func (s *Server) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.mgr.DeleteBackup(id); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "latest" {
		id = ""
	}
	res, err := s.mgr.Rollback(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetOverride(w http.ResponseWriter, r *http.Request) {
	raw, err := s.mgr.GetOverride()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"content": string(raw)})
}

func (s *Server) handleSaveOverride(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Content string `json:"content"`
		Apply   bool   `json:"apply"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	applied, err := s.mgr.SaveOverride(r.Context(), []byte(body.Content), body.Apply)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"saved":   true,
		"applied": applied,
	})
}

func (s *Server) handleGetToggles(w http.ResponseWriter, r *http.Request) {
	toggles, err := s.mgr.GetQuickToggles()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, toggles)
}

func (s *Server) handlePutToggles(w http.ResponseWriter, r *http.Request) {
	var patch manager.TogglePatch
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	res, err := s.mgr.ApplyQuickToggles(r.Context(), patch)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetRules(w http.ResponseWriter, r *http.Request) {
	info, err := s.mgr.GetLocalRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleAddRule(w http.ResponseWriter, r *http.Request) {
	var in manager.AddLocalRuleInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	res, err := s.mgr.AddLocalRule(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Rule string `json:"rule"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	res, err := s.mgr.DeleteLocalRule(r.Context(), body.Rule)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.mgr.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	var cfg config.Settings
	if err := decodeJSON(r, &cfg); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.mgr.SaveSettings(cfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleReload(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.ReloadMihomo(r.Context()); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reloaded": true})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 20<<20))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	msg := strings.TrimSpace(err.Error())
	writeJSON(w, status, map[string]string{"error": msg})
}
