package ffmpeg

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"

	"echocast/internal/media"
)

func testArchive(t *testing.T, entries []tar.Header) []byte {
	t.Helper()
	var raw bytes.Buffer
	zipped := gzip.NewWriter(&raw)
	writer := tar.NewWriter(zipped)
	for _, item := range entries {
		if err := writer.WriteHeader(&item); err != nil {
			t.Fatal(err)
		}
		if item.Size > 0 {
			if _, err := writer.Write(bytes.Repeat([]byte("x"), int(item.Size))); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatal(err)
	}
	return raw.Bytes()
}

func TestExtractOnlyExpectedBinary(t *testing.T) {
	pkg := Package{Entry: "package/bin/ffmpeg", BinaryBytes: 4}
	binary := tar.Header{Name: pkg.Entry, Typeflag: tar.TypeReg, Size: pkg.BinaryBytes}
	for _, fixture := range []struct {
		name    string
		entries []tar.Header
		valid   bool
	}{
		{"expected", []tar.Header{{Name: "package/README.md", Typeflag: tar.TypeReg, Size: 2}, binary}, true},
		{"traversal", []tar.Header{binary, {Name: "package/bin/../../../escaped", Typeflag: tar.TypeReg, Size: 1}}, false},
		{"absolute", []tar.Header{{Name: "/outside", Typeflag: tar.TypeReg, Size: 1}, binary}, false},
		{"windows traversal", []tar.Header{{Name: "package/bin/..\\output", Typeflag: tar.TypeReg, Size: 1}, binary}, false},
		{"link", []tar.Header{{Name: "package/bin/link", Typeflag: tar.TypeSymlink, Linkname: "../../ffprobe"}, binary}, false},
		{"hardlink", []tar.Header{{Name: pkg.Entry, Typeflag: tar.TypeLink, Linkname: "file"}}, false},
		{"device", []tar.Header{{Name: pkg.Entry, Typeflag: tar.TypeChar}, binary}, false},
		{"duplicate", []tar.Header{binary, binary}, false},
		{"wrong tool", []tar.Header{{Name: "package/bin/ffprobe", Typeflag: tar.TypeReg, Size: 1}}, false},
		{"unexpected size", []tar.Header{{Name: pkg.Entry, Typeflag: tar.TypeReg, Size: 3}}, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var output bytes.Buffer
			err := extractBinary(context.Background(), bytes.NewReader(testArchive(t, fixture.entries)), &output, pkg)
			if fixture.valid {
				if err != nil || output.String() != "xxxx" {
					t.Fatalf("binary=%q error=%v", output.String(), err)
				}
			} else if !errors.Is(err, errArchive) {
				t.Fatalf("malformed archive error %v", err)
			}
		})
	}
	damaged := testArchive(t, []tar.Header{binary})
	damaged[len(damaged)-8] ^= 0x80
	if err := extractBinary(context.Background(), bytes.NewReader(damaged), io.Discard, pkg); !errors.Is(err, errArchive) {
		t.Fatalf("unvalidated gzip trailer: %v", err)
	}
}

type installTransport func(*http.Request) (*http.Response, error)

func (f installTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMirrorRedirectsAreProviderScoped(t *testing.T) {
	cases := []struct {
		mirror   Mirror
		redirect string
		want     bool
	}{
		{NPMMirror, "https://cdn.npmmirror.com/packages/archive.tgz", true},
		{NPMJS, "https://registry.npmjs.org/archive.tgz", true},
		{NPMJS, "https://cdn.npmmirror.com/archive.tgz", false},
		{NPMMirror, "http://cdn.npmmirror.com/archive.tgz", false},
		{NPMMirror, "https://cdn.npmmirror.com.evil.invalid/archive.tgz", false},
		{NPMMirror, "https://cdn.npmmirror.com:444/archive.tgz", false},
		{NPMMirror, "https://secret@cdn.npmmirror.com/archive.tgz", false},
		{NPMMirror, "https://127.0.0.1/archive.tgz", false},
		{NPMMirror, "https://169.254.169.254/archive.tgz", false},
	}
	for _, test := range cases {
		t.Run(fmt.Sprintf("%s %s", test.mirror, test.redirect), func(t *testing.T) {
			calls := 0
			client := mirrorClient(test.mirror, installTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				header := http.Header{}
				status := http.StatusOK
				if calls == 1 {
					status = http.StatusFound
					header.Set("Location", test.redirect)
				}
				if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
					t.Fatal("sent ambient credentials")
				}
				return &http.Response{StatusCode: status, Header: header, Body: http.NoBody, Request: r}, nil
			}))
			res, err := fetch(context.Background(), client, test.mirror, "https://"+test.mirror.registry()+"/fixture", "application/octet-stream")
			if res != nil {
				res.Body.Close()
			}
			if test.want {
				if err != nil || calls != 2 {
					t.Fatalf("redirect calls=%d err=%v", calls, err)
				}
			} else if !errors.Is(err, errDestination) || calls != 1 {
				t.Fatalf("unsafe redirect calls=%d err=%v", calls, err)
			}
		})
	}
	for _, host := range []string{"127.0.0.1", "169.254.169.254", "[::1]", "10.0.0.1"} {
		if conn, err := media.DialContext(context.Background(), "tcp", host+":443"); !errors.Is(err, media.ErrPolicy) {
			if conn != nil {
				conn.Close()
			}
			t.Fatalf("private dial %s: %v", host, err)
		}
	}
}
