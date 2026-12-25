package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

type capBuffer struct {
	bytes.Buffer
	max  int
	full bool
}

func (b *capBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.max {
		b.full = true
		return 0, errors.New("output too large")
	}
	return b.Buffer.Write(p)
}
func (b *capBuffer) ReadFrom(r io.Reader) (int64, error) { return io.Copy(struct{ io.Writer }{b}, r) }
func home() string {
	h, e := os.UserHomeDir()
	if e != nil || !filepath.IsAbs(h) {
		panic("missing absolute user home")
	}
	return h
}

var stateRoot = func() string { return filepath.Join(home(), ".parallel-pens") }

func dataPath(parts ...string) string {
	return filepath.Join(append([]string{stateRoot()}, parts...)...)
}
func privateDir(p string) error {
	if err := os.MkdirAll(p, 0700); err != nil {
		return err
	}
	st, err := os.Lstat(p)
	if err != nil || !st.IsDir() || !private(p, st) {
		return errors.New("private directory required")
	}
	return nil
}
func atomicWrite(p string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(p)
	f, err := os.CreateTemp(dir, ".pens-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), p); err != nil {
		return err
	}
	return syncDir(dir)
}
func save(p string, v any) error { return atomicWrite(p, []byte(encode(v)), 0600) }
func loadFile(p string, v any) error {
	info, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !private(p, info) || info.Size() > 32<<20 {
		return errors.New("unsafe or oversized state")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

var validID = regexp.MustCompile("^[0-9a-f]{48}$")

func runDir(id string) string { return dataPath("runs", id) }
func openRun(id string) (*Run, func(), error) {
	r, unlock, err := loadRun(id)
	if err != nil {
		return nil, nil, err
	}
	if err = screen(r.Evidence); err != nil {
		unlock()
		return nil, nil, err
	}
	return r, unlock, nil
}

// Load without screening. Only finish may use a run that openRun rejects.
func loadRun(id string) (*Run, func(), error) {
	if !validID.MatchString(id) {
		return nil, nil, errors.New("invalid run ID")
	}
	dir := runDir(id)
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || !private(dir, st) {
		return nil, nil, errors.New("missing or unsafe run")
	}
	unlock, err := lock(filepath.Join(dir, "lock"))
	if err != nil {
		return nil, nil, err
	}
	var r Run
	if err = loadFile(filepath.Join(dir, "run.json"), &r); err != nil {
		unlock()
		return nil, nil, err
	}
	if r.ID != id || r.Hash != hash([]byte(r.Packet)) || len(r.Packet) > limit || !json.Valid([]byte(r.Packet)) {
		unlock()
		return nil, nil, errors.New("invalid frozen packet")
	}
	if err = decode([]byte(r.Packet), &r.Evidence); err != nil {
		unlock()
		return nil, nil, err
	}
	return &r, unlock, nil
}
func (r *Run) save() error { return save(filepath.Join(runDir(r.ID), "run.json"), r) }
func (r *Run) fresh() bool { age := now().Sub(r.Created); return age >= 0 && age < time.Hour }
