package config

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/joho/godotenv/autoload"
	"github.com/mirror-db/mirror-db/tools/relay/hashstore"
	"github.com/spf13/viper"
)

// BaseDomain represents one domain the relay serves, with its own CF API token for DNS-01.
type BaseDomain struct {
	Domain     string `mapstructure:"domain" json:"domain"`
	CFAPIToken string `mapstructure:"cf_api_token" json:"cf_api_token"`
}

func init() {
	// Defaults
	viper.SetDefault("relay.config_dir", "/etc/mirror-relay")

	viper.SetDefault("upstream.url", "https://mirs.uk")
	viper.SetDefault("upstream.read_idle_timeout", DefaultUpstreamReadIdleTimeout)
	viper.SetDefault("upstream.low_progress_window", DefaultUpstreamLowProgressWindow)
	viper.SetDefault("upstream.low_progress_min_bytes", DefaultUpstreamLowProgressMinBytes)

	// Manifest refresh cadence. Zero is not a valid value: refusing to poll
	// would silently stop policy distribution.
	viper.SetDefault("relay.manifest_sync_interval", "10m")

	viper.SetDefault("acme.source", "acme")
	viper.SetDefault("acme.email", "acme@mirs.uk")
	viper.SetDefault("acme.ca", "production")
	viper.SetDefault("acme.agree", true)

	// Prefetch scheduler bounds. Zero/invalid values fall back to these so a
	// missing key never disables background refresh silently.
	viper.SetDefault("prefetch.concurrency", DefaultPrefetchConcurrency)
	viper.SetDefault("prefetch.max_tasks", DefaultPrefetchMaxTasks)

	// A diagnostic switch, off by default: it logs every resolved mirror request
	// whose merged policy did not declare immutability but whose path carries a
	// digest-shaped run. It exists to find missing rules, not to run in steady
	// state, so nothing scans a path while it is off.
	viper.SetDefault("cache.log_immutable_miss", false)

	// Env override (highest priority).
	viper.AutomaticEnv()
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

	// Explicit bindings for the two keys whose env var names are not the plain
	// upper-cased form. Without these, RELAY_CONFIG_DIR would be visible only to
	// the one caller that reads os.Getenv directly while every other path went
	// through viper — config read from one dir, key + certs written to another.
	mustBind("relay.config_dir", "RELAY_CONFIG_DIR")
	mustBind("relay.base_domains", "RELAY_BASE_DOMAINS")

	bindHashStoreEnv(viper.GetViper())

	// Config file
	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath(GetConfigDir())

	if err := viper.ReadInConfig(); err != nil {
		log.Println("no config file found, using defaults + env")
	}
}

func mustBind(key, envVar string) {
	if err := viper.BindEnv(key, envVar); err != nil {
		log.Fatalf("failed to bind %s to %s: %v", key, envVar, err)
	}
}

// decodeBaseDomains parses the JSON array form used by RELAY_BASE_DOMAINS.
func decodeBaseDomains(raw string) ([]BaseDomain, error) {
	var domains []BaseDomain
	if err := json.Unmarshal([]byte(raw), &domains); err != nil {
		return nil, err
	}
	return domains, nil
}

// --- Accessors ---

// GetConfigDir returns the directory holding config.yaml, secret.key and the
// certmagic store. Every path in this package derives from it, so the config
// file, the secret and the certificates can never diverge.
func GetConfigDir() string         { return viper.GetString("relay.config_dir") }
func GetDisguisePort() int         { return viper.GetInt("relay.disguise_port") }
func GetUpstreamURL() string       { return viper.GetString("upstream.url") }
func GetUpstreamDisguisePort() int { return viper.GetInt("upstream.disguise_port") }
func GetUpstreamProxy() string     { return strings.TrimSpace(viper.GetString("upstream.proxy")) }

// Upstream body liveness defaults. Non-positive timeouts/windows mean the
// default, matching the prefetch bounds: a bad zero must not silently disable
// liveness protection. A negative byte threshold disables low-progress
// detection; zero selects the default threshold.
const (
	DefaultUpstreamReadIdleTimeout     = 10 * time.Second
	DefaultUpstreamLowProgressWindow   = 60 * time.Second
	DefaultUpstreamLowProgressMinBytes = int64(512 << 10)
)

// UpstreamBodyConfig bounds reads after upstream response headers arrive. It
// deliberately has no whole-request timeout.
type UpstreamBodyConfig struct {
	ReadIdleTimeout     time.Duration
	LowProgressWindow   time.Duration
	LowProgressMinBytes int64
}

// GetUpstreamBodyConfig returns the normalised body-watchdog settings.
func GetUpstreamBodyConfig() UpstreamBodyConfig {
	return upstreamBodyConfigFrom(viper.GetViper())
}

func upstreamBodyConfigFrom(v *viper.Viper) UpstreamBodyConfig {
	cfg := UpstreamBodyConfig{
		ReadIdleTimeout:     v.GetDuration("upstream.read_idle_timeout"),
		LowProgressWindow:   v.GetDuration("upstream.low_progress_window"),
		LowProgressMinBytes: v.GetInt64("upstream.low_progress_min_bytes"),
	}
	if cfg.ReadIdleTimeout <= 0 {
		cfg.ReadIdleTimeout = DefaultUpstreamReadIdleTimeout
	}
	if cfg.LowProgressWindow <= 0 {
		cfg.LowProgressWindow = DefaultUpstreamLowProgressWindow
	}
	if cfg.LowProgressMinBytes == 0 {
		cfg.LowProgressMinBytes = DefaultUpstreamLowProgressMinBytes
	}
	return cfg
}

func GetAcmeSource() string { return viper.GetString("acme.source") }
func GetAcmeEmail() string  { return viper.GetString("acme.email") }
func GetAcmeCA() string     { return viper.GetString("acme.ca") }
func GetAcmeAgree() bool    { return viper.GetBool("acme.agree") }

// GetMetricsToken returns the bearer token protecting the Prometheus endpoint at
// /.mirror-relay/metrics. It is trimmed, and an empty result means the endpoint
// is not configured: the relay then answers a local 404 and never forwards the
// path upstream. It is read once at startup, like every other setting.
//
// It is deliberately independent of relay.secret_key: the metrics token is a
// scrape credential, not a signing key.
func GetMetricsToken() string {
	return strings.TrimSpace(viper.GetString("metrics.token"))
}

// --- Hash content store ---

// bindHashStoreEnv maps the cache keys onto the env names operators and the
// RustFS/AWS documentation already use. CACHE_DIR, CACHE_CAPACITY and
// CACHE_MAX_SIZE need no explicit binding: dots → underscores already match.
// S3_BUCKET is not CACHE_S3_BUCKET, so those four are bound by name.
func bindHashStoreEnv(v *viper.Viper) {
	for key, env := range map[string]string{
		"cache.s3.bucket":   "S3_BUCKET",
		"cache.s3.endpoint": "S3_ENDPOINT",
		"cache.s3.prefix":   "S3_PREFIX",
		"cache.s3.region":   "S3_REGION",
	} {
		if err := v.BindEnv(key, env); err != nil {
			log.Fatalf("failed to bind %s to %s: %v", key, env, err)
		}
	}
	v.SetDefault("cache.s3.region", "us-east-1")
}

// GetHashStoreConfig builds the content-store configuration and validates it, so
// a bad capacity or S3 endpoint fails at startup rather than at the first MISS.
// A nil result means the store is disabled: CACHE_DIR is the on/off switch.
func GetHashStoreConfig() (*hashstore.Config, error) {
	return hashStoreConfigFrom(viper.GetViper())
}

func hashStoreConfigFrom(v *viper.Viper) (*hashstore.Config, error) {
	dir := strings.TrimSpace(v.GetString("cache.dir"))
	if dir == "" {
		return nil, nil
	}

	capacityRaw := strings.TrimSpace(v.GetString("cache.capacity"))
	if capacityRaw == "" {
		return nil, errors.New("CACHE_CAPACITY is required when CACHE_DIR is set")
	}
	capacity, err := hashstore.ParseByteSize(capacityRaw)
	if err != nil {
		return nil, fmt.Errorf("CACHE_CAPACITY %q: %w", capacityRaw, err)
	}

	cfg := &hashstore.Config{Dir: dir, Capacity: capacity}
	if maxRaw := strings.TrimSpace(v.GetString("cache.max_size")); maxRaw != "" {
		maxSize, err := hashstore.ParseByteSize(maxRaw)
		if err != nil {
			return nil, fmt.Errorf("CACHE_MAX_SIZE %q: %w", maxRaw, err)
		}
		if maxSize > capacity {
			return nil, fmt.Errorf("CACHE_MAX_SIZE %q exceeds CACHE_CAPACITY %q", maxRaw, capacityRaw)
		}
		cfg.MaxSize = maxSize
	}

	if markRaw := strings.TrimSpace(v.GetString("cache.disk_water_mark")); markRaw != "" {
		mark, err := hashstore.ParseByteSizeOrZero(markRaw)
		if err != nil {
			return nil, fmt.Errorf("CACHE_DISK_WATER_MARK %q: %w", markRaw, err)
		}
		cfg.DiskWaterMark = mark
	}

	bucket := strings.TrimSpace(v.GetString("cache.s3.bucket"))
	if bucket != "" {
		endpoint := strings.TrimRight(strings.TrimSpace(v.GetString("cache.s3.endpoint")), "/")
		if endpoint == "" {
			return nil, errors.New("S3_ENDPOINT is required when S3_BUCKET is set")
		}
		cfg.S3 = &hashstore.S3Config{
			Bucket:   bucket,
			Endpoint: endpoint,
			Prefix:   strings.TrimSpace(v.GetString("cache.s3.prefix")),
			Region:   strings.TrimSpace(v.GetString("cache.s3.region")),
		}
	}

	// Fill CACHE_MAX_SIZE's default (10% of capacity) and validate the rest.
	if err := cfg.Normalize(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// DefaultManifestSyncInterval is the manifest refresh cadence when unset.
const DefaultManifestSyncInterval = 10 * time.Minute

// --- Active cache segment ---

// Defaults for the local active segment. active_capacity has no constant: it
// defaults to cache.max_size, the store's LRU budget.
const (
	DefaultActiveMaxEntries  = 64
	DefaultActiveIdleTimeout = 10 * time.Minute
	DefaultActiveMaxAge      = 6 * time.Hour
)

// ActiveCacheConfig describes the local active (recently used) cache segment
// the server layers beside the passive store. It is independent of the passive
// cache's runtime path; only the configuration surface is shared.
type ActiveCacheConfig struct {
	// Dir is the local cache directory (CACHE_DIR), shared with the passive
	// store. The active segment and its diskspace guard live here.
	Dir string
	// Capacity is the segment's byte budget. It defaults to cache.max_size.
	Capacity int64
	// MaxEntries bounds the number of retained entries.
	MaxEntries int
	// IdleTimeout is how long an unused entry stays in the segment.
	IdleTimeout time.Duration
	// MaxAge bounds an unfinished assembly's lifetime, even while it has readers.
	MaxAge time.Duration
	// DiskWaterMark is the shared minimum free-bytes floor; 0 disables it.
	DiskWaterMark int64
}

// GetActiveCacheConfig builds the active-segment configuration. A nil result
// means the cache is disabled: CACHE_DIR is the on/off switch, the same as for
// the passive store.
func GetActiveCacheConfig() (*ActiveCacheConfig, error) {
	return activeCacheConfigFrom(viper.GetViper())
}

func activeCacheConfigFrom(v *viper.Viper) (*ActiveCacheConfig, error) {
	if strings.TrimSpace(v.GetString("cache.dir")) == "" {
		return nil, nil
	}
	store, err := hashStoreConfigFrom(v)
	if err != nil {
		return nil, err
	}

	cfg := &ActiveCacheConfig{
		Dir:           store.Dir,
		Capacity:      store.MaxSize,
		MaxEntries:    DefaultActiveMaxEntries,
		IdleTimeout:   DefaultActiveIdleTimeout,
		MaxAge:        DefaultActiveMaxAge,
		DiskWaterMark: store.DiskWaterMark,
	}

	if raw := strings.TrimSpace(v.GetString("cache.active_capacity")); raw != "" {
		n, err := hashstore.ParseByteSizeOrZero(raw)
		if err != nil {
			return nil, fmt.Errorf("CACHE_ACTIVE_CAPACITY %q: %w", raw, err)
		}
		// An explicit zero disables the active segment. It is not a default: the
		// segment is enabled with CACHE_DIR unless one of its limits says no.
		if n == 0 {
			return nil, nil
		}
		// One active body must be adoptable: the hash store's MaxSize is both its
		// LRU budget and its largest single body, so a larger active capacity
		// would admit a body that Adopt can only reject.
		if n > store.MaxSize {
			return nil, fmt.Errorf("CACHE_ACTIVE_CAPACITY %q exceeds CACHE_MAX_SIZE %d", raw, store.MaxSize)
		}
		cfg.Capacity = n
	}

	if raw := strings.TrimSpace(v.GetString("cache.active_max_entries")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("CACHE_ACTIVE_MAX_ENTRIES %q must be a non-negative integer", raw)
		}
		if n == 0 {
			// Explicit disable, exactly like active_capacity: 0. It cannot be a
			// default because the segment is on whenever CACHE_DIR is set.
			return nil, nil
		}
		cfg.MaxEntries = n
	}

	if raw := strings.TrimSpace(v.GetString("cache.active_idle_timeout")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return nil, fmt.Errorf("CACHE_ACTIVE_IDLE_TIMEOUT %q is not a duration: %w", raw, err)
		}
		if d <= 0 {
			return nil, fmt.Errorf("CACHE_ACTIVE_IDLE_TIMEOUT %q must be positive", raw)
		}
		cfg.IdleTimeout = d
	}

	if raw := strings.TrimSpace(v.GetString("cache.active_max_age")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return nil, fmt.Errorf("CACHE_ACTIVE_MAX_AGE %q is not a duration: %w", raw, err)
		}
		if d <= 0 {
			return nil, fmt.Errorf("CACHE_ACTIVE_MAX_AGE %q must be positive", raw)
		}
		cfg.MaxAge = d
	}

	return cfg, nil
}

// Prefetch defaults. The scheduler lives only in memory; the limits bound a
// single relay's background work, not the store.
const (
	DefaultPrefetchConcurrency = 4
	DefaultPrefetchMaxTasks    = 4096
)

// GetPrefetchConcurrency is how many background refreshes one relay may run at
// once. A non-positive or missing value means the default.
func GetPrefetchConcurrency() int {
	n := viper.GetInt("prefetch.concurrency")
	if n <= 0 {
		return DefaultPrefetchConcurrency
	}
	return n
}

// GetPrefetchMaxTasks bounds the in-memory lease table. A non-positive or
// missing value means the default.
func GetPrefetchMaxTasks() int {
	n := viper.GetInt("prefetch.max_tasks")
	if n <= 0 {
		return DefaultPrefetchMaxTasks
	}
	return n
}

// GetCacheLogImmutableMiss reports whether the immutable-miss diagnostic log is
// enabled. It is off unless explicitly true; the switch is read once at startup,
// so changing it needs a restart.
func GetCacheLogImmutableMiss() bool {
	return viper.GetBool("cache.log_immutable_miss")
}

// GetManifestSyncInterval is how often the mirror manifest is revalidated. It
// must be a positive duration: a non-positive or unparsable value is an error
// rather than a silent default, so policy distribution cannot be disabled by
// accident.
func GetManifestSyncInterval() (time.Duration, error) {
	raw := strings.TrimSpace(viper.GetString("relay.manifest_sync_interval"))
	if raw == "" {
		return DefaultManifestSyncInterval, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("relay.manifest_sync_interval %q is not a duration: %w", raw, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("relay.manifest_sync_interval %q must be positive", raw)
	}
	return d, nil
}

// --- Cloudflare edge selection ---

// CFConfig values for the edge-selection engine. Zero means "use the engine's
// default"; the engine owns the defaults so they stay in one place.
func GetCfLatencyCapacity() int     { return viper.GetInt("cf.latency_capacity") }
func GetCfSpeedCapacity() int       { return viper.GetInt("cf.speed_capacity") }
func GetCfTopN() int                { return viper.GetInt("cf.top_n") }
func GetCfSeedCount() int           { return viper.GetInt("cf.seed_count") }
func GetCfSpeedSeedCount() int      { return viper.GetInt("cf.speed_seed_count") }
func GetCfLatencyURL() string       { return strings.TrimSpace(viper.GetString("cf.latency_url")) }
func GetCfSpeedURL() string         { return strings.TrimSpace(viper.GetString("cf.speed_url")) }
func GetCfLatencyMinScore() float64 { return viper.GetFloat64("cf.latency_min_score") }
func GetCfSpeedMinScore() float64   { return viper.GetFloat64("cf.speed_min_score") }
func GetCfPenalty() float64         { return viper.GetFloat64("cf.penalty") }
func GetCfFailureWindow() time.Duration {
	return viper.GetDuration("cf.failure_window")
}
func GetCfFailureThreshold() int { return viper.GetInt("cf.failure_threshold") }
func GetCfQuarantine() time.Duration {
	return viper.GetDuration("cf.quarantine")
}

func GetCfPatrolLatencyInterval() time.Duration {
	return viper.GetDuration("cf.patrol_latency_interval")
}
func GetCfPatrolSpeedInterval() time.Duration {
	return viper.GetDuration("cf.patrol_speed_interval")
}

// GetCfIntensity is the opening sweep's patience, as a fraction of one full
// cycle over the block list: the sweep stops after this many consecutive probes
// that did not improve the pool. 0.13 is ~303 probes against 2334 /24s.
func GetCfIntensity() float64 { return viper.GetFloat64("cf.intensity") }

// GetCfInterval is how long the steady state rests between single probes.
func GetCfInterval() time.Duration { return viper.GetDuration("cf.interval") }

// GetCfCandidatesFile is where the candidate snapshot lives. It lets a restart
// skip exploring every published range, and it is the successor to the old
// cf-nodes.csv (which nothing reads any more).
func GetCfCandidatesFile() string {
	if p := strings.TrimSpace(viper.GetString("cf.candidates_file")); p != "" {
		return p
	}
	return ResolveConfig("cf-candidates.csv")
}

// GetCfSnapshotInterval is how often the candidate snapshot is refreshed. It is
// also written on shutdown.
func GetCfSnapshotInterval() time.Duration {
	if d := viper.GetDuration("cf.snapshot_interval"); d > 0 {
		return d
	}
	return time.Hour
}

// GetCfBootstrapHost is resolved when no snapshot exists, to seed the first
// candidate list. Defaults to the upstream hostname: the name clients actually
// use is a better prior than a random IP per subnet.
func GetCfBootstrapHost() string {
	if h := strings.TrimSpace(viper.GetString("cf.bootstrap_host")); h != "" {
		return h
	}
	u, err := url.Parse(GetUpstreamURL())
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// GetCfInitTimeout bounds how long startup waits for the edge pools to fill.
// Exceeding it is not fatal: the relay falls back to unoptimised transport.
func GetCfInitTimeout() time.Duration {
	if d := viper.GetDuration("cf.init_timeout"); d > 0 {
		return d
	}
	return 30 * time.Second
}

// IsAcmeUpstream returns true when acme.source is not "acme" (i.e. a URL or "upstream").
func IsAcmeUpstream() bool {
	s := GetAcmeSource()
	return s != "" && s != "acme"
}

// CertPackURL returns the cert-pack endpoint for upstream cert sync.
// acme.source can be a URL origin (e.g. "https://anitya.net") or "upstream"
// which falls back to upstream.url.
func CertPackURL() string {
	s := GetAcmeSource()
	if s == "upstream" {
		s = GetUpstreamURL()
	}
	return strings.TrimRight(s, "/") + "/.mirror-relay/cert-pack"
}

// GetBaseDomains returns the list of domains this relay serves.
// Supports both config file (yaml array) and env var (JSON string):
//
//	RELAY_BASE_DOMAINS='[{"domain":"x.com","cf_api_token":"tok"}]'
var GetBaseDomains = sync.OnceValue(func() []BaseDomain {
	// Env var holds JSON; viper cannot decode it into []BaseDomain on its own.
	if raw := strings.TrimSpace(os.Getenv("RELAY_BASE_DOMAINS")); raw != "" {
		domains, err := decodeBaseDomains(raw)
		if err != nil {
			log.Fatalf("failed to parse RELAY_BASE_DOMAINS env (expect JSON array): %v", err)
		}
		return domains
	}

	// Fall back to config file
	var domains []BaseDomain
	if err := viper.UnmarshalKey("relay.base_domains", &domains); err != nil {
		log.Fatalf("failed to parse relay.base_domains: %v", err)
	}
	return domains
})

// AllDomainNames returns all domain strings (for certmagic, host matching, etc.)
func AllDomainNames() []string {
	domains := GetBaseDomains()
	names := make([]string, 0, len(domains))
	for _, d := range domains {
		if d.Domain != "" {
			names = append(names, d.Domain)
		}
	}
	return names
}

// ResolveConfig joins a filename to the config directory.
func ResolveConfig(name string) string {
	return filepath.Join(GetConfigDir(), name)
}

// --- Secret key ---

var GetSecretKey = sync.OnceValue(func() []byte {
	if sk := strings.TrimSpace(viper.GetString("relay.secret_key")); sk != "" {
		return []byte(sk)
	}
	return ensureSecretKeyFile()
})

func ensureSecretKeyFile() []byte {
	file := ResolveConfig("secret.key")

	_, err := os.Stat(file)
	if errors.Is(err, os.ErrNotExist) {
		// 0750: the service user can read it; nobody else can list the dir.
		if err := os.MkdirAll(GetConfigDir(), 0750); err != nil {
			log.Fatalf("failed to create config dir: %v", err)
		}
		key := rand.Text()
		// 0640: readable by the service group, not world-readable.
		if err := os.WriteFile(file, []byte(key), 0640); err != nil {
			log.Fatalf("failed to write secret key: %v", err)
		}
	}

	data, err := os.ReadFile(file)
	if err != nil {
		log.Fatalf("failed to read secret key: %v", err)
	}
	return bytes.TrimSpace(data)
}
