package cache

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	generationDir    = ".ixoss-generations"
	generationFile   = "current"
	generationPrefix = "gen-"
)

// ErrPurgeInProgress reports a concurrent generation change.
var ErrPurgeInProgress = errors.New("cache purge in progress")

// Generation pins the cache namespace for one request, including its writes.
type Generation struct {
	disk *Disk
	id   string
}

func (d *Disk) Snapshot() Generation {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return Generation{disk: d, id: d.active}
}

// FlightKey keeps pre-purge transforms separate from new requests.
func (g Generation) FlightKey(key string) string {
	return g.id + ":" + key
}

func (d *Disk) generationRoot(id string) string {
	if id == "" {
		return d.root
	}
	return filepath.Join(d.root, generationDir, id)
}

func generationName(name string) bool {
	suffix, ok := strings.CutPrefix(name, generationPrefix)
	return ok && hexName(suffix, 32)
}

func (d *Disk) loadGeneration() error {
	base := filepath.Join(d.root, generationDir)
	info, err := os.Lstat(base)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("cache generations path must be a directory")
	}

	marker := filepath.Join(base, generationFile)
	info, err = os.Lstat(marker)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("cache generation marker must be a regular file")
	}
	file, err := os.Open(marker)
	if err != nil {
		return err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, 64))
	if err != nil {
		return err
	}
	id, newline := strings.CutSuffix(string(content), "\n")
	if !newline || !generationName(id) {
		return errors.New("invalid cache generation marker")
	}
	info, err = os.Lstat(d.generationRoot(id))
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("active cache generation must be a directory")
	}
	d.active = id
	return nil
}

// Call under mu or during initialization.
func (d *Disk) addUsage(id string, delta int64) {
	d.usedBytes += delta
	d.generationBytes[id] += delta
}

// loadUsage includes retired generations until those files are reclaimed.
func (d *Disk) loadUsage() error {
	d.generationBytes = make(map[string]int64)
	var id string
	count := func(path string, info os.FileInfo) error {
		if strings.HasPrefix(filepath.Base(path), ".tmp-") {
			if err := os.Remove(path); err == nil || os.IsNotExist(err) {
				return nil
			}
		}
		d.addUsage(id, info.Size())
		return nil
	}
	if err := walkCacheFiles(d.root, true, count); err != nil {
		return err
	}
	names, err := os.ReadDir(filepath.Join(d.root, generationDir))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range names {
		if entry.IsDir() && generationName(entry.Name()) {
			id = entry.Name()
			if err := walkCacheFiles(d.generationRoot(id), true, count); err != nil {
				return err
			}
		}
	}
	return nil
}

// Purge publishes an empty generation and schedules reclamation of old files.
func (d *Disk) Purge() error {
	if !d.purging.TryLock() {
		return ErrPurgeInProgress
	}
	defer d.purging.Unlock()
	d.switching.Lock()
	defer d.switching.Unlock()

	base := filepath.Join(d.root, generationDir)
	if err := os.Mkdir(base, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(base)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("cache generations path must be a directory")
	}
	if err := syncDirectory(d.root); err != nil {
		return err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	id := generationPrefix + hex.EncodeToString(random[:])
	next := d.generationRoot(id)
	if err := os.Mkdir(next, 0o700); err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			os.Remove(next)
		}
	}()
	file, err := os.CreateTemp(base, ".current-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := fmt.Fprintln(file, id)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	// Persist the new directory before the marker is allowed to name it.
	if err := syncDirectory(base); err != nil {
		return err
	}

	d.mu.Lock()
	err = os.Rename(file.Name(), filepath.Join(base, generationFile))
	if err == nil {
		d.active = id
		published = true
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}
	if err := syncDirectory(base); err != nil {
		slog.Warn("cache generation published but directory sync failed", "error", err)
	}
	select {
	case d.reclaim <- struct{}{}:
	default:
	}
	return nil
}

func syncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// StartReclaimer processes purge notifications and retries interrupted cleanup.
func (d *Disk) StartReclaimer(stop <-chan struct{}) {
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		legacyCleaned := false
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := d.reclaimRetired(stop, &legacyCleaned); err != nil {
				slog.Warn("cache purge cleanup failed", "error", err)
			}
			select {
			case <-stop:
				return
			case <-ticker.C:
			case <-d.reclaim:
			}
		}
	}()
}

func (d *Disk) reclaimRetired(stop <-chan struct{}, legacyCleaned *bool) error {
	reclaimLegacy, retired, err := d.retiredGenerations()
	if err != nil {
		return err
	}
	if reclaimLegacy && !*legacyCleaned {
		complete, err := d.discardEntries("", stop)
		if err != nil {
			return err
		}
		*legacyCleaned = complete
		if !complete {
			return nil
		}
	}
	for _, id := range retired {
		path := d.generationRoot(id)
		complete, err := d.discardEntries(id, stop)
		if err != nil || !complete {
			return err
		}
		if err := ignoreDirRemoval(os.Remove(path)); err != nil {
			return err
		}
	}
	return nil
}

func (d *Disk) retiredGenerations() (bool, []string, error) {
	d.switching.Lock()
	defer d.switching.Unlock()
	active := d.Snapshot().id
	if active == "" {
		return false, nil, nil
	}
	base := filepath.Join(d.root, generationDir)
	// Never reclaim a generation until the published marker is durable.
	if err := syncDirectory(base); err != nil {
		return false, nil, err
	}
	names, err := os.ReadDir(base)
	if err != nil {
		return false, nil, err
	}
	var retired []string
	for _, entry := range names {
		if entry.IsDir() && entry.Name() != active && generationName(entry.Name()) {
			retired = append(retired, entry.Name())
		}
	}
	return true, retired, nil
}

func (d *Disk) discardEntries(id string, stop <-chan struct{}) (bool, error) {
	path := d.generationRoot(id)
	root, err := os.OpenRoot(path)
	if err != nil {
		return false, err
	}
	defer root.Close()

	complete := true
	err = walkEntries(path, func(name string, info os.FileInfo) error {
		select {
		case <-stop:
			complete = false
			return filepath.SkipAll
		default:
		}

		relative, err := filepath.Rel(path, name)
		if err != nil {
			return err
		}
		file, err := root.Open(relative)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		var magic [len(cacheMagic)]byte
		_, err = io.ReadFull(file, magic[:])
		file.Close()
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if magic != cacheMagic && magic != lengthlessMagic {
			return nil
		}
		if err := root.Remove(relative); err == nil {
			d.mu.Lock()
			d.addUsage(id, -info.Size())
			d.mu.Unlock()
		} else if !os.IsNotExist(err) {
			return err
		}
		dir := filepath.Dir(relative)
		if err := ignoreDirRemoval(root.Remove(dir)); err != nil {
			return err
		}
		return ignoreDirRemoval(root.Remove(filepath.Dir(dir)))
	})
	if err != nil || !complete {
		return false, err
	}
	// Retired generations cannot receive writes. After a full pass, any
	// remaining bytes belong to unrecognized files we deliberately preserve.
	d.mu.Lock()
	d.usedBytes -= d.generationBytes[id]
	delete(d.generationBytes, id)
	d.mu.Unlock()
	return true, nil
}

func ignoreDirRemoval(err error) error {
	if os.IsNotExist(err) || errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
		return nil
	}
	return err
}

// walkEntries visits only regular files with cache-shaped paths.
func walkEntries(root string, visit func(string, os.FileInfo) error) error {
	return walkCacheFiles(root, false, visit)
}

func walkCacheFiles(root string, includeTemps bool, visit func(string, os.FileInfo) error) error {
	return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil || path == root {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		parts := strings.Split(relative, string(filepath.Separator))
		if info.IsDir() {
			if len(parts) > 2 || !hexName(parts[len(parts)-1], 2) {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Mode().IsRegular() && len(parts) == 3 && (hexName(parts[2], 60) || includeTemps && strings.HasPrefix(parts[2], ".tmp-")) {
			return visit(path, info)
		}
		return nil
	})
}

func hexName(s string, n int) bool {
	return len(s) == n && strings.Trim(s, "0123456789abcdef") == ""
}
