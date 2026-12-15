// Package job stores one repair per directory and runs them on a queue.
package job

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/deepch/mp4-recovery-tools/internal/repair"
	"github.com/deepch/mp4-recovery-tools/internal/report"
)

// Box is one input box in tree order. The page draws it after a repair.
// The repair itself does not read this list.
type Box struct {
	Type   string `json:"type"`
	Offset int64  `json:"offset"`
	Size   int64  `json:"size"`
	Depth  int    `json:"depth"`
}

const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
)

var (
	ErrNotFound    = errors.New("not found")
	ErrNotReady    = errors.New("not ready")
	ErrExists      = errors.New("exists")
	ErrInvalidPath = errors.New("invalid path")
)

// Error is the public job error.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Job is the view returned by the service.
type Job struct {
	ID       string           `json:"id"`
	Status   string           `json:"status"`
	Filename string           `json:"filename"`
	Report   *report.Report   `json:"report"`
	Error    *Error           `json:"error"`
	Warnings []report.Warning `json:"warnings"`
	Boxes    []Box            `json:"boxes,omitempty"`
}

type state struct {
	ID       string           `json:"id"`
	Status   string           `json:"status"`
	Filename string           `json:"filename"`
	Report   *report.Report   `json:"report"`
	Error    *Error           `json:"error"`
	Warnings []report.Warning `json:"warnings"`
	Created  time.Time        `json:"created"`
	Boxes    []Box            `json:"-"`
}

// Store is the on-disk job queue.
type Store struct {
	dir string
	ttl time.Duration

	ctx    context.Context
	cancel context.CancelFunc
	sem    chan struct{}
	wg     sync.WaitGroup

	mu   sync.Mutex
	jobs map[string]*state
}

// Open loads existing jobs. queued and running become failed/interrupted.
func Open(dir string, workers int, ttl time.Duration) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if workers < 1 {
		workers = 1
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Store{
		dir:    dir,
		ttl:    ttl,
		ctx:    ctx,
		cancel: cancel,
		sem:    make(chan struct{}, workers),
		jobs:   map[string]*state{},
	}
	if err := s.load(); err != nil {
		cancel()
		return nil, err
	}
	s.wg.Add(1)
	go s.gcLoop()
	return s, nil
}

// Close stops workers and the sweeper.
func (s *Store) Close() {
	s.cancel()
	s.wg.Wait()
}

// Create moves inputPath into a new job directory and queues a repair.
// The repair uses the store context, so a disconnected client does not cancel it.
func (s *Store) Create(filename, inputPath string) (Job, error) {
	id, err := newID()
	if err != nil {
		return Job{}, err
	}
	dir := filepath.Join(s.dir, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		return Job{}, err
	}
	if err := os.Rename(inputPath, filepath.Join(dir, "input")); err != nil {
		os.RemoveAll(dir)
		return Job{}, err
	}
	st := &state{
		ID:       id,
		Status:   StatusQueued,
		Filename: filename,
		Warnings: []report.Warning{},
		Created:  time.Now().UTC(),
	}
	if err := s.put(st); err != nil {
		os.RemoveAll(dir)
		return Job{}, err
	}
	view := st.view()
	s.start(id)
	return view, nil
}

// Get returns a copy of the job.
func (s *Store) Get(id string) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.jobs[id]
	if !ok {
		return Job{}, ErrNotFound
	}
	return st.view(), nil
}

// OutputPath is the repaired file. The job must have succeeded.
func (s *Store) OutputPath(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.jobs[id]
	if !ok {
		return "", ErrNotFound
	}
	if st.Status != StatusSucceeded {
		return "", ErrNotReady
	}
	return filepath.Join(s.dir, id, "output.mp4"), nil
}

// Delete removes the job directory.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	st, ok := s.jobs[id]
	if ok {
		delete(s.jobs, id)
	}
	s.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	return os.RemoveAll(filepath.Join(s.dir, st.ID))
}

// Save copies the output to dest with O_EXCL. The parent directory must exist.
func (s *Store) Save(id, dest string) error {
	src, err := s.OutputPath(id)
	if err != nil {
		return err
	}
	parent := filepath.Dir(dest)
	info, err := os.Stat(parent)
	if err != nil || !info.IsDir() {
		return ErrInvalidPath
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		if os.IsExist(err) {
			return ErrExists
		}
		return ErrInvalidPath
	}
	defer out.Close()
	in, err := os.Open(src)
	if err != nil {
		os.Remove(dest)
		return err
	}
	defer in.Close()
	if _, err := io.Copy(out, in); err != nil {
		os.Remove(dest)
		return err
	}
	return nil
}

func (s *Store) start(id string) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		select {
		case <-s.ctx.Done():
			s.fail(id, "interrupted", "shutdown")
			return
		case s.sem <- struct{}{}:
		}
		defer func() { <-s.sem }()
		if s.ctx.Err() != nil {
			s.fail(id, "interrupted", "shutdown")
			return
		}
		s.run(id)
	}()
}

func (s *Store) run(id string) {
	s.setStatus(id, StatusRunning)
	slog.Info("job", "id", id, "status", StatusRunning)
	dir := filepath.Join(s.dir, id)
	in, err := os.Open(filepath.Join(dir, "input"))
	if err != nil {
		s.fail(id, "interrupted", "input missing")
		return
	}
	defer in.Close()
	stinfo, err := in.Stat()
	if err != nil {
		s.fail(id, "interrupted", "input missing")
		return
	}
	out, err := os.OpenFile(filepath.Join(dir, "output.mp4"), os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0600)
	if err != nil {
		s.fail(id, "interrupted", "output")
		return
	}
	name := s.filename(id)
	rep, runErr := repair.Run(s.ctx, repair.Input{R: in, Size: stinfo.Size(), Name: name}, out)
	out.Close()
	if runErr != nil {
		os.Remove(filepath.Join(dir, "output.mp4"))
		s.finish(id, StatusFailed, nil, &rep, jobErr(runErr))
		slog.Info("job", "id", id, "status", StatusFailed)
		return
	}
	boxes := outlineFile(filepath.Join(dir, "input"))
	if err := saveBoxes(dir, boxes); err != nil {
		slog.Info("boxes", "id", id, "err", err)
	}
	s.rememberBoxes(id, boxes)
	s.finish(id, StatusSucceeded, &rep, &rep, nil)
	slog.Info("job", "id", id, "status", StatusSucceeded)
}

func (s *Store) filename(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.jobs[id]; ok {
		return st.Filename
	}
	return "input"
}

func (s *Store) setStatus(id, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.jobs[id]
	if !ok {
		return
	}
	st.Status = status
	_ = writeState(s.dir, st)
}

func (s *Store) fail(id, code, msg string) {
	s.finish(id, StatusFailed, nil, nil, &Error{Code: code, Message: msg})
	slog.Info("job", "id", id, "status", StatusFailed)
}

func (s *Store) finish(id, status string, reportPtr *report.Report, warnFrom *report.Report, jobError *Error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.jobs[id]
	if !ok {
		return
	}
	st.Status = status
	st.Report = reportPtr
	st.Error = jobError
	if warnFrom != nil {
		st.Warnings = append([]report.Warning{}, warnFrom.Warnings...)
	}
	if st.Warnings == nil {
		st.Warnings = []report.Warning{}
	}
	_ = writeState(s.dir, st)
	src := reportPtr
	if src == nil {
		src = warnFrom
	}
	if src != nil {
		b, err := json.MarshalIndent(src, "", "  ")
		if err == nil {
			_ = os.WriteFile(filepath.Join(s.dir, id, "report.json"), b, 0600)
		}
	}
}

func (s *Store) put(st *state) error {
	if err := writeState(s.dir, st); err != nil {
		return err
	}
	s.mu.Lock()
	s.jobs[st.ID] = st
	s.mu.Unlock()
	return nil
}

func (s *Store) load() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() || !validID(e.Name()) {
			continue
		}
		st, err := readState(filepath.Join(s.dir, e.Name(), "state.json"))
		if err != nil {
			continue
		}
		if st.Status == StatusQueued || st.Status == StatusRunning {
			st.Status = StatusFailed
			st.Report = nil
			st.Error = &Error{Code: "interrupted", Message: "interrupted"}
			if st.Warnings == nil {
				st.Warnings = []report.Warning{}
			}
			_ = writeState(s.dir, st)
		}
		if st.Warnings == nil {
			st.Warnings = []report.Warning{}
		}
		if st.Status == StatusSucceeded {
			st.Boxes = loadBoxes(filepath.Join(s.dir, st.ID))
		}
		s.jobs[st.ID] = st
	}
	return nil
}

func (s *Store) gcLoop() {
	defer s.wg.Done()
	tick := time.NewTicker(10 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			s.gc()
		}
	}
}

func (s *Store) gc() {
	cutoff := time.Now().Add(-s.ttl)
	s.mu.Lock()
	var old []string
	for id, st := range s.jobs {
		if st.Status == StatusQueued || st.Status == StatusRunning {
			continue
		}
		when := st.Created
		if when.IsZero() {
			info, err := os.Stat(filepath.Join(s.dir, id))
			if err != nil {
				continue
			}
			when = info.ModTime()
		}
		if when.Before(cutoff) {
			old = append(old, id)
			delete(s.jobs, id)
		}
	}
	s.mu.Unlock()
	for _, id := range old {
		os.RemoveAll(filepath.Join(s.dir, id))
	}
}

func (st *state) view() Job {
	j := Job{
		ID:       st.ID,
		Status:   st.Status,
		Filename: st.Filename,
		Report:   st.Report,
		Error:    st.Error,
		Warnings: append([]report.Warning{}, st.Warnings...),
	}
	if j.Warnings == nil {
		j.Warnings = []report.Warning{}
	}
	if st.Status == StatusSucceeded && len(st.Boxes) > 0 {
		j.Boxes = append([]Box{}, st.Boxes...)
	}
	return j
}

func (s *Store) rememberBoxes(id string, boxes []Box) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.jobs[id]
	if !ok {
		return
	}
	st.Boxes = boxes
}

func writeState(dir string, st *state) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, st.ID, "state.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readState(path string) (*state, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var st state
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "job_" + hex.EncodeToString(b[:]), nil
}

func validID(id string) bool {
	if len(id) != len("job_")+32 || id[:4] != "job_" {
		return false
	}
	for _, c := range id[4:] {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
		default:
			return false
		}
	}
	return true
}

func jobErr(err error) *Error {
	var ce *report.CodeError
	if errors.As(err, &ce) {
		msg := ce.Code
		if ce.Err != nil {
			msg = ce.Err.Error()
		}
		return &Error{Code: ce.Code, Message: msg}
	}
	if err == nil {
		return &Error{Code: "interrupted", Message: "interrupted"}
	}
	return &Error{Code: "interrupted", Message: err.Error()}
}
