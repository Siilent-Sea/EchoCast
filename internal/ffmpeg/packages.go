package ffmpeg

// Package describes the immutable npm archive and its one executable entry.
type Package struct {
	Tool, Name, Version, Entry string
	Integrity, SHA1            string
	ArchiveBytes, BinaryBytes  int64
}

const toolPackageVersion = "9.0.1"

// The published tarballs contain FFmpeg 9.0.2. The official registry and the
// npmmirror CDN were checked against both digests before pinning these values.
var toolPackages = map[string][2]Package{
	"darwin/arm64": {
		{Tool: "ffmpeg", Name: "@seankit/ffmpeg-darwin-arm64", Version: toolPackageVersion, Entry: "package/bin/ffmpeg",
			Integrity: "sha512-h1+K+Yl8zQ3Dzo/Jj5oTPSTAKvx9AzWlTqQr8Vx3+wgfTqwH+7qfHA1YWFyyduItwzJ9Bw5PQqo5k+nN2CZL9g==", SHA1: "a6a47827e1eb221b0de2fe96bf7bb3b022e618af", ArchiveBytes: 29696004, BinaryBytes: 66332880},
		{Tool: "ffprobe", Name: "@seankit/ffprobe-darwin-arm64", Version: toolPackageVersion, Entry: "package/bin/ffprobe",
			Integrity: "sha512-2UHNN+L1h8/YG1LCIqf7cRtfXCMruB0is2cdCPVepx5k8nb3w5SxcQQMrhMn4x6RnKGI1qyO1CiAW2rS8MIGzA==", SHA1: "52e7ec3c9d9170db947d827c38230cd6bfa10655", ArchiveBytes: 29615655, BinaryBytes: 66158064},
	},
	"darwin/amd64": {
		{Tool: "ffmpeg", Name: "@seankit/ffmpeg-darwin-x64", Version: toolPackageVersion, Entry: "package/bin/ffmpeg",
			Integrity: "sha512-/gYyy/5Hx/EyxnECFxYap3x7JMFa6L6dtAkKN8MvE7mlmF7mwtXoeS5NvDUdO7qpRkLlvmKG6KeGRzCkRRKW7Q==", SHA1: "863e3d000e0e391e3d98e9149ad21b7299d52331", ArchiveBytes: 34431768, BinaryBytes: 94769296},
		{Tool: "ffprobe", Name: "@seankit/ffprobe-darwin-x64", Version: toolPackageVersion, Entry: "package/bin/ffprobe",
			Integrity: "sha512-MEh6hwt/Z2mzRP+DCJW5mLw+kMlbE22sczfgmRm0qeyHi/Pe27eN9t8KoQfqBIz1mrLFtS9PhUGxM4mmxAaSAQ==", SHA1: "50b18dc7473e8ef454bdd6e4d42cc5735bfcc556", ArchiveBytes: 34330864, BinaryBytes: 94594080},
	},
	"windows/amd64": {
		{Tool: "ffmpeg", Name: "@seankit/ffmpeg-win32-x64", Version: toolPackageVersion, Entry: "package/bin/ffmpeg.exe",
			Integrity: "sha512-mWrCqcLWBgG186mwg0o0GRyPQ7dDW6WMjmJeD0FDjtBftgUaJrSXFgr4Czdm1WBfz/5Wp4aZZEM3p/hUA0knAg==", SHA1: "ec730390a92328561b14d03f8d0070bb909209b9", ArchiveBytes: 39620321, BinaryBytes: 105423872},
		{Tool: "ffprobe", Name: "@seankit/ffprobe-win32-x64", Version: toolPackageVersion, Entry: "package/bin/ffprobe.exe",
			Integrity: "sha512-YId+vRtsdafoTjNGggzjNyYA7MUzZ5R/C4sXeYqo1dJzcjeun0dCXGEs1fmoH+iNrMwu2IMliuy976emUEFQOg==", SHA1: "9829ae54896c8137de050b4ef85d0717be3ad4af", ArchiveBytes: 39510567, BinaryBytes: 105221120},
	},
	"linux/amd64": {
		{Tool: "ffmpeg", Name: "@seankit/ffmpeg-linux-x64", Version: toolPackageVersion, Entry: "package/bin/ffmpeg",
			Integrity: "sha512-jg1gJJdGM/RXukmQFkSQ2n4uKWR/k3foM5Ck4zz/zNbAuiaOjPv6cxPl/hGLexVjOKLIcWPrHtNcHz+hdby29A==", SHA1: "3152303c066ca2dbfccad1e57f0ba879178e3434", ArchiveBytes: 69695288, BinaryBytes: 173534088},
		{Tool: "ffprobe", Name: "@seankit/ffprobe-linux-x64", Version: toolPackageVersion, Entry: "package/bin/ffprobe",
			Integrity: "sha512-nMqSTrHJQwxo/dZw/+bdSFkM8Mz3wvU2vS34PUlsncuwiuKemDVFS7nHo67PS+D7KqXiZ4r+KpW1VjV5TRZlmA==", SHA1: "c36f206b43fcce833e85f84acac854a07cbf1a24", ArchiveBytes: 69570574, BinaryBytes: 173300552},
	},
}
