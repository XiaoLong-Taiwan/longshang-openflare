// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package githubrelease

import (
	"strings"

	"golang.org/x/mod/semver"
)

// Version 用於排序；GitHub 查詢及附件名稱仍使用原始 tag。
type Version struct {
	core       string
	fourth     string
	prerelease string
}

// ParseVersion 也接受 Server 歷史版本的省略段、裸版本與 build metadata。
func ParseVersion(raw string) (Version, bool) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "v") {
		raw = "v" + raw
	}
	end := strings.IndexAny(raw, "-+")
	if end < 0 {
		end = len(raw)
	}
	fourth := "v0"
	if strings.Count(raw[:end], ".") == 3 {
		lastDot := strings.LastIndexByte(raw[:end], '.')
		fourth = "v" + raw[lastDot+1:end]
		if !semver.IsValid(fourth) {
			return Version{}, false
		}
		raw = raw[:lastDot] + raw[end:]
	}
	if !semver.IsValid(raw) {
		return Version{}, false
	}
	pre := semver.Prerelease(raw)
	return Version{core: strings.TrimSuffix(semver.Canonical(raw), pre), fourth: fourth, prerelease: pre}, true
}

// ParseComponentTag 接受統一 tag 及指定元件的舊 tag，兩者皆須有完整版本段。
func ParseComponentTag(tag, legacyPrefix string) (Version, bool) {
	if len(tag) > 64 || strings.TrimSpace(tag) != tag || strings.Contains(tag, "+") {
		return Version{}, false
	}
	version := strings.TrimPrefix(tag, legacyPrefix)
	core, _, _ := strings.Cut(version, "-")
	dots := strings.Count(core, ".")
	if !strings.HasPrefix(version, "v") || dots < 2 || dots > 3 || (version != tag && dots != 2) {
		return Version{}, false
	}
	return ParseVersion(version)
}

// IsPrerelease 判斷版本是否帶有 SemVer 預發行後綴。
func (v Version) IsPrerelease() bool { return v.prerelease != "" }

// Compare 依序比較前三段、第四段（缺省為零）及 SemVer 預發行後綴。
func (v Version) Compare(other Version) int {
	if result := semver.Compare(v.core, other.core); result != 0 {
		return result
	}
	if result := semver.Compare(v.fourth, other.fourth); result != 0 {
		return result
	}
	return semver.Compare("v0.0.0"+v.prerelease, "v0.0.0"+other.prerelease)
}

// MatchesComponentTag 只接受原始 tag 或其回報版本，不把排序相等的 tag 視為同一個。
func MatchesComponentTag(tag, reported, legacyPrefix string) bool {
	if tag == reported {
		return tag != ""
	}
	if _, ok := ParseComponentTag(tag, legacyPrefix); !ok {
		return false
	}
	version := strings.TrimPrefix(tag, legacyPrefix)
	return reported == version || reported == strings.TrimPrefix(version, "v")
}
