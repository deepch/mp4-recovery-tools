// Package httpapi is the browser service. Repairs keep running after the
// client that created the job disconnects.
package httpapi

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/deepch/mp4-recovery-tools/internal/identify"
	"github.com/deepch/mp4-recovery-tools/internal/job"
	"github.com/deepch/mp4-recovery-tools/internal/report"
)

//go:embed web/ui
var uiFS embed.FS

// Config is the process environment, with defaults filled in by FromEnv.
type Config struct {
	Addr           string
	Dir            string
	MaxBytes       int64
	Workers        int
	TTL            time.Duration
	Shutdown       time.Duration
	AllowLocalPath bool
	// Shell is the value of shell in GET /v1/meta. Empty means server.
	Shell string
}

// FromEnv reads MP4RECOVER_* variables.
func FromEnv() Config {
	cfg := Config{
		Addr:     env("MP4RECOVER_ADDR", ":8080"),
		Dir:      env("MP4RECOVER_DIR", filepath.Join(os.TempDir(), "mp4recover")),
		MaxBytes: 1 << 31,
		Workers:  1,
		TTL:      24 * time.Hour,
		Shutdown: 30 * time.Second,
	}
	if v := os.Getenv("MP4RECOVER_MAX_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.MaxBytes = n
		}
	}
	if v := os.Getenv("MP4RECOVER_WORKERS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.Workers = n
		}
	}
	if v := os.Getenv("MP4RECOVER_TTL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			cfg.TTL = d
		}
	}
	if v := os.Getenv("MP4RECOVER_SHUTDOWN"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			cfg.Shutdown = d
		}
	}
	switch strings.ToLower(os.Getenv("MP4RECOVER_ALLOW_LOCAL_PATH")) {
	case "1", "true":
		cfg.AllowLocalPath = true
	}
	return cfg
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// Server is the HTTP front of the repair engine.
type Server struct {
	cfg   Config
	store *job.Store
	mux   *http.ServeMux
	http  *http.Server
}

// New opens the job directory and the routes. It does not listen.
func New(cfg Config) (*Server, error) {
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = 1 << 31
	}
	if cfg.Workers <= 0 {
		cfg.Workers = 1
	}
	if cfg.TTL <= 0 {
		cfg.TTL = 24 * time.Hour
	}
	if cfg.Shutdown <= 0 {
		cfg.Shutdown = 30 * time.Second
	}
	if cfg.Addr == "" {
		cfg.Addr = ":8080"
	}
	if cfg.Dir == "" {
		return nil, errors.New("job directory is empty")
	}
	st, err := job.Open(cfg.Dir, cfg.Workers, cfg.TTL)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, store: st, mux: http.NewServeMux()}
	s.routes()
	s.http = &http.Server{Addr: cfg.Addr, Handler: s.mux}
	return s, nil
}

// Handler is the service mux, for tests.
func (s *Server) Handler() http.Handler { return s.mux }

// ListenAndServe binds Addr.
func (s *Server) ListenAndServe() error { return s.http.ListenAndServe() }

// Serve accepts connections on ln. The desktop process listens on 127.0.0.1:0.
func (s *Server) Serve(ln net.Listener) error { return s.http.Serve(ln) }

// Shutdown stops new requests and running repairs.
func (s *Server) Shutdown(ctx context.Context) error {
	err := s.http.Shutdown(ctx)
	s.store.Close()
	return err
}

// Close stops repairs. Tests use this instead of Shutdown.
func (s *Server) Close() { s.store.Close() }

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})
	s.mux.HandleFunc("GET /v1/meta", s.meta)
	s.mux.HandleFunc("POST /v1/jobs", s.postJob)
	s.mux.HandleFunc("GET /v1/jobs/{id}", s.getJob)
	s.mux.HandleFunc("GET /v1/jobs/{id}/output", s.getOutput)
	s.mux.HandleFunc("POST /v1/jobs/{id}/save", s.saveJob)
	s.mux.HandleFunc("DELETE /v1/jobs/{id}", s.deleteJob)
	sub, err := fs.Sub(uiFS, "web/ui")
	if err != nil {
		panic(err)
	}
	s.mux.Handle("/", http.FileServer(http.FS(sub)))
}

func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	shell := s.cfg.Shell
	if shell == "" {
		shell = "server"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"shell":            shell,
		"allow_local_path": s.cfg.AllowLocalPath,
		"max_bytes":        s.cfg.MaxBytes,
	})
}

func (s *Server) postJob(w http.ResponseWriter, r *http.Request) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "application/json") {
		s.postPath(w, r)
		return
	}
	s.postUpload(w, r)
}

func (s *Server) postPath(w http.ResponseWriter, r *http.Request) {
	var body struct {
		LocalPath string `json:"local_path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "expected a file or a local_path")
		return
	}
	if strings.TrimSpace(body.LocalPath) == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "expected a file or a local_path")
		return
	}
	if !s.cfg.AllowLocalPath {
		writeErr(w, http.StatusBadRequest, "local_path_disabled", "local_path is disabled")
		return
	}
	info, err := os.Stat(body.LocalPath)
	if err != nil || !info.Mode().IsRegular() {
		writeErr(w, http.StatusBadRequest, "local_path_invalid", "local_path is not a regular file")
		return
	}
	if info.Size() > s.cfg.MaxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "file is too large")
		return
	}
	tmp, err := os.CreateTemp(s.cfg.Dir, "incoming-*")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "bad_request", "upload failed")
		return
	}
	src, err := os.Open(body.LocalPath)
	if err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		writeErr(w, http.StatusBadRequest, "local_path_invalid", "local_path is not a regular file")
		return
	}
	_, copyErr := io.Copy(tmp, src)
	src.Close()
	tmp.Close()
	if copyErr != nil {
		os.Remove(tmp.Name())
		writeErr(w, http.StatusBadRequest, "bad_request", "upload failed")
		return
	}
	s.acceptFile(w, r, tmp.Name(), filepath.Base(body.LocalPath))
}

func (s *Server) postUpload(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > s.cfg.MaxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "file is too large")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, statusOfRead(err), codeOfRead(err), "expected a file or a local_path")
		return
	}
	var part *multipart.Part
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeErr(w, statusOfRead(err), codeOfRead(err), "upload failed")
			return
		}
		if p.FormName() == "file" {
			part = p
			break
		}
	}
	if part == nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "expected a file or a local_path")
		return
	}
	tmp, err := os.CreateTemp(s.cfg.Dir, "incoming-*")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "bad_request", "upload failed")
		return
	}
	_, copyErr := io.Copy(tmp, part)
	name := part.FileName()
	tmp.Close()
	part.Close()
	if copyErr != nil {
		os.Remove(tmp.Name())
		writeErr(w, statusOfRead(copyErr), codeOfRead(copyErr), "upload failed")
		return
	}
	if name == "" {
		name = "upload.mp4"
	}
	s.acceptFile(w, r, tmp.Name(), name)
}

func (s *Server) acceptFile(w http.ResponseWriter, r *http.Request, path, name string) {
	f, err := os.Open(path)
	if err != nil {
		os.Remove(path)
		writeErr(w, http.StatusBadRequest, "bad_request", "upload failed")
		return
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		os.Remove(path)
		writeErr(w, http.StatusBadRequest, "bad_request", "upload failed")
		return
	}
	if st.Size() > s.cfg.MaxBytes {
		f.Close()
		os.Remove(path)
		writeErr(w, http.StatusRequestEntityTooLarge, "too_large", "file is too large")
		return
	}
	_, sniffErr := identify.SniffRead(f, st.Size())
	f.Close()
	if sniffErr != nil {
		os.Remove(path)
		var ce *report.CodeError
		if errors.As(sniffErr, &ce) && ce.Code == report.ErrNotMP4 {
			writeErr(w, http.StatusUnsupportedMediaType, report.ErrNotMP4, "not an mp4")
			return
		}
		writeErr(w, http.StatusBadRequest, "bad_request", "upload failed")
		return
	}
	// The queued repair uses the store context, not r.Context().
	_ = r
	created, err := s.store.Create(filepath.Base(name), path)
	if err != nil {
		os.Remove(path)
		writeErr(w, http.StatusInternalServerError, "bad_request", "job was not created")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"id":     created.ID,
		"status": "queued",
	})
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	j, err := s.store.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "job not found")
		return
	}
	if j.Warnings == nil {
		j.Warnings = []report.Warning{}
	}
	writeJSON(w, http.StatusOK, j)
}

func (s *Server) getOutput(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	path, err := s.store.OutputPath(id)
	if errors.Is(err, job.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not_found", "job not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusConflict, "not_ready", "job is not ready")
		return
	}
	j, err := s.store.Get(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "job not found")
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+downloadName(j.Filename)+"\"")
	http.ServeFile(w, r, path)
}

func (s *Server) saveJob(w http.ResponseWriter, r *http.Request) {
	var body struct {
		LocalPath string `json:"local_path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil || strings.TrimSpace(body.LocalPath) == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "expected local_path")
		return
	}
	if !s.cfg.AllowLocalPath {
		writeErr(w, http.StatusBadRequest, "local_path_disabled", "local_path is disabled")
		return
	}
	err := s.store.Save(r.PathValue("id"), body.LocalPath)
	switch {
	case errors.Is(err, job.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", "job not found")
	case errors.Is(err, job.ErrNotReady):
		writeErr(w, http.StatusConflict, "not_ready", "job is not ready")
	case errors.Is(err, job.ErrExists):
		writeErr(w, http.StatusConflict, "exists", "file exists")
	case errors.Is(err, job.ErrInvalidPath):
		writeErr(w, http.StatusBadRequest, "local_path_invalid", "local_path is not valid")
	case err != nil:
		writeErr(w, http.StatusBadRequest, "local_path_invalid", "local_path is not valid")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) deleteJob(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Delete(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "job not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func downloadName(filename string) string {
	base := filepath.Base(filename)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	var b strings.Builder
	for _, r := range stem {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
	}
	stem = b.String()
	if stem == "" || stem == "." || stem == ".." {
		return "recovered.mp4"
	}
	return stem + ".recovered.mp4"
}

func statusOfRead(err error) int {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return http.StatusRequestEntityTooLarge
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return http.StatusBadRequest
	}
	return http.StatusBadRequest
}

func codeOfRead(err error) string {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return "too_large"
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return "upload_incomplete"
	}
	return "bad_request"
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": msg},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}
