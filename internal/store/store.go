package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var ErrConflict = errors.New("revision conflict")
var ErrLocked = errors.New("profile already locked")
var ErrSchema = errors.New("unsupported schema; use a compatible EchoCast version")

func ID() string {
	var secret [32]byte
	rand.Read(secret[:])
	return hex.EncodeToString(secret[:])
}

type Profile struct {
	Dir  string
	lock *os.File
}

// CreatePortableDir creates a private default portable directory when absent.
func CreatePortableDir(dir string) error {
	if err := createPrivateDir(dir); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

func OpenProfile(dir string) (*Profile, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(lock); err != nil {
		lock.Close()
		return nil, err
	}
	for _, name := range []string{"store/annotations", "cache/signals", "cache/avatars", "logs", "feedback"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			lock.Close()
			return nil, err
		}
	}
	return &Profile{Dir: dir, lock: lock}, nil
}

func (p *Profile) Close() error { return p.lock.Close() }

func Atomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return atomicBytes(path, data)
}

// A directory flush failure happens after the rename has committed. Callers
// with in-memory state must still publish that committed revision.
type committedError struct{ error }

func atomicBytes(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := privateTemp(dir)
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = replace(file.Name(), path); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return committedError{err}
	}
	return nil
}

// Document serializes whole-document transactions and returns detached snapshots.
type Document[T any] struct {
	mu     sync.RWMutex
	path   string
	value  T
	backup func(previous, next T) T
}

func decode[T any](data []byte) (T, error) {
	var value T
	var head struct {
		Schema int `json:"schema_version"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return value, err
	}
	if head.Schema > 1 {
		return value, ErrSchema
	}
	if head.Schema != 1 {
		return value, errors.New("missing schema version")
	}
	err := json.Unmarshal(data, &value)
	return value, err
}
func Open[T any](path string, initial T) (*Document[T], error) {
	document := &Document[T]{path: path, value: initial}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		_, backupErr := os.Stat(path + ".bak")
		if backupErr == nil {
			return recoverDocument(document)
		}
		if backupErr != nil && !errors.Is(backupErr, os.ErrNotExist) {
			return nil, backupErr
		}
		quarantined, _ := filepath.Glob(path + ".bak.*")
		if len(quarantined) > 0 {
			return nil, fmt.Errorf("recover %s: quarantined state without usable backup", filepath.Base(path))
		}
		if err := Atomic(path+".bak", initial); err != nil {
			return nil, err
		}
		return document, Atomic(path, initial)
	case err != nil:
		return nil, err
	}
	document.value, err = decode[T](data)
	if err == nil {
		return document, nil
	}
	if errors.Is(err, ErrSchema) {
		return nil, err
	}
	if err = replace(path, path+".bak."+time.Now().UTC().Format("20060102T150405.000000000")); err != nil {
		return nil, err
	}
	return recoverDocument(document)
}

func recoverDocument[T any](document *Document[T]) (*Document[T], error) {
	backup, err := os.ReadFile(document.path + ".bak")
	if err != nil {
		return nil, fmt.Errorf("recover %s: %w", filepath.Base(document.path), err)
	}
	document.value, err = decode[T](backup)
	if err != nil {
		return nil, fmt.Errorf("invalid backup: %w", err)
	}
	return document, Atomic(document.path, document.value)
}
func clone[T any](v T) T {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var next T
	if err = json.Unmarshal(data, &next); err != nil {
		panic(err)
	}
	return next
}
func (d *Document[T]) Read() T {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return clone(d.value)
}
func (d *Document[T]) Edit(edit func(*T) error) (T, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := clone(d.value)
	if err := edit(&next); err != nil {
		return clone(d.value), err
	}
	backup := d.value
	if d.backup != nil {
		backup = d.backup(d.value, next)
	}
	if err := Atomic(d.path+".bak", backup); err != nil {
		return clone(d.value), err
	}
	err := Atomic(d.path, next)
	var committed committedError
	if err != nil && !errors.As(err, &committed) {
		return clone(d.value), err
	}
	d.value = next
	return clone(next), err
}

type Credentials struct {
	Weibo              map[string]string `json:"weibo_jars,omitempty"`
	SchemaVersion      int               `json:"schema_version"`
	AccountGen         uint64            `json:"account_gen"`
	Session            string            `json:"SESSDATA,omitempty"`
	CSRF               string            `json:"bili_jct,omitempty"`
	WebCookies         map[string]string `json:"bili_web_cookies,omitempty"`
	RefreshToken       string            `json:"refresh_token,omitempty"`
	LastRefreshCheckAt *time.Time        `json:"last_refresh_check_at,omitempty"`
	LastRefreshedAt    *time.Time        `json:"last_refreshed_at,omitempty"`
	SessionExpired     bool              `json:"session_expired,omitempty"`
	Buvid3             string            `json:"buvid3,omitempty"`
	Buvid4             string            `json:"buvid4,omitempty"`
	BNut               string            `json:"b_nut,omitempty"`
}

func (c *Credentials) ClearBilibiliSession() {
	c.Session, c.CSRF, c.RefreshToken = "", "", ""
	c.WebCookies = nil
	c.LastRefreshCheckAt, c.LastRefreshedAt = nil, nil
	c.SessionExpired = false
}

// Credentials backups intentionally recover as a guest at the newest
// generation, so corruption cannot restore a revoked login.
func OpenCredentials(path string) (*Document[Credentials], error) {
	doc, err := Open(path, Credentials{SchemaVersion: 1})
	if err != nil {
		return nil, err
	}
	doc.backup = func(_, next Credentials) Credentials {
		next.ClearBilibiliSession()
		next.Weibo = nil
		return next
	}
	return doc, nil
}

// Lock holds an OS advisory lock until the returned file is closed.
func Lock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
