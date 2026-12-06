// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package githubrelease

import "testing"

func TestVersionCompare(t *testing.T) {
	for _, tc := range []struct {
		left, right string
		want        int
	}{
		{"v1.2.3", "v1.2.3.0", 0},
		{"v1.2.3.10", "v1.2.3.9", 1},
		{"v1.2.3.1-rc.1", "v1.2.3", 1},
		{"v1.2.3.1-rc.2", "v1.2.3.1-rc.10", -1},
		{"v1.2.3.1-rc-2", "v1.2.3.1-rc-10", 1},
		{"v1.2.3.1-1.gabc", "v1.2.3.1", -1},
		{"v1.2.3.999999999999999999999", "v1.2.4", -1},
		{"1.2.3+build.2", "v1.2.3.0", 0},
		{"v1.2", "v1.2.0", 0},
	} {
		a, aOK := ParseVersion(tc.left)
		b, bOK := ParseVersion(tc.right)
		if !aOK || !bOK || a.Compare(b) != tc.want || b.Compare(a) != -tc.want {
			t.Errorf("compare %q and %q = %d (valid: %t, %t), want %d", tc.left, tc.right, a.Compare(b), aOK, bOK, tc.want)
		}
	}
}

func TestParseComponentTag(t *testing.T) {
	for _, tc := range []struct {
		tag     string
		ok, pre bool
	}{
		{"v1.2.3", true, false},
		{"v1.2.3.10-rc.1", true, true},
		{"edge-v1.2.3-canary.7", true, true},
		{"tunnel-v1.2.3", false, false},
		{"edge-v1.2.3.4", false, false},
		{"1.2.3", false, false},
		{"v1.2", false, false},
		{"v1.2.3.01", false, false},
		{"v1.2.3.", false, false},
		{"v1.2.3.4.5", false, false},
		{"v1.2.3.4-rc.01", false, false},
		{"v1.2.3+build", false, false},
	} {
		v, ok := ParseComponentTag(tc.tag, "edge-")
		if ok != tc.ok || v.IsPrerelease() != tc.pre {
			t.Errorf("parse %q = valid %t, prerelease %t; want %t, %t", tc.tag, ok, v.IsPrerelease(), tc.ok, tc.pre)
		}
	}
}

func TestMatchesComponentTag(t *testing.T) {
	for _, tc := range []struct {
		tag, report string
		want        bool
	}{
		{"v1.2.3.4", "1.2.3.4", true},
		{"v1.2.3.4", "v1.2.3.4", true},
		{"v1.2.3.4", "tunnel-v1.2.3.4", false},
		{"v1.2.3", "1.2.3.0", false},
		{"v1.2.3.4-rc.2", "1.2.3.4-rc.1", false},
		{"tunnel-v1.2.3-rc.1", "1.2.3-rc.1", true},
		{"", "", false},
	} {
		if got := MatchesComponentTag(tc.tag, tc.report, "tunnel-"); got != tc.want {
			t.Errorf("match %q and %q = %t, want %t", tc.tag, tc.report, got, tc.want)
		}
	}
}
