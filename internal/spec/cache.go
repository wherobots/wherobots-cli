package spec

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type cacheMetadata struct {
	FetchedAt time.Time `json:"fetched_at"`
	SourceURL string    `json:"source_url"`
}

type cacheState struct {
	SpecBytes []byte
	Meta      cacheMetadata
}

// errUntrustedCache marks a cache location another local user could have
// written; the loader ignores it rather than trusting its contents.
var errUntrustedCache = errors.New("spec cache is not private to the current user")

var errStaleCacheSource = errors.New("spec cache does not match the configured API URL")

func readCache(specPath, metaPath string) (cacheState, error) {
	if err := checkPrivateDir(filepath.Dir(specPath)); err != nil {
		return cacheState{}, err
	}
	if err := checkPrivateFile(specPath); err != nil {
		return cacheState{}, err
	}
	specBytes, err := os.ReadFile(specPath)
	if err != nil {
		return cacheState{}, err
	}

	meta := cacheMetadata{}
	if err := checkPrivateFile(metaPath); err != nil && !isMissing(err) {
		return cacheState{}, err
	}
	metaBytes, err := os.ReadFile(metaPath)
	if err == nil {
		if unmarshalErr := json.Unmarshal(metaBytes, &meta); unmarshalErr != nil {
			return cacheState{}, fmt.Errorf("parse cache metadata: %w", unmarshalErr)
		}
	}

	if meta.FetchedAt.IsZero() {
		stat, statErr := os.Stat(specPath)
		if statErr == nil {
			meta.FetchedAt = stat.ModTime().UTC()
		}
	}

	return cacheState{SpecBytes: specBytes, Meta: meta}, nil
}

func writeCache(specPath, metaPath string, specBytes []byte, sourceURL string, now time.Time) error {
	dir := filepath.Dir(specPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		// Something that is not a directory (e.g. a dangling symlink) is in
		// the way; skip the cache rather than fail the command.
		if info, lstatErr := os.Lstat(dir); lstatErr == nil && !info.IsDir() {
			return fmt.Errorf("%w: %s is not a directory", errUntrustedCache, dir)
		}
		return fmt.Errorf("create cache dir: %w", err)
	}
	// MkdirAll creates a missing directory as 0700 and leaves an existing one
	// alone. An existing directory may be shared on purpose, so never change
	// its mode; if it is not private, skip the cache.
	if err := checkPrivateDir(dir); err != nil {
		return err
	}

	if err := writePrivateFile(specPath, specBytes); err != nil {
		return fmt.Errorf("write spec cache: %w", err)
	}

	meta := cacheMetadata{FetchedAt: now.UTC(), SourceURL: sourceURL}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("marshal cache metadata: %w", err)
	}
	if err := writePrivateFile(metaPath, metaBytes); err != nil {
		return fmt.Errorf("write cache metadata: %w", err)
	}
	return nil
}

// writePrivateFile writes data to a fresh 0600 temp file and renames it over
// path, so the result is always a regular file owned by the current user,
// even if something else (or a symlink) was planted at path.
func writePrivateFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func cacheExists(specPath string) bool {
	_, err := os.Stat(specPath)
	return err == nil
}

func isFresh(meta cacheMetadata, ttl time.Duration, now time.Time) bool {
	if ttl <= 0 || meta.FetchedAt.IsZero() {
		return false
	}
	return now.UTC().Sub(meta.FetchedAt.UTC()) < ttl
}

func isMissing(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}
