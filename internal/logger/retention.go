package logger

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var ErrLogPolicy = errors.New("log_policy_required")
var ErrLogAccess = errors.New("full_log_permission_required")

// LOG-01. These are diagnostic classes, never financial/recovery/source journals.
var logDays = map[string]int{"app": 14, "error": 30, "security": 90, "admin_audit": 180}
var logSegment = regexp.MustCompile(`^(app|error|security|admin_audit)-([0-9]{8}T[0-9]{4}Z)\.jsonl$`)

const segmentTime = "20060102T1504Z"

type LogAccess struct {
	// Established by a trusted authenticated adapter/current role lookup. These
	// booleans are SERVER permissions, never request fields or JWT role claims.
	Admin       bool
	Read, Erase bool
	ActorID     string
}

type ManagedLogs struct {
	mu   sync.Mutex
	root *os.Root
	lock *os.File
	now  func() time.Time
}

// OpenManagedLogs opens an explicitly configured private directory. Unknown
// files are never erased; symlinks/hardlinks, shared readers/writers and unsafe
// permissions fail closed. No running Docker/host logging configuration changes.
func OpenManagedLogs(dir string, now func() time.Time) (*ManagedLogs, error) {
	if !filepath.IsAbs(dir) || now == nil || now().IsZero() {
		return nil, ErrLogPolicy
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, ErrLogPolicy
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, ErrLogPolicy
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, ErrLogPolicy
	}
	const marker = "fusion-private-logs-v1\n"
	if _, err = root.Lstat(".fusion-log-owner"); os.IsNotExist(err) {
		f, e := root.Open(".")
		if e != nil {
			root.Close()
			return nil, ErrLogPolicy
		}
		entries, e := f.ReadDir(1)
		f.Close()
		if (e != nil && !errors.Is(e, io.EOF)) || len(entries) != 0 {
			root.Close()
			return nil, ErrLogPolicy
		}
	}
	lock, err := root.OpenFile(".fusion-log-owner", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		root.Close()
		return nil, ErrLogPolicy
	}
	stat, err := lock.Stat()
	if err != nil || !privateLogFile(stat) || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		lock.Close()
		root.Close()
		return nil, ErrLogPolicy
	}
	if stat.Size() == 0 {
		_, err = lock.WriteString(marker)
		if err == nil {
			err = lock.Sync()
		}
	} else {
		var raw []byte
		raw, err = io.ReadAll(io.LimitReader(lock, 128))
		if string(raw) != marker {
			err = ErrLogPolicy
		}
	}
	if err != nil {
		lock.Close()
		root.Close()
		return nil, ErrLogPolicy
	}
	return &ManagedLogs{root: root, lock: lock, now: now}, nil
}
func privateLogFile(info os.FileInfo) bool {
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1 && stat.Uid == uint32(os.Geteuid())
}
func (s *ManagedLogs) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.lock.Close()
	return s.root.Close()
}

type classWriter struct {
	s     *ManagedLogs
	class string
}

func (w classWriter) Write(raw []byte) (int, error) {
	s := w.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(raw) > 256*1024 {
		return 0, ErrLogPolicy
	}
	var record struct {
		Time time.Time `json:"time"`
	}
	if json.Unmarshal(raw, &record) != nil || record.Time.IsZero() {
		return 0, ErrLogPolicy
	}
	name := w.class + "-" + record.Time.UTC().Format(segmentTime) + ".jsonl"
	f, err := s.root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return 0, ErrLogPolicy
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !privateLogFile(info) {
		return 0, ErrLogPolicy
	}
	n, err := f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		dir, e := s.root.Open(".")
		if e != nil {
			return n, e
		}
		err = dir.Sync()
		dir.Close()
	}
	return n, err
}

// Handler redacts before disk persistence and does not duplicate records to
// stdout, where Docker size rotation alone cannot enforce retention age.
func (s *ManagedLogs) Handler(level slog.Level, secrets ...string) slog.Handler {
	h := &retainedHandler{s: s, handlers: map[string]slog.Handler{}}
	for class := range logDays {
		h.handlers[class] = slog.NewJSONHandler(classWriter{s, class}, &slog.HandlerOptions{Level: level, ReplaceAttr: redactAttr(secrets)})
	}
	return h
}

type retainedHandler struct {
	s        *ManagedLogs
	handlers map[string]slog.Handler
	class    string
	grouped  bool
}

func (h *retainedHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.handlers["app"].Enabled(ctx, l)
}
func (h *retainedHandler) Handle(ctx context.Context, r slog.Record) error {
	class := h.class
	if !h.grouped {
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "log_class" {
				class = a.Value.String()
			}
			return true
		})
	}
	if class == "" {
		class = "app"
		if r.Level >= slog.LevelError {
			class = "error"
		}
	}
	if _, ok := logDays[class]; !ok {
		return ErrLogPolicy
	}
	r.Time = h.s.now().UTC()
	return h.handlers[class].Handle(ctx, r)
}
func (h *retainedHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	n := *h
	n.handlers = map[string]slog.Handler{}
	for c, v := range h.handlers {
		n.handlers[c] = v.WithAttrs(attrs)
	}
	if !h.grouped {
		for _, a := range attrs {
			if a.Key == "log_class" {
				n.class = a.Value.String()
			}
		}
	}
	return &n
}
func (h *retainedHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	n := *h
	n.grouped = true
	n.handlers = map[string]slog.Handler{}
	for c, v := range h.handlers {
		n.handlers[c] = v.WithGroup(name)
	}
	return &n
}

func (s *ManagedLogs) segments() ([]string, error) {
	f, err := s.root.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if logSegment.MatchString(e.Name()) {
			info, err := s.root.Lstat(e.Name())
			if err != nil || !privateLogFile(info) {
				return nil, ErrLogPolicy
			}
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// Prune expires complete minute segments only. With a one-minute scheduler,
// deletion lag is bounded by two minutes; no unexpired record is erased.
func (s *ManagedLogs) Prune() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	names, err := s.segments()
	if err != nil {
		return 0, err
	}
	n := 0
	now := s.now().UTC()
	for _, name := range names {
		m := logSegment.FindStringSubmatch(name)
		start, err := time.Parse(segmentTime, m[2])
		if err != nil {
			return n, ErrLogPolicy
		}
		if !start.Add(time.Minute).Add(time.Duration(logDays[m[1]]) * 24 * time.Hour).After(now) {
			if err = s.root.Remove(name); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// Read is bounded and class scoped, excludes expired records even during GC
// lag, and returns already redacted JSON. No paths or raw filters from clients.
func (s *ManagedLogs) Read(a LogAccess, class string) ([]json.RawMessage, error) {
	if !a.Admin || !a.Read || !logActor(a.ActorID) {
		return nil, ErrLogAccess
	}
	if _, ok := logDays[class]; !ok {
		return nil, ErrLogPolicy
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	names, err := s.segments()
	if err != nil {
		return nil, err
	}
	out := []json.RawMessage{}
	total := 0
	cutoff := s.now().Add(-time.Duration(logDays[class]) * 24 * time.Hour)
	// ReadDir returns sorted names. Return the most recent segments first.
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		if !strings.HasPrefix(name, class+"-") {
			continue
		}
		f, err := s.root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return nil, ErrLogPolicy
		}
		scan := bufio.NewScanner(io.LimitReader(f, 1024*1024+1))
		scan.Buffer(make([]byte, 4096), 256*1024)
		for scan.Scan() {
			raw := append([]byte(nil), scan.Bytes()...)
			var row struct {
				Time time.Time `json:"time"`
			}
			if json.Unmarshal(raw, &row) != nil || row.Time.IsZero() {
				f.Close()
				return nil, ErrLogPolicy
			}
			if !row.Time.After(cutoff) {
				continue
			}
			total += len(raw)
			if total > 1024*1024 || len(out) >= 200 {
				f.Close()
				return out, nil
			}
			out = append(out, raw)
		}
		err = scan.Err()
		f.Close()
		if err != nil {
			return nil, ErrLogPolicy
		}
	}
	return out, nil
}

// EarlyErase never accepts individual IDs/time ranges: it erases an entire
// diagnostic class, with a durable intent audit written BEFORE any removal.
// Audit class itself and all SQL financial/source journals are excluded.
func (s *ManagedLogs) EarlyErase(a LogAccess, class, operation string) (int, error) {
	if !a.Admin || !a.Erase || !logActor(a.ActorID) {
		return 0, ErrLogAccess
	}
	if class != "app" && class != "error" && class != "security" {
		return 0, ErrLogPolicy
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9_-]{8,80}$`).MatchString(operation) {
		return 0, ErrLogPolicy
	}
	// Fields are identifiers only, never a free-form reason/body or secret.
	raw, err := json.Marshal(map[string]any{"time": s.now().UTC(), "action": "early_log_erase_intent", "actor": a.ActorID, "class": class, "operation": operation})
	if err != nil {
		return 0, err
	}
	if _, err = (classWriter{s, "admin_audit"}).Write(append(raw, '\n')); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	names, err := s.segments()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, name := range names {
		if strings.HasPrefix(name, class+"-") {
			if err = s.root.Remove(name); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

func logActor(id string) bool {
	n, err := strconv.ParseInt(id, 10, 64)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == id
}
