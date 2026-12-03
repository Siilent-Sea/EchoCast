package media

import "runtime"

// WebUserAgent is shared by the web API, its media relay and the live WebSocket.
var WebUserAgent = webUserAgent(runtime.GOOS, runtime.GOARCH)

func webUserAgent(goos, arch string) string {
	platform := goos + "; " + arch
	switch goos {
	case "windows":
		platform = "Windows NT 10.0"
		switch arch {
		case "amd64":
			platform += "; Win64; x64"
		case "arm64":
			platform += "; ARM64"
		}
	case "darwin":
		// Chromium's reduced macOS token is the same on Intel and Apple Silicon.
		platform = "Macintosh; Intel Mac OS X 10_15_7"
	case "linux":
		switch arch {
		case "amd64":
			arch = "x86_64"
		case "arm64":
			arch = "aarch64"
		}
		platform = "X11; Linux " + arch
	case "android":
		platform = "Linux; Android"
	}
	return "Mozilla/5.0 (" + platform + ") AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
}
