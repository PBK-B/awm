package version

import (
	"runtime/debug"
	"testing"
)

func TestBuildVersion(t *testing.T) {
	settings := []debug.BuildSetting{
		{Key: "vcs.revision", Value: "abcdef123456"},
		{Key: "vcs.modified", Value: "true"},
	}
	for _, tt := range []struct {
		name     string
		version  string
		settings []debug.BuildSetting
		want     string
	}{
		{"tagged module", "v0.0.2", nil, "v0.0.2"},
		{"pseudo-version", "v0.0.3-0.20261130092330-abcdef123456", nil, "v0.0.3-0.20261130092330-abcdef123456"},
		{"local checkout", "(devel)", settings, "v0.0.1-dev.abcdef12.dirty"},
		{"tagged local checkout", "v0.0.2+dirty", settings, "v0.0.1-dev.abcdef12.dirty"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			info := &debug.BuildInfo{Main: debug.Module{Version: tt.version}, Settings: tt.settings}
			if got := buildVersion(info); got != tt.want {
				t.Fatalf("buildVersion = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDevVersion(t *testing.T) {
	got := devVersion("abcdef123456", false)
	if got != "v0.0.1-dev.abcdef12" {
		t.Fatalf("devVersion = %q", got)
	}
}

func TestDevVersionDirty(t *testing.T) {
	got := devVersion("abcdef123456", true)
	if got != "v0.0.1-dev.abcdef12.dirty" {
		t.Fatalf("devVersion dirty = %q", got)
	}
}

func TestReleaseVersion(t *testing.T) {
	got := releaseVersion("v1.2.3", "abcdef123456", false)
	if got != "v1.2.3-rc.abcdef12" {
		t.Fatalf("releaseVersion = %q", got)
	}
}

func TestReleaseVersionAddsVPrefix(t *testing.T) {
	got := releaseVersion("1.2.3", "abcdef123456", false)
	if got != "v1.2.3-rc.abcdef12" {
		t.Fatalf("releaseVersion = %q", got)
	}
}

func TestReleaseVersionDirty(t *testing.T) {
	got := releaseVersion("v1.2.3", "abcdef123456", true)
	if got != "v1.2.3-rc.abcdef12.dirty" {
		t.Fatalf("releaseVersion = %q", got)
	}
}

func TestParseDirty(t *testing.T) {
	if !parseDirty("dirty") || !parseDirty("true") || !parseDirty("1") {
		t.Fatal("expected dirty values to parse true")
	}
	if parseDirty("") || parseDirty("false") {
		t.Fatal("expected clean values to parse false")
	}
}
