package media

import (
	"strings"
	"testing"
)

func TestWebUserAgentPlatform(t *testing.T) {
	for _, tc := range []struct{ os, arch, platform string }{
		{"darwin", "arm64", "Macintosh; Intel Mac OS X 10_15_7"},
		{"darwin", "amd64", "Macintosh; Intel Mac OS X 10_15_7"},
		{"windows", "amd64", "Windows NT 10.0; Win64; x64"},
		{"linux", "amd64", "X11; Linux x86_64"},
		{"linux", "arm64", "X11; Linux aarch64"},
		{"android", "arm64", "Linux; Android"},
	} {
		t.Run(tc.os+"/"+tc.arch, func(t *testing.T) {
			if ua := webUserAgent(tc.os, tc.arch); !strings.Contains(ua, "("+tc.platform+")") || !strings.Contains(ua, "Chrome/") {
				t.Errorf("unexpected web UA: %q", ua)
			}
		})
	}
}
