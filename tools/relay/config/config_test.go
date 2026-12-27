package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"
)

// RELAY_CONFIG_DIR must reach the same accessor every path derives from.
// Before the fix it was only read by one caller, so the config file could be
// loaded from one directory while secret.key and certmagic/ were written to
// another.
func TestPrefetchBounds(t *testing.T) {
	oldConcurrency := viper.Get("prefetch.concurrency")
	oldMaxTasks := viper.Get("prefetch.max_tasks")
	t.Cleanup(func() {
		viper.Set("prefetch.concurrency", oldConcurrency)
		viper.Set("prefetch.max_tasks", oldMaxTasks)
	})

	viper.Set("prefetch.concurrency", 0)
	viper.Set("prefetch.max_tasks", 0)
	if got := GetPrefetchConcurrency(); got != DefaultPrefetchConcurrency {
		t.Fatalf("default concurrency = %d", got)
	}
	if got := GetPrefetchMaxTasks(); got != DefaultPrefetchMaxTasks {
		t.Fatalf("default max tasks = %d", got)
	}

	viper.Set("prefetch.concurrency", 2)
	viper.Set("prefetch.max_tasks", 7)
	if got := GetPrefetchConcurrency(); got != 2 {
		t.Fatalf("configured concurrency = %d", got)
	}
	if got := GetPrefetchMaxTasks(); got != 7 {
		t.Fatalf("configured max tasks = %d", got)
	}
}

func TestUpstreamBodyConfigNormalizationAndEnv(t *testing.T) {
	v := viper.New()
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	cfg := upstreamBodyConfigFrom(v)
	if cfg.ReadIdleTimeout != DefaultUpstreamReadIdleTimeout ||
		cfg.LowProgressWindow != DefaultUpstreamLowProgressWindow ||
		cfg.LowProgressMinBytes != DefaultUpstreamLowProgressMinBytes {
		t.Fatalf("zero defaults = %+v", cfg)
	}

	v.Set("upstream.read_idle_timeout", -time.Second)
	v.Set("upstream.low_progress_window", 0)
	v.Set("upstream.low_progress_min_bytes", -1)
	cfg = upstreamBodyConfigFrom(v)
	if cfg.ReadIdleTimeout != DefaultUpstreamReadIdleTimeout ||
		cfg.LowProgressWindow != DefaultUpstreamLowProgressWindow ||
		cfg.LowProgressMinBytes != -1 {
		t.Fatalf("non-positive normalization = %+v", cfg)
	}

	// A fresh Viper avoids explicit Set values shadowing the environment.
	v = viper.New()
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	t.Setenv("UPSTREAM_READ_IDLE_TIMEOUT", "250ms")
	t.Setenv("UPSTREAM_LOW_PROGRESS_WINDOW", "2m")
	t.Setenv("UPSTREAM_LOW_PROGRESS_MIN_BYTES", "1048576")
	cfg = upstreamBodyConfigFrom(v)
	if cfg.ReadIdleTimeout != 250*time.Millisecond ||
		cfg.LowProgressWindow != 2*time.Minute || cfg.LowProgressMinBytes != 1<<20 {
		t.Fatalf("environment config = %+v", cfg)
	}
}

func TestConfigDirEnvIsSingleSourceOfTruth(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("RELAY_CONFIG_DIR", dir)

	// viper captured env at init time; mirror the binding for this process.
	if err := viper.BindEnv("relay.config_dir", "RELAY_CONFIG_DIR"); err != nil {
		t.Fatal(err)
	}

	if got := GetConfigDir(); got != dir {
		t.Fatalf("GetConfigDir() = %q, want %q", got, dir)
	}
	if got := ResolveConfig("secret.key"); got != filepath.Join(dir, "secret.key") {
		t.Fatalf("ResolveConfig = %q", got)
	}
	if got := ResolveConfig("certmagic"); got != filepath.Join(dir, "certmagic") {
		t.Fatalf("ResolveConfig(certmagic) = %q", got)
	}
}

func TestBaseDomainsFromEnv(t *testing.T) {
	t.Setenv("RELAY_BASE_DOMAINS", `[{"domain":"a.example.com","cf_api_token":"tok-a"},{"domain":"b.example.org"}]`)

	domains := GetBaseDomains()
	if len(domains) != 2 {
		t.Fatalf("got %d domains", len(domains))
	}
	if domains[0].Domain != "a.example.com" || domains[0].CFAPIToken != "tok-a" {
		t.Errorf("domain 0 = %+v", domains[0])
	}

	names := AllDomainNames()
	if len(names) != 2 || names[1] != "b.example.org" {
		t.Errorf("AllDomainNames = %v", names)
	}
}

func TestBaseDomainsInvalidEnvIsFatal(t *testing.T) {
	// log.Fatalf exits; verify the decode path via json instead of killing the
	// test binary.
	if _, err := decodeBaseDomains(`not json`); err == nil {
		t.Fatal("expected decode error")
	}
	if got, err := decodeBaseDomains(`[{"domain":"x.com"}]`); err != nil || len(got) != 1 {
		t.Fatalf("decode: %v %v", got, err)
	}
}

func TestAcmeSource(t *testing.T) {
	cases := []struct {
		source   string
		upstream bool
		packURL  string
	}{
		{"acme", false, ""},
		{"upstream", true, "https://mirs.uk/.mirror-relay/cert-pack"},
		{"https://parent.example.com/", true, "https://parent.example.com/.mirror-relay/cert-pack"},
	}
	for _, c := range cases {
		viper.Set("acme.source", c.source)
		if got := IsAcmeUpstream(); got != c.upstream {
			t.Errorf("source %q: IsAcmeUpstream = %v", c.source, got)
		}
		if c.upstream {
			if got := CertPackURL(); got != c.packURL {
				t.Errorf("source %q: CertPackURL = %q, want %q", c.source, got, c.packURL)
			}
		}
	}
	viper.Set("acme.source", "acme")
}

func TestManifestSyncInterval(t *testing.T) {
	const key = "relay.manifest_sync_interval"
	t.Cleanup(func() { viper.Set(key, "10m") })

	// Unset/empty falls back to the documented default.
	viper.Set(key, "")
	if got, err := GetManifestSyncInterval(); err != nil || got != DefaultManifestSyncInterval {
		t.Fatalf("default: got (%v,%v), want (%v,nil)", got, err, DefaultManifestSyncInterval)
	}

	viper.Set(key, "5m")
	if got, err := GetManifestSyncInterval(); err != nil || got != 5*time.Minute {
		t.Fatalf("override: got (%v,%v), want (5m,nil)", got, err)
	}

	for _, raw := range []string{"0", "-1m", "10", "not-a-duration"} {
		viper.Set(key, raw)
		if got, err := GetManifestSyncInterval(); err == nil {
			t.Errorf("%q: got (%v,nil), want an error", raw, got)
		}
	}
}

func TestSecretKeyFilePermissions(t *testing.T) {
	dir := t.TempDir()
	// The env binding is what production uses; a viper override would survive the
	// test (viper has no unset) and shadow the env for every later run, which is
	// exactly what breaks a repeated `-count` run of this package.
	t.Setenv("RELAY_CONFIG_DIR", dir)

	key := ensureSecretKeyFile()
	if len(key) == 0 {
		t.Fatal("empty secret key")
	}

	info, err := os.Stat(ResolveConfig("secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&0o007 != 0 {
		t.Errorf("secret.key mode %o is world-accessible", perm)
	}

	// Second call reads the same file rather than regenerating.
	if string(ensureSecretKeyFile()) != string(key) {
		t.Fatal("secret key is not stable across calls")
	}
}

// freshCacheViper mirrors the global viper's cache bindings without mutating it,
// so these tests can set keys and env vars without leaking into each other.
func freshCacheViper() *viper.Viper {
	v := viper.New()
	bindHashStoreEnv(v)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	return v
}

func TestHashStoreConfigDisabledWithoutCacheDir(t *testing.T) {
	v := freshCacheViper()
	v.Set("cache.dir", "")
	cfg, err := hashStoreConfigFrom(v)
	if err != nil || cfg != nil {
		t.Fatalf("got (%v,%v), want nil config and no error", cfg, err)
	}
}

func TestHashStoreConfigRequiresCapacity(t *testing.T) {
	v := freshCacheViper()
	v.Set("cache.dir", t.TempDir())
	if _, err := hashStoreConfigFrom(v); err == nil {
		t.Fatal("CACHE_DIR without CACHE_CAPACITY must fail")
	}
}

func TestHashStoreConfigDefaultMaxSizeIsTenPercent(t *testing.T) {
	v := freshCacheViper()
	v.Set("cache.dir", t.TempDir())
	v.Set("cache.capacity", "1GiB")

	cfg, err := hashStoreConfigFrom(v)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg.Capacity != 1<<30 {
		t.Errorf("capacity = %d, want %d", cfg.Capacity, 1<<30)
	}
	if want := int64(1<<30) / 10; cfg.MaxSize != want {
		t.Errorf("max size = %d, want 10%% of capacity (%d)", cfg.MaxSize, want)
	}
}

func TestHashStoreConfigSizeValidation(t *testing.T) {
	cases := []struct {
		name     string
		capacity string
		maxSize  string
		wantErr  bool
	}{
		{"explicit max size below capacity", "128GiB", "64MiB", false},
		{"max size equals capacity", "1MiB", "1MiB", false},
		{"invalid capacity unit", "12XB", "", true},
		{"zero capacity", "0", "", true},
		{"negative capacity", "-1GiB", "", true},
		{"max size above capacity", "1MiB", "2MiB", true},
		{"invalid max size", "1MiB", "lots", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := freshCacheViper()
			v.Set("cache.dir", t.TempDir())
			v.Set("cache.capacity", tc.capacity)
			if tc.maxSize != "" {
				v.Set("cache.max_size", tc.maxSize)
			}
			_, err := hashStoreConfigFrom(v)
			if tc.wantErr && err == nil {
				t.Fatal("expected an error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// The S3_* env names are the contract; CACHE_* comes from the dotted-key mapping.
func TestHashStoreConfigS3EnvAndDefaults(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CACHE_DIR", dir)
	t.Setenv("CACHE_CAPACITY", "128GiB")
	t.Setenv("S3_BUCKET", "env-bucket")
	t.Setenv("S3_ENDPOINT", "https://rustfs.example:9000/")
	t.Setenv("S3_PREFIX", "/mirror/")
	t.Setenv("S3_REGION", "")

	cfg, err := hashStoreConfigFrom(freshCacheViper())
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg.Dir != dir {
		t.Errorf("dir = %q, want %q", cfg.Dir, dir)
	}
	if cfg.S3 == nil {
		t.Fatal("S3 section not built")
	}
	if cfg.S3.Bucket != "env-bucket" {
		t.Errorf("bucket = %q", cfg.S3.Bucket)
	}
	if cfg.S3.Endpoint != "https://rustfs.example:9000" {
		t.Errorf("endpoint = %q", cfg.S3.Endpoint)
	}
	if cfg.S3.Prefix != "mirror" {
		t.Errorf("prefix = %q", cfg.S3.Prefix)
	}
	if cfg.S3.Region != "us-east-1" {
		t.Errorf("region = %q, want the us-east-1 default", cfg.S3.Region)
	}
}

func TestHashStoreConfigS3NeedsEndpoint(t *testing.T) {
	v := freshCacheViper()
	v.Set("cache.dir", t.TempDir())
	v.Set("cache.capacity", "1GiB")
	v.Set("cache.s3.bucket", "bucket")
	v.Set("cache.s3.endpoint", "")
	if _, err := hashStoreConfigFrom(v); err == nil {
		t.Fatal("S3 bucket without an endpoint must fail")
	}
}

// The S3 prefix is cleaned once, at startup, so writes (path.Join) and prune's
// ListObjectsV2 prefix always refer to the same place.
func TestHashStoreConfigS3PrefixIsCleaned(t *testing.T) {
	v := freshCacheViper()
	v.Set("cache.dir", t.TempDir())
	v.Set("cache.capacity", "1GiB")
	v.Set("cache.s3.bucket", "bucket")
	v.Set("cache.s3.endpoint", "https://rustfs:9000")

	for raw, want := range map[string]string{
		"/relay//x/": "relay/x",
		"relay/":     "relay",
		"a/../b":     "b",
		"/":          "",
		"":           "",
	} {
		v.Set("cache.s3.prefix", raw)
		cfg, err := hashStoreConfigFrom(v)
		if err != nil {
			t.Fatalf("prefix %q: %v", raw, err)
		}
		if cfg.S3.Prefix != want {
			t.Errorf("prefix %q -> %q, want %q", raw, cfg.S3.Prefix, want)
		}
	}
}

func TestHashStoreConfigDiskWaterMark(t *testing.T) {
	v := freshCacheViper()
	v.Set("cache.dir", t.TempDir())
	v.Set("cache.capacity", "1GiB")

	cfg, err := hashStoreConfigFrom(v)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg.DiskWaterMark != 0 {
		t.Errorf("default water mark = %d, want 0 (disabled)", cfg.DiskWaterMark)
	}

	v.Set("cache.disk_water_mark", "512MiB")
	cfg, err = hashStoreConfigFrom(v)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg.DiskWaterMark != 512<<20 {
		t.Errorf("water mark = %d, want %d", cfg.DiskWaterMark, int64(512<<20))
	}

	// Explicit zero is how an operator disables a previously configured floor.
	v.Set("cache.disk_water_mark", "0")
	cfg, err = hashStoreConfigFrom(v)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg.DiskWaterMark != 0 {
		t.Errorf("water mark = %d, want 0", cfg.DiskWaterMark)
	}
}

func TestHashStoreConfigDiskWaterMarkRejectsInvalid(t *testing.T) {
	for _, raw := range []string{"-1", "-1GiB", "lots", "1XB"} {
		t.Run(raw, func(t *testing.T) {
			v := freshCacheViper()
			v.Set("cache.dir", t.TempDir())
			v.Set("cache.capacity", "1GiB")
			v.Set("cache.disk_water_mark", raw)
			if _, err := hashStoreConfigFrom(v); err == nil {
				t.Fatalf("CACHE_DISK_WATER_MARK=%q must fail", raw)
			}
		})
	}
}

func TestActiveCacheConfigDefaults(t *testing.T) {
	dir := t.TempDir()
	v := freshCacheViper()
	v.Set("cache.dir", dir)
	v.Set("cache.capacity", "1GiB")

	cfg, err := activeCacheConfigFrom(v)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg.Dir != dir {
		t.Errorf("dir = %q, want %q", cfg.Dir, dir)
	}
	maxSize := int64(1<<30) / 10
	if cfg.Capacity != maxSize {
		t.Errorf("capacity = %d, want cache.max_size %d", cfg.Capacity, maxSize)
	}
	if cfg.MaxEntries != DefaultActiveMaxEntries {
		t.Errorf("max entries = %d, want %d", cfg.MaxEntries, DefaultActiveMaxEntries)
	}
	if cfg.IdleTimeout != DefaultActiveIdleTimeout {
		t.Errorf("idle timeout = %v, want %v", cfg.IdleTimeout, DefaultActiveIdleTimeout)
	}
	if cfg.MaxAge != DefaultActiveMaxAge {
		t.Errorf("max age = %v, want %v", cfg.MaxAge, DefaultActiveMaxAge)
	}
	if cfg.DiskWaterMark != 0 {
		t.Errorf("water mark = %d, want 0", cfg.DiskWaterMark)
	}
}

func TestActiveCacheConfigDisabledWithoutCacheDir(t *testing.T) {
	v := freshCacheViper()
	v.Set("cache.dir", "")
	cfg, err := activeCacheConfigFrom(v)
	if err != nil || cfg != nil {
		t.Fatalf("got (%v,%v), want nil config and no error", cfg, err)
	}
}

func TestActiveCacheConfigExplicitZeroDisables(t *testing.T) {
	for _, key := range []string{"cache.active_capacity", "cache.active_max_entries"} {
		t.Run(key, func(t *testing.T) {
			v := freshCacheViper()
			v.Set("cache.dir", t.TempDir())
			v.Set("cache.capacity", "1GiB")
			v.Set(key, "0")
			cfg, err := activeCacheConfigFrom(v)
			if err != nil || cfg != nil {
				t.Fatalf("got (%v,%v), want nil config and no error", cfg, err)
			}
		})
	}
}

func TestActiveCacheConfigFromYAML(t *testing.T) {
	dir := t.TempDir()
	v := freshCacheViper()
	v.SetConfigType("yaml")
	raw := `
cache:
  dir: ` + dir + `
  capacity: 10GiB
  max_size: 2GiB
  active_capacity: 512MiB
  active_max_entries: 32
  active_idle_timeout: 5m
  active_max_age: 12h
  disk_water_mark: 1GiB
`
	if err := v.ReadConfig(strings.NewReader(raw)); err != nil {
		t.Fatalf("read config: %v", err)
	}

	cfg, err := activeCacheConfigFrom(v)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg.Dir != dir {
		t.Errorf("dir = %q, want %q", cfg.Dir, dir)
	}
	if cfg.Capacity != 512<<20 {
		t.Errorf("capacity = %d", cfg.Capacity)
	}
	if cfg.MaxEntries != 32 {
		t.Errorf("max entries = %d", cfg.MaxEntries)
	}
	if cfg.IdleTimeout != 5*time.Minute {
		t.Errorf("idle timeout = %v", cfg.IdleTimeout)
	}
	if cfg.MaxAge != 12*time.Hour {
		t.Errorf("max age = %v", cfg.MaxAge)
	}
	if cfg.DiskWaterMark != 1<<30 {
		t.Errorf("water mark = %d", cfg.DiskWaterMark)
	}

	store, err := hashStoreConfigFrom(v)
	if err != nil {
		t.Fatalf("store config: %v", err)
	}
	if store.DiskWaterMark != 1<<30 {
		t.Errorf("store water mark = %d", store.DiskWaterMark)
	}
}

func TestActiveCacheConfigEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CACHE_DIR", dir)
	t.Setenv("CACHE_CAPACITY", "1GiB")
	t.Setenv("CACHE_ACTIVE_CAPACITY", "64MiB")
	t.Setenv("CACHE_ACTIVE_MAX_ENTRIES", "128")
	t.Setenv("CACHE_ACTIVE_IDLE_TIMEOUT", "30m")
	t.Setenv("CACHE_ACTIVE_MAX_AGE", "8h")
	t.Setenv("CACHE_DISK_WATER_MARK", "2GiB")

	cfg, err := activeCacheConfigFrom(freshCacheViper())
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg.Dir != dir {
		t.Errorf("dir = %q, want %q", cfg.Dir, dir)
	}
	if cfg.Capacity != 64<<20 {
		t.Errorf("capacity = %d", cfg.Capacity)
	}
	if cfg.MaxEntries != 128 {
		t.Errorf("max entries = %d", cfg.MaxEntries)
	}
	if cfg.IdleTimeout != 30*time.Minute {
		t.Errorf("idle timeout = %v", cfg.IdleTimeout)
	}
	if cfg.MaxAge != 8*time.Hour {
		t.Errorf("max age = %v", cfg.MaxAge)
	}
	if cfg.DiskWaterMark != 2<<30 {
		t.Errorf("water mark = %d", cfg.DiskWaterMark)
	}
}

func TestCacheLogImmutableMiss(t *testing.T) {
	old := viper.Get("cache.log_immutable_miss")
	t.Cleanup(func() { viper.Set("cache.log_immutable_miss", old) })

	if GetCacheLogImmutableMiss() {
		t.Fatal("diagnostic is enabled without configuration")
	}
	viper.Set("cache.log_immutable_miss", true)
	if !GetCacheLogImmutableMiss() {
		t.Fatal("explicit true was not honoured")
	}
	viper.Set("cache.log_immutable_miss", false)
	if GetCacheLogImmutableMiss() {
		t.Fatal("explicit false was not honoured")
	}
}

// TestCacheLogImmutableMissEnvName pins the env spelling: the dotted key maps
// through the shared dot-to-underscore replacer.
func TestCacheLogImmutableMissEnvName(t *testing.T) {
	t.Setenv("CACHE_LOG_IMMUTABLE_MISS", "true")
	v := viper.New()
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	v.SetDefault("cache.log_immutable_miss", false)
	if !v.GetBool("cache.log_immutable_miss") {
		t.Fatal("CACHE_LOG_IMMUTABLE_MISS did not reach cache.log_immutable_miss")
	}
}

func TestActiveCacheConfigRejectsInvalid(t *testing.T) {
	cases := []struct {
		name  string
		key   string
		value string
	}{
		{"capacity negative", "cache.active_capacity", "-1MiB"},
		{"capacity invalid", "cache.active_capacity", "lots"},
		{"capacity above total", "cache.active_capacity", "2GiB"},
		{"capacity above max size", "cache.active_capacity", "200MiB"},
		{"max entries negative", "cache.active_max_entries", "-4"},
		{"max entries not a number", "cache.active_max_entries", "many"},
		{"idle timeout zero", "cache.active_idle_timeout", "0s"},
		{"idle timeout negative", "cache.active_idle_timeout", "-5m"},
		{"idle timeout not a duration", "cache.active_idle_timeout", "soon"},
		{"max age zero", "cache.active_max_age", "0s"},
		{"max age negative", "cache.active_max_age", "-5m"},
		{"max age not a duration", "cache.active_max_age", "eventually"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := freshCacheViper()
			v.Set("cache.dir", t.TempDir())
			v.Set("cache.capacity", "1GiB")
			v.Set(tc.key, tc.value)
			if _, err := activeCacheConfigFrom(v); err == nil {
				t.Fatalf("%s=%q must fail", tc.key, tc.value)
			}
		})
	}
}

// TestMetricsToken pins the scrape credential: trimmed, independent of
// relay.secret_key, and empty when unset (which disables the endpoint locally).
func TestMetricsToken(t *testing.T) {
	old := viper.Get("metrics.token")
	t.Cleanup(func() { viper.Set("metrics.token", old) })

	viper.Set("metrics.token", "")
	if got := GetMetricsToken(); got != "" {
		t.Fatalf("unset token = %q, want empty", got)
	}

	viper.Set("metrics.token", "  scrape-me  ")
	if got := GetMetricsToken(); got != "scrape-me" {
		t.Fatalf("token = %q, want trimmed", got)
	}

	viper.Set("metrics.token", "   ")
	if got := GetMetricsToken(); got != "" {
		t.Fatalf("whitespace token = %q, want empty", got)
	}
}

// METRICS_TOKEN is the documented env override; the generic dots-to-underscores
// replacer already maps metrics.token onto it.
func TestMetricsTokenFromEnv(t *testing.T) {
	old := viper.Get("metrics.token")
	t.Cleanup(func() { viper.Set("metrics.token", old) })

	viper.Set("metrics.token", nil) // no explicit override: fall through to env
	t.Setenv("METRICS_TOKEN", " env-scrape ")

	if got := GetMetricsToken(); got != "env-scrape" {
		t.Fatalf("env token = %q, want trimmed env value", got)
	}
}
