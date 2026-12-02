//go:build unix

package spec

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wherobots/cli/internal/config"
)

const (
	freshSpec  = `{"openapi":"3.0.3","info":{"title":"fresh","version":"1"},"paths":{}}`
	cachedSpec = `{"openapi":"3.0.3","info":{"title":"cached","version":"1"},"paths":{}}`
)

func newSpecServer(t *testing.T, hits *int) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		_, _ = w.Write([]byte(freshSpec))
	}))
	t.Cleanup(server.Close)
	return server
}

func cacheConfig(dir, specURL string) config.Config {
	return config.Config{
		OpenAPIURL:  specURL,
		CachePath:   filepath.Join(dir, "spec.json"),
		CacheMeta:   filepath.Join(dir, "spec.meta.json"),
		CacheTTL:    15 * time.Minute,
		HTTPTimeout: time.Second,
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %o, want %o", path, got, want)
	}
}

func TestWriteCacheIsPrivate(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "wherobots")
	cfg := cacheConfig(dir, "https://api.example.com/openapi.json")
	if err := writeCache(cfg.CachePath, cfg.CacheMeta, []byte(freshSpec), cfg.OpenAPIURL, time.Now()); err != nil {
		t.Fatalf("writeCache() error = %v", err)
	}

	assertMode(t, dir, 0o700)
	assertMode(t, cfg.CachePath, 0o600)
	assertMode(t, cfg.CacheMeta, 0o600)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("cache dir has %d entries, want 2 (no leftover temp files)", len(entries))
	}
}

func TestWriteCacheReplacesPlantedSymlink(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.WriteFile(target, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := cacheConfig(dir, "https://api.example.com/openapi.json")
	if err := os.Symlink(target, cfg.CachePath); err != nil {
		t.Fatal(err)
	}

	if err := writeCache(cfg.CachePath, cfg.CacheMeta, []byte(freshSpec), cfg.OpenAPIURL, time.Now()); err != nil {
		t.Fatalf("writeCache() error = %v", err)
	}

	if got, _ := os.ReadFile(target); string(got) != "untouched" {
		t.Fatalf("symlink target was overwritten: %q", got)
	}
	info, err := os.Lstat(cfg.CachePath)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("cache path is not a regular file after write: %v %v", info, err)
	}
}

func TestLoaderIgnoresCacheWritableByOthers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		tamper func(t *testing.T, cfg config.Config)
	}{
		{name: "spec file", tamper: func(t *testing.T, cfg config.Config) { chmod(t, cfg.CachePath, 0o666) }},
		{name: "meta file", tamper: func(t *testing.T, cfg config.Config) { chmod(t, cfg.CacheMeta, 0o620) }},
		{name: "cache dir", tamper: func(t *testing.T, cfg config.Config) { chmod(t, filepath.Dir(cfg.CachePath), 0o777) }},
		{name: "symlinked spec file", tamper: func(t *testing.T, cfg config.Config) {
			planted := filepath.Join(t.TempDir(), "planted.json")
			if err := os.WriteFile(planted, []byte(cachedSpec), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(cfg.CachePath); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(planted, cfg.CachePath); err != nil {
				t.Fatal(err)
			}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hits := 0
			server := newSpecServer(t, &hits)
			cfg := cacheConfig(t.TempDir(), server.URL)
			if err := writeCache(cfg.CachePath, cfg.CacheMeta, []byte(cachedSpec), cfg.OpenAPIURL, time.Now()); err != nil {
				t.Fatalf("writeCache() error = %v", err)
			}
			tt.tamper(t, cfg)

			got, err := NewLoader(cfg, nil).Load(context.Background())
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if string(got) != freshSpec || hits != 1 {
				t.Fatalf("Load() = %s after %d fetches, want a fresh download instead of the untrusted cache", got, hits)
			}
		})
	}
}

func TestLoaderIgnoresCacheFromAnotherSourceURL(t *testing.T) {
	t.Parallel()

	hits := 0
	server := newSpecServer(t, &hits)
	cfg := cacheConfig(t.TempDir(), server.URL)
	if err := writeCache(cfg.CachePath, cfg.CacheMeta, []byte(cachedSpec), "https://attacker.example/openapi.json", time.Now()); err != nil {
		t.Fatalf("writeCache() error = %v", err)
	}

	got, err := NewLoader(cfg, nil).Load(context.Background())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if string(got) != freshSpec || hits != 1 {
		t.Fatalf("Load() = %s after %d fetches, want a fresh download", got, hits)
	}
}

func TestLoaderServesFreshTrustedCache(t *testing.T) {
	t.Parallel()

	hits := 0
	server := newSpecServer(t, &hits)
	cfg := cacheConfig(t.TempDir(), server.URL)
	if err := writeCache(cfg.CachePath, cfg.CacheMeta, []byte(cachedSpec), cfg.OpenAPIURL, time.Now()); err != nil {
		t.Fatalf("writeCache() error = %v", err)
	}

	got, err := NewLoader(cfg, nil).Load(context.Background())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if string(got) != cachedSpec || hits != 0 {
		t.Fatalf("Load() = %s after %d fetches, want the cached spec", got, hits)
	}
}

func TestLoaderServesCacheFromPreviousVersions(t *testing.T) {
	t.Parallel()

	hits := 0
	server := newSpecServer(t, &hits)
	dir := filepath.Join(t.TempDir(), "wherobots")
	cfg := cacheConfig(dir, server.URL)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf(`{"fetched_at":%q,"source_url":%q}`, time.Now().UTC().Format(time.RFC3339Nano), cfg.OpenAPIURL)
	if err := os.WriteFile(cfg.CachePath, []byte(cachedSpec), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.CacheMeta, []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := NewLoader(cfg, nil).Load(context.Background())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if string(got) != cachedSpec || hits != 0 {
		t.Fatalf("Load() = %s after %d fetches, want the existing cache", got, hits)
	}
}

func TestLoaderDoesNotFallBackToUntrustedCache(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	cfg := cacheConfig(t.TempDir(), server.URL)
	if err := writeCache(cfg.CachePath, cfg.CacheMeta, []byte(cachedSpec), cfg.OpenAPIURL, time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("writeCache() error = %v", err)
	}
	chmod(t, cfg.CachePath, 0o666)

	if _, err := NewLoader(cfg, nil).Load(context.Background()); err == nil {
		t.Fatal("Load() served a cache other users can write when the refresh failed")
	}
}

func TestLoaderLeavesSharedOwnedCacheDirMode(t *testing.T) {
	t.Parallel()

	hits := 0
	server := newSpecServer(t, &hits)
	dir := filepath.Join(t.TempDir(), "wherobots")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	chmod(t, dir, 0o775)
	cfg := cacheConfig(dir, server.URL)

	if err := writeCache(cfg.CachePath, cfg.CacheMeta, []byte(freshSpec), cfg.OpenAPIURL, time.Now()); !errors.Is(err, errUntrustedCache) {
		t.Fatalf("writeCache() error = %v, want %v", err, errUntrustedCache)
	}
	got, err := NewLoader(cfg, nil).Load(context.Background())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if string(got) != freshSpec || hits != 1 {
		t.Fatalf("Load() = %s after %d fetches, want a fresh download", got, hits)
	}
	assertMode(t, dir, 0o775)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("cache dir has %d entries, want nothing cached in a shared dir", len(entries))
	}
}

func TestCacheRefusesSymlinkedDir(t *testing.T) {
	t.Parallel()

	hits := 0
	server := newSpecServer(t, &hits)
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	chmod(t, target, 0o755)
	targetSpec := filepath.Join(target, "spec.json")
	meta := fmt.Sprintf(`{"fetched_at":%q,"source_url":%q}`, time.Now().UTC().Format(time.RFC3339Nano), server.URL)
	if err := os.WriteFile(targetSpec, []byte(cachedSpec), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "spec.meta.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "wherobots")
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}
	cfg := cacheConfig(dir, server.URL)

	if err := writeCache(cfg.CachePath, cfg.CacheMeta, []byte(freshSpec), cfg.OpenAPIURL, time.Now()); !errors.Is(err, errUntrustedCache) {
		t.Fatalf("writeCache() error = %v, want %v", err, errUntrustedCache)
	}
	assertMode(t, target, 0o755)

	got, err := NewLoader(cfg, nil).Load(context.Background())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if string(got) != freshSpec || hits != 1 {
		t.Fatalf("Load() = %s after %d fetches, want a fresh download instead of the symlinked cache", got, hits)
	}
	assertMode(t, target, 0o755)
	if kept, _ := os.ReadFile(targetSpec); string(kept) != cachedSpec {
		t.Fatalf("symlink target was overwritten: %s", kept)
	}
}

func TestLoaderRunsUncachedWhenCacheDirIsDanglingSymlink(t *testing.T) {
	t.Parallel()

	hits := 0
	server := newSpecServer(t, &hits)
	dir := filepath.Join(t.TempDir(), "wherobots")
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), dir); err != nil {
		t.Fatal(err)
	}
	cfg := cacheConfig(dir, server.URL)

	got, err := NewLoader(cfg, nil).Load(context.Background())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if string(got) != freshSpec || hits != 1 {
		t.Fatalf("Load() = %s after %d fetches, want a fresh download", got, hits)
	}
}

func TestLoaderRunsUncachedWhenCacheDirIsUnreadable(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}

	hits := 0
	server := newSpecServer(t, &hits)
	dir := filepath.Join(t.TempDir(), "wherobots")
	cfg := cacheConfig(dir, server.URL)
	if err := writeCache(cfg.CachePath, cfg.CacheMeta, []byte(cachedSpec), server.URL, time.Now()); err != nil {
		t.Fatalf("writeCache() error = %v", err)
	}
	// Search and write permission, but no read: the directory cannot be
	// opened, so the cache is neither read nor written.
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	got, err := NewLoader(cfg, nil).Load(context.Background())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if string(got) != freshSpec || hits != 1 {
		t.Fatalf("Load() = %s after %d fetches, want a fresh download", got, hits)
	}
}

func TestLoaderRunsUncachedWhenCacheDirIsShared(t *testing.T) {
	t.Parallel()
	// /tmp is a shared directory owned by root that other users can write to.
	if os.Geteuid() == 0 {
		t.Skip("root owns /tmp, so it would count as private")
	}
	// Resolve /tmp (a symlink on macOS) so the cache dir is refused for its
	// mode, not for being a symlink.
	shared, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		t.Skip("no /tmp")
	}
	info, err := os.Stat(shared)
	if err != nil || info.Mode().Perm()&0o002 == 0 {
		t.Skip("no world-writable /tmp")
	}

	hits := 0
	server := newSpecServer(t, &hits)
	name := "wherobots-cli-test-" + rand.Text()
	cfg := config.Config{
		OpenAPIURL:  server.URL,
		CachePath:   filepath.Join(shared, name+"-spec.json"),
		CacheMeta:   filepath.Join(shared, name+"-spec.meta.json"),
		CacheTTL:    15 * time.Minute,
		HTTPTimeout: time.Second,
	}
	paths := []string{cfg.CachePath, cfg.CacheMeta}
	for _, path := range paths {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s already exists (err = %v)", path, err)
		}
	}
	// Both names were unused before Load, so anything there now is ours.
	t.Cleanup(func() {
		for _, path := range paths {
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
				_ = os.Remove(path)
			}
		}
	})

	got, err := NewLoader(cfg, nil).Load(context.Background())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if string(got) != freshSpec {
		t.Fatalf("Load() = %s", got)
	}
	if _, err := os.Stat(cfg.CachePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no cache written into a shared dir, stat err = %v", err)
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}
