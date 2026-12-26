package asset

// CleanBinaryName and its cleanup tables are ported from mise's
// src/backend/static_helpers.rs and platform_tokens.rs.

import (
	"regexp"
	"strings"
)

var versionSuffixPattern = regexp.MustCompile(`[-_]v?[0-9]+(\.[0-9]+)*(-[a-zA-Z0-9]+(\.[0-9]+)?)?$`)

// CleanBinaryName removes platform and version suffixes from a raw executable
// filename while preserving recognized executable extensions. An empty
// toolName disables the optional tool-name hint.
func CleanBinaryName(name, toolName string) string {
	nameWithoutExt, extension := name, ""
	if dot := strings.LastIndex(name, "."); dot >= 0 {
		potentialExt := name[dot+1:]
		for _, executableExt := range []string{"exe", "bat", "cmd", "sh", "ps1", "app", "AppImage", "run", "bin"} {
			if potentialExt == executableExt {
				nameWithoutExt, extension = name[:dot], name[dot:]
				break
			}
		}
	}
	withExt := func(cleaned string) string { return cleaned + extension }
	cleaned := nameWithoutExt

	if stripped, ok := stripPlatformTokenSuffix(cleaned); ok {
		return withExt(cleanVersionSuffix(stripped, toolName))
	}

	for _, osToken := range binaryOSTokens {
		if !strings.Contains(cleaned, osToken) {
			continue
		}
		for _, archToken := range binaryArchTokens {
			if !strings.Contains(cleaned, archToken) {
				continue
			}
			patterns := []string{
				"-" + osToken + "-" + archToken,
				"-" + osToken + "_" + archToken,
				"_" + osToken + "-" + archToken,
				"_" + osToken + "_" + archToken,
				"-" + archToken + "-" + osToken,
				"_" + archToken + "_" + osToken,
			}
			for _, pattern := range patterns {
				if pos := strings.LastIndex(cleaned, pattern); pos >= 0 {
					return withExt(cleanVersionSuffix(cleaned[:pos], toolName))
				}
			}
		}
	}

	for _, token := range binaryOSTokens {
		if stripped, ok := stripSingleTokenSuffix(cleaned, token); ok {
			return withExt(cleanVersionSuffix(stripped, toolName))
		}
	}
	for _, token := range binaryArchTokens {
		if stripped, ok := stripSingleTokenSuffix(cleaned, token); ok {
			return withExt(cleanVersionSuffix(stripped, toolName))
		}
	}
	return withExt(cleanVersionSuffix(cleaned, toolName))
}

func stripSingleTokenSuffix(name, token string) (string, bool) {
	for _, pattern := range []string{"-" + token, "_" + token} {
		if pos := strings.LastIndex(name, pattern); pos >= 0 {
			after := name[pos+len(pattern):]
			if (after == "" || after[0] == '-' || after[0] == '_') && pos > 0 {
				return name[:pos], true
			}
		}
	}
	return name, false
}

func stripPlatformTokenSuffix(name string) (string, bool) {
	for index := len(name) - 1; index >= 0; index-- {
		if name[index] != '-' && name[index] != '_' {
			continue
		}
		if separatorInsidePlatformToken(name, index) {
			continue
		}
		suffix := name[index+1:]
		tokens := strings.FieldsFunc(suffix, func(r rune) bool { return r == '-' || r == '_' })
		if len(tokens) < 2 {
			continue
		}
		hasOS, hasArch, valid := false, false, true
		for _, token := range tokens {
			if !isPlatformOrVersionToken(token) {
				valid = false
				break
			}
			hasOS = hasOS || isOSToken(token)
			hasArch = hasArch || isArchToken(token)
		}
		if valid && hasOS && hasArch && index > 0 {
			return name[:index], true
		}
	}
	return name, false
}

func separatorInsidePlatformToken(name string, index int) bool {
	if name[index] != '_' {
		return false
	}
	tokenStart := strings.LastIndexAny(name[:index], "-_") + 1
	tokenEnd := len(name)
	if next := strings.IndexAny(name[index+1:], "-_"); next >= 0 {
		tokenEnd = index + 1 + next
	}
	return isPlatformOrVersionToken(name[tokenStart:tokenEnd])
}

func cleanVersionSuffix(name, toolName string) string {
	match := versionSuffixPattern.FindStringIndex(name)
	if match == nil {
		return name
	}
	withoutVersion := name[:match[0]]
	if toolName != "" {
		if withoutVersion == toolName || strings.Contains(toolName, withoutVersion) || strings.Contains(withoutVersion, toolName) {
			return withoutVersion
		}
		return name
	}
	if withoutVersion != "" && !strings.HasSuffix(withoutVersion, "-") && !strings.HasSuffix(withoutVersion, "_") {
		return withoutVersion
	}
	return name
}
