package main

import (
	"strings"
	"testing"
)

func TestVersionParsingAndOrdering(t *testing.T) {
	tests := []struct {
		ecosystem string
		older     string
		newer     string
		equal     bool
	}{
		{"plain", "1.9.0", "1.10.0", false},
		{"wren", "1.4.0-rc.2", "1.4.0", false},
		{"wren", "1.4.0-rc.2", "1.4.0-rc.10", false},
		{"wren", "1.4.0-rc", "1.4.0-2", false},
		{"wren", "1.4.0+build.1", "1.4.0+build.2", true},
		{"heron", "1!9.9", "2!0.0", false},
		{"heron", "1.2", "1.2.0.0", true},
		{"heron", "1.0.dev2", "1.0a1", false},
		{"heron", "1.0rc1", "1.0", false},
		{"heron", "1.0", "1.0.post1", false},
		{"crane", "1.0~rc1", "1.0", false},
		{"crane", "1.0", "1.0-1", false},
		{"crane", "1.09", "1.9", true},
		{"crane", "1:9.9", "2:0.9", false},
	}
	for _, tt := range tests {
		a, err := parseVersion(tt.ecosystem, tt.older)
		if err != nil {
			t.Errorf("%s %q rejected: %v", tt.ecosystem, tt.older, err)
			continue
		}
		b, err := parseVersion(tt.ecosystem, tt.newer)
		if err != nil {
			t.Errorf("%s %q rejected: %v", tt.ecosystem, tt.newer, err)
			continue
		}
		if tt.equal {
			if !sameVersion(a, b) {
				t.Errorf("%s versions %q and %q should be equal", tt.ecosystem, tt.older, tt.newer)
			}
		} else if !versionLess(a, b) {
			t.Errorf("%s expected %q < %q", tt.ecosystem, tt.older, tt.newer)
		}
	}
}

func TestInvalidEcosystemVersions(t *testing.T) {
	tests := []struct {
		ecosystem string
		version   string
	}{
		{"plain", "01.0.0"},
		{"plain", "1.0"},
		{"wren", "1.0.0-01"},
		{"wren", "1.0.0-rc..1"},
		{"wren", "1.0.0+bad_underscore"},
		{"heron", "1.0.0.0.0.0"},
		{"heron", "1.0.0-rc1"},
		{"heron", "01.2"},
		{"crane", "1.1234567890"},
		{"crane", "1.2-"},
		{"other", "1.0.0"},
	}
	for _, tt := range tests {
		if _, err := parseVersion(tt.ecosystem, tt.version); err == nil {
			t.Errorf("accepted invalid %s version %q", tt.ecosystem, tt.version)
		}
	}
}

func TestVersionLengthLimit(t *testing.T) {
	if _, err := parseVersion("wren", "1.0.0+"+strings.Repeat("a", 60)); err == nil {
		t.Fatal("accepted version longer than 64 characters")
	}
}
