// Package asset selects Linux release assets using mise's platform heuristics.
// Ported from mise src/backend/asset_matcher.rs; see LICENSE.mise in the module root.
package asset

import (
	"fmt"
	"regexp"
	"strings"
)

// Target describes a Linux target. Arch accepts Go and mise spellings.
// Libc may be empty, which means gnu; musl detection belongs to the caller.
type Target struct {
	Arch string
	Libc string
}

// Options controls asset selection. Pattern bypasses automatic platform detection.
type Options struct {
	PreferredName string
	Pattern       string
	Matching      string
	MatchingRegex string
	Libc          string
}

type architecture int

const (
	archX64 architecture = iota
	archARM64
	archX86
	archARM
	archRISCV64
	archLoongArch64
)

type libc int

const (
	libcMSVC libc = iota
	libcGNU
	libcMusl
)

type osKind int

const (
	osLinux osKind = iota
	osMacOS
	osWindows
	osAndroid
	osOther
)

type osPattern struct {
	kind osKind
	re   *regexp.Regexp
}

var osPatterns = []osPattern{
	{osLinux, regexp.MustCompile(`(?i)(?:\b|_)(?:linux|manylinux(?:[0-9_]+)?|musllinux(?:[0-9_]+)?|ubuntu|debian|fedora|centos|rhel|alpine|arch)(?:\b|_|32|64|-)`)},
	{osMacOS, regexp.MustCompile(`(?i)(?:\b|_)(?:darwin|mac(?:osx?)?|osx)(?:\b|_)`)},
	{osWindows, regexp.MustCompile(`(?i)(?:\b|_)(?:mingw-w64|win(?:32|64|dows)?)(?:\b|_)`)},
	{osAndroid, regexp.MustCompile(`(?i)(?:\b|_)(?:android|linux|musllinux(?:[0-9_]+)?)(?:\b|_)`)},
	// mise has no BSD targets; recognize these only to reject them for Linux.
	{osOther, regexp.MustCompile(`(?i)(?:\b|_)(?:freebsd|openbsd|netbsd)(?:\b|_)`)},
}

type archPattern struct {
	arch architecture
	re   *regexp.Regexp
}

var archPatterns = []archPattern{
	{archX64, regexp.MustCompile(`(?i)(?:\b|_)(?:x86[_-]64|x64|amd64)(?:\b|_)`)},
	{archARM64, regexp.MustCompile(`(?i)(?:\b|_)(?:aarch_?64|arm_?64)(?:\b|_)`)},
	{archX86, regexp.MustCompile(`(?i)(?:\b|_)(?:x86|i386|i686)(?:\b|_)`)},
	{archARM, regexp.MustCompile(`(?i)(?:\b|_)arm(?:v[0-7])?(?:\b|_)`)},
	{archRISCV64, regexp.MustCompile(`(?i)(?:\b|_)riscv_?64(?:gc)?(?:\b|_)`)},
	{archLoongArch64, regexp.MustCompile(`(?i)(?:\b|_)loong(?:arch)?_?64(?:\b|_)`)},
}

var bareARMPattern = regexp.MustCompile(`(?i)(?:\b|_)arm(?:\b|_)`)

type libcPattern struct {
	libc libc
	re   *regexp.Regexp
}

var libcPatterns = []libcPattern{
	{libcMSVC, regexp.MustCompile(`(?i)(?:\b|_)(?:msvc)(?:\b|_)`)},
	{libcGNU, regexp.MustCompile(`(?i)(?:\b|_)(?:gnu(?:eabi(?:hf)?)?|glibc|manylinux(?:[0-9_]+)?)(?:\b|_)`)},
	{libcMusl, regexp.MustCompile(`(?i)(?:\b|_)(?:musl(?:eabi(?:hf)?)?|musllinux(?:[0-9_]+)?)(?:\b|_)`)},
}

// Pick chooses an asset name. Automatic selection keeps mise's score, exclusion,
// shortest-name and lexicographic rules. Pattern is an anchored, case-sensitive
// glob with * and ? wildcards and disables all automatic filters and scoring.
func Pick(names []string, target Target, opts Options) (string, error) {
	if opts.Pattern != "" {
		return pickByPattern(names, opts.Pattern)
	}

	arch, err := parseArchitecture(target.Arch)
	if err != nil {
		return "", err
	}
	targetLibc, optionLibc := libc(0), libc(0)
	hasTargetLibc, hasOptionLibc := false, false
	if target.Libc != "" {
		targetLibc, err = parseLibcQualifier(target.Libc)
		if err != nil {
			return "", fmt.Errorf("invalid target libc %q: %w", target.Libc, err)
		}
		hasTargetLibc = true
	}
	if opts.Libc != "" {
		optionLibc, err = parseLibc(opts.Libc)
		if err != nil {
			return "", err
		}
		hasOptionLibc = true
	}

	// Port of tool_target_libc: a target qualifier wins over the tool option;
	// the option is strict only when it chose the effective libc.
	effectiveLibc, strictLibc := libcGNU, false
	switch {
	case hasTargetLibc && hasOptionLibc:
		effectiveLibc = targetLibc
		strictLibc = targetLibc == optionLibc
	case hasTargetLibc:
		effectiveLibc = targetLibc
	case hasOptionLibc:
		effectiveLibc = optionLibc
		strictLibc = true
	}

	var matchingRegex *regexp.Regexp
	if opts.MatchingRegex != "" {
		matchingRegex, err = regexp.Compile(opts.MatchingRegex)
		if err != nil {
			return "", fmt.Errorf("invalid matching_regex %q: %w", opts.MatchingRegex, err)
		}
	}

	preferredName := opts.PreferredName
	if slash := strings.LastIndex(preferredName, "/"); slash >= 0 {
		preferredName = preferredName[slash+1:]
	}
	p := picker{
		arch:          arch,
		libc:          effectiveLibc,
		preferredName: preferredName,
	}
	best, bestScore := "", 0
	for _, name := range names {
		if opts.Matching != "" && !strings.Contains(name, opts.Matching) {
			continue
		}
		if matchingRegex != nil && !matchingRegex.MatchString(name) {
			continue
		}
		if p.scoreOS(name) < 0 || p.scoreArch(name) < 0 ||
			(strictLibc && p.scoreLibc(name) < 0) ||
			isNonExecutableAsset(name) || isMetadataAsset(name) {
			continue
		}
		score := p.score(name)
		if score <= 0 {
			continue
		}
		if best == "" || score > bestScore ||
			(score == bestScore && (len(name) < len(best) || (len(name) == len(best) && name < best))) {
			best, bestScore = name, score
		}
	}
	if best == "" {
		return "", fmt.Errorf("no matching asset found for platform linux-%s", target.Arch)
	}
	return best, nil
}

func pickByPattern(names []string, pattern string) (string, error) {
	quoted := regexp.QuoteMeta(pattern)
	quoted = strings.ReplaceAll(quoted, `\*`, `.*`)
	quoted = strings.ReplaceAll(quoted, `\?`, `.`)
	re := regexp.MustCompile(`^(?:` + quoted + `)$`)
	best := ""
	for _, name := range names {
		if !re.MatchString(name) {
			continue
		}
		if best == "" || len(name) < len(best) || (len(name) == len(best) && name < best) {
			best = name
		}
	}
	if best == "" {
		return "", fmt.Errorf("no asset matches pattern %q", pattern)
	}
	return best, nil
}

func parseArchitecture(value string) (architecture, error) {
	switch strings.ToLower(value) {
	case "x86_64", "amd64", "x64":
		return archX64, nil
	case "aarch64", "arm64":
		return archARM64, nil
	case "x86", "i386", "i686", "386":
		return archX86, nil
	case "arm":
		return archARM, nil
	case "riscv64", "riscv64gc":
		return archRISCV64, nil
	case "loongarch64", "loong64":
		return archLoongArch64, nil
	default:
		return 0, fmt.Errorf("unsupported Linux architecture %q", value)
	}
}

func parseLibc(value string) (libc, error) {
	switch strings.ToLower(value) {
	case "gnu", "glibc":
		return libcGNU, nil
	case "musl":
		return libcMusl, nil
	default:
		return 0, fmt.Errorf("unsupported Linux libc %q", value)
	}
}

func parseLibcQualifier(value string) (libc, error) {
	for _, part := range strings.Split(strings.ToLower(value), "-") {
		if part == "gnu" || part == "glibc" || part == "musl" {
			return parseLibc(part)
		}
	}
	return 0, fmt.Errorf("unsupported Linux libc %q", value)
}

type picker struct {
	arch          architecture
	libc          libc
	preferredName string
}

func (p picker) score(name string) int {
	return p.scoreOS(name) + p.scoreArch(name) + p.scoreLibc(name) +
		p.scoreAndroid(name) + scoreFormat(name) + p.scorePreferredName(name) + scoreBuildPenalties(name)
}

func (p picker) platformPart(name string) string {
	return stripToolName(name, p.preferredName)
}

func stripToolName(name, toolName string) string {
	if toolName == "" || len(name) < len(toolName) || !strings.EqualFold(name[:len(toolName)], toolName) {
		return name
	}
	rest := name[len(toolName):]
	if rest == "" {
		return rest
	}
	switch rest[0] {
	case '-', '_', '.':
		return rest
	default:
		if rest[0] >= '0' && rest[0] <= '9' {
			return rest
		}
		return name
	}
}

func (p picker) scoreOS(name string) int {
	part := p.platformPart(name)
	mismatch := false
	for _, pattern := range osPatterns {
		if !pattern.re.MatchString(part) {
			continue
		}
		if pattern.kind == osLinux {
			return 100
		}
		mismatch = true
	}
	lower := strings.ToLower(part)
	if mismatch || strings.HasSuffix(lower, ".msi") || strings.HasSuffix(lower, ".exe") {
		return -100
	}
	return 0
}

func (p picker) scoreArch(name string) int {
	part := p.platformPart(name)
	for _, pattern := range archPatterns {
		if !pattern.re.MatchString(part) {
			continue
		}
		if pattern.arch == p.arch {
			return 50
		}
		if pattern.arch == archX86 && p.arch == archX64 {
			return 5
		}
		if pattern.arch == archARM && p.arch == archARM64 && bareARMPattern.MatchString(part) {
			return 5
		}
		return -150
	}
	return 0
}

func (p picker) scoreLibc(name string) int {
	part := p.platformPart(name)
	for _, pattern := range libcPatterns {
		if pattern.re.MatchString(part) {
			if pattern.libc == p.libc {
				return 25
			}
			return -10
		}
	}
	return 0
}

func (p picker) scoreAndroid(name string) int {
	if strings.Contains(p.platformPart(name), "android") {
		return -200
	}
	return 0
}

type extractionFormat int

const (
	formatRaw extractionFormat = iota
	formatTarZst
	formatTarXz
	formatArchive
	formatZip
	formatRuntime
)

var archiveSuffixes = []string{
	".tar.gz", ".tar.xz", ".tar.bz2", ".tar.zst", ".tar",
	".tgz", ".txz", ".tbz2", ".tbz", ".tzst",
	".gz", ".xz", ".bz2", ".zst", ".zip",
}

func extractionSuffixLen(name string) int {
	lower := strings.ToLower(name)
	for _, suffix := range archiveSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return len(suffix)
		}
	}
	return 0
}

func formatOf(name string) extractionFormat {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".tar.zst"), strings.HasSuffix(lower, ".tzst"):
		return formatTarZst
	case strings.HasSuffix(lower, ".tar.xz"), strings.HasSuffix(lower, ".txz"):
		return formatTarXz
	case strings.HasSuffix(lower, ".zip"), strings.HasSuffix(lower, ".vsix"):
		return formatZip
	case strings.HasSuffix(lower, ".phar"), strings.HasSuffix(lower, ".jar"), strings.HasSuffix(lower, ".pyz"):
		return formatRuntime
	}
	// Bare .gz/.xz/.zst files are compressed programs, not archives. mise's
	// archive bonus covers tarballs and the other actual archive containers.
	for _, suffix := range []string{
		".tar.gz", ".tgz", ".tar.bz2", ".tbz2", ".tbz", ".tar",
		".tar.br", ".tbr", ".tar.lz4", ".tlz4", ".tar.sz", ".tsz",
		".7z", ".rar",
	} {
		if strings.HasSuffix(lower, suffix) {
			return formatArchive
		}
	}
	return formatRaw
}

func scoreFormat(name string) int {
	switch formatOf(name) {
	case formatTarZst:
		return 12
	case formatTarXz:
		return 11
	case formatArchive, formatRuntime:
		return 10
	case formatZip:
		return 5
	default:
		return 0
	}
}

var metadataSuffixes = []string{
	".asc", ".sig", ".sign", ".sha256", ".sha256sum", ".sha256sums",
	".sha512", ".sha512sum", ".sha512sums", ".sha1", ".sha1sum", ".sha1sums",
	".md5", ".md5sum", ".md5sums", ".b3", ".blake3", ".checksum", ".checksums",
	".minisig", ".json", ".jsonl", ".txt", ".xml", ".sbom", ".spdx", ".intoto",
	".attestation", ".pem", ".cert", ".cer", ".crt", ".key", ".pub", ".manifest",
}

func isMetadataAsset(name string) bool {
	lower := strings.ToLower(name)
	for _, suffix := range metadataSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func scoreBuildPenalties(name string) int {
	lower := strings.ToLower(name)
	penalty := 0
	if strings.Contains(lower, "debug") || strings.Contains(lower, "test") {
		penalty -= 20
	}
	if strings.HasSuffix(lower, ".artifactbundle") || strings.Contains(lower, ".artifactbundle.") {
		penalty -= 30
	}
	if strings.Contains(lower, ".app.") {
		penalty -= 100
	}
	if strings.HasSuffix(lower, ".vsix") {
		penalty -= 100
	}
	if isMetadataAsset(lower) {
		penalty -= 100
	}
	if strings.Contains(lower, "release-info") || strings.Contains(lower, "changelog") {
		penalty -= 50
	}
	return penalty
}

func isNonExecutableAsset(name string) bool {
	lower := strings.ToLower(name)
	for _, extension := range strings.Split(lower, ".") {
		switch extension {
		case "apk", "appx", "appxbundle", "deb", "dmg", "mpkg", "msi", "msix", "msixbundle", "pkg", "rpm":
			return true
		}
	}
	if strings.HasSuffix(lower, ".whl") || strings.HasSuffix(lower, ".gem") {
		return true
	}
	filename := lower
	if slash := strings.LastIndex(filename, "/"); slash >= 0 {
		filename = filename[slash+1:]
	}
	if suffixLen := extractionSuffixLen(filename); suffixLen != 0 {
		switch filename[:len(filename)-suffixLen] {
		case "source", "source-code", "src":
			return true
		}
	}
	return false
}

func (p picker) scorePreferredName(name string) int {
	if p.preferredName != "" && assetMatchesPreferredName(name, p.preferredName) {
		return 20
	}
	return 0
}

func assetMatchesPreferredName(name, preferredName string) bool {
	stem := assetNameStem(name)
	if slash := strings.LastIndex(preferredName, "/"); slash >= 0 {
		preferredName = preferredName[slash+1:]
	}
	preferredName = strings.ToLower(preferredName)
	if stem == preferredName {
		return true
	}
	if !strings.HasPrefix(stem, preferredName) || len(stem) == len(preferredName) {
		return false
	}
	rest := stem[len(preferredName):]
	if rest[0] != '-' && rest[0] != '_' && rest[0] != '.' {
		return false
	}
	for _, token := range strings.FieldsFunc(rest[1:], func(r rune) bool { return r == '-' || r == '_' || r == '.' }) {
		if !isPlatformOrVersionToken(token) {
			return false
		}
	}
	return true
}

func assetNameStem(name string) string {
	if slash := strings.LastIndex(name, "/"); slash >= 0 {
		name = name[slash+1:]
	}
	name = strings.ToLower(name)
	if suffixLen := extractionSuffixLen(name); suffixLen != 0 {
		return name[:len(name)-suffixLen]
	}
	for _, suffix := range []string{".phar", ".jar", ".pyz", ".exe", ".msi"} {
		if strings.HasSuffix(name, suffix) {
			return name[:len(name)-len(suffix)]
		}
	}
	return name
}

var binaryOSTokens = []string{
	"linux", "manylinux", "musllinux", "darwin", "macos", "osx", "windows", "win",
	"freebsd", "openbsd", "netbsd", "android", "unknown",
}

var binaryArchTokens = []string{
	"x86_64", "aarch64", "ppc64le", "ppc64", "armv7", "armv6", "arm64", "amd64", "mipsel",
	"riscv64", "s390x", "i686", "i386", "x64", "mips", "arm", "x86",
}

var preferredNameOSTokens = map[string]bool{
	"ubuntu": true, "debian": true, "fedora": true, "centos": true, "rhel": true,
	"alpine": true, "arch": true, "mac": true, "macosx": true, "win32": true,
	"win64": true, "mingw": true, "mingw32": true, "mingw64": true, "w64": true,
}

func isOSToken(token string) bool {
	if strings.HasPrefix(token, "manylinux") || strings.HasPrefix(token, "musllinux") || preferredNameOSTokens[token] {
		return true
	}
	for _, candidate := range binaryOSTokens {
		if token == candidate {
			return true
		}
	}
	return false
}

func isArchToken(token string) bool {
	if token == "64" {
		return true
	}
	for _, candidate := range binaryArchTokens {
		if token == candidate {
			return true
		}
	}
	return false
}

func isPlatformOrVersionToken(token string) bool {
	if token == "" || isOSToken(token) || isArchToken(token) {
		return true
	}
	switch token {
	case "gnu", "glibc", "musl", "msvc", "pc", "apple":
		return true
	}
	if len(token) > 1 && token[0] == 'v' && token[1] >= '0' && token[1] <= '9' {
		return true
	}
	return token[0] >= '0' && token[0] <= '9'
}
