package media

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var contentRange = regexp.MustCompile(`^bytes ([0-9]+)-([0-9]+)/([0-9]+)$`)
var unsatisfied = regexp.MustCompile(`^bytes \*/[0-9]+$`)

type span struct{ start, end, total int64 }

func parseSpan(s string) (span, bool) {
	found := contentRange.FindStringSubmatch(s)
	if found == nil {
		return span{}, false
	}
	a, e1 := strconv.ParseInt(found[1], 10, 64)
	z, e2 := strconv.ParseInt(found[2], 10, 64)
	n, e3 := strconv.ParseInt(found[3], 10, 64)
	return span{a, z, n}, e1 == nil && e2 == nil && e3 == nil && a <= z && z < n
}
func requestedRange(header string, n int64) (int64, int64, bool) {
	if !strings.HasPrefix(header, "bytes=") || n < 1 {
		return 0, 0, false
	}
	left, right, ok := strings.Cut(strings.TrimPrefix(header, "bytes="), "-")
	if !ok {
		return 0, 0, false
	}
	if left == "" {
		suffix, err := strconv.ParseInt(right, 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, false
		}
		return max(0, n-suffix), n - 1, true
	}
	start, err := strconv.ParseInt(left, 10, 64)
	if err != nil || start < 0 || start >= n {
		return 0, 0, false
	}
	if right == "" {
		return start, n - 1, true
	}
	end, err := strconv.ParseInt(right, 10, 64)
	return start, min(end, n-1), err == nil && end >= start
}
func validEncoding(h http.Header) bool {
	return h.Get("Content-Encoding") == "" || strings.EqualFold(h.Get("Content-Encoding"), "identity")
}
func (b *Broker) relay(w http.ResponseWriter, req *http.Request, r Resource) error {
	byteRange, ifRange := req.Header.Get("Range"), req.Header.Get("If-Range")
	res, err := b.Fetch(req.Context(), r, req.Method, byteRange, ifRange)
	if (r.Purpose == Image || r.Purpose == WeiboImage) && req.Context().Err() == nil &&
		(err != nil || (res != nil && (res.StatusCode == 502 || res.StatusCode == 503 || res.StatusCode == 504))) {
		if res != nil && res.Body != nil {
			res.Body.Close()
		}
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-req.Context().Done():
			timer.Stop()
			return req.Context().Err()
		case <-timer.C:
		}
		res, err = b.Fetch(req.Context(), r, req.Method, byteRange, ifRange)
	}
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var positions span
	if !validEncoding(res.Header) {
		return errors.New("upstream changed representation encoding")
	}
	switch res.StatusCode {
	case 200:
		positions = span{0, res.ContentLength - 1, res.ContentLength}
	case 206:
		var ok bool
		positions, ok = parseSpan(res.Header.Get("Content-Range"))
		start, end, valid := requestedRange(byteRange, positions.total)
		if !ok || !valid || positions.start != start || positions.end != end ||
			res.ContentLength >= 0 && res.ContentLength != positions.end-positions.start+1 {
			return errors.New("invalid upstream content range")
		}
	case 416:
		if !unsatisfied.MatchString(res.Header.Get("Content-Range")) {
			return errors.New("invalid upstream unsatisfied range")
		}
	default:
		return fmt.Errorf("upstream media HTTP %d", res.StatusCode)
	}
	mimeType := r.MIME
	if mimeType == "" {
		mimeType = res.Header.Get("Content-Type")
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	if (r.Purpose == Image || r.Purpose == WeiboImage) && !strings.HasPrefix(mimeType, "image/") {
		return errors.New("media is not an image")
	}
	if (r.Purpose == Image || r.Purpose == WeiboImage) && strings.HasPrefix(mimeType, "image/svg") {
		return errors.New("active image format forbidden")
	}
	for _, key := range []string{"Accept-Ranges", "Content-Range", "ETag", "Last-Modified"} {
		if val := res.Header.Get(key); val != "" {
			w.Header().Set(key, val)
		}
	}
	if res.StatusCode == 416 {
		w.Header().Set("Content-Length", "0")
	} else if positions.total >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(positions.end-positions.start+1, 10))
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(res.StatusCode)
	if req.Method == "HEAD" || res.StatusCode == 416 {
		return nil
	}
	body := io.Reader(res.Body)
	if positions.total >= 0 {
		body = io.LimitReader(body, positions.end-positions.start+1)
	}
	written := stream(w, body)
	if positions.total < 0 || written == positions.end-positions.start+1 {
		return nil
	}
	etag := res.Header.Get("ETag")
	if len(etag) < 2 || etag[0] != '"' || req.Context().Err() != nil {
		return nil
	}
	next := positions.start + written
	res.Body.Close()
	retry, err := b.Fetch(req.Context(), r, "GET", fmt.Sprintf("bytes=%d-%d", next, positions.end), etag)
	if err != nil {
		return nil
	}
	defer retry.Body.Close()
	recovered, ok := parseSpan(retry.Header.Get("Content-Range"))
	sameURL := res.Request != nil && retry.Request != nil && res.Request.URL.String() == retry.Request.URL.String()
	if retry.StatusCode == 206 && ok && sameURL && validEncoding(retry.Header) && retry.Header.Get("ETag") == etag &&
		retry.Header.Get("Content-Type") == res.Header.Get("Content-Type") &&
		recovered == (span{next, positions.end, positions.total}) &&
		(retry.ContentLength < 0 || retry.ContentLength == positions.end-next+1) {
		stream(w, io.LimitReader(retry.Body, positions.end-next+1))
	}
	return nil
}
func stream(w http.ResponseWriter, body io.Reader) int64 {
	var total int64
	buf := make([]byte, 48<<10)
	controller := http.NewResponseController(w)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			controller.SetWriteDeadline(time.Now().Add(15 * time.Second))
			n, writeErr := w.Write(buf[:n])
			total += int64(n)
			if writeErr != nil {
				return total
			}
			if flushErr := controller.Flush(); flushErr != nil && !errors.Is(flushErr, http.ErrNotSupported) {
				return total
			}
		}
		if err != nil {
			return total
		}
	}
}
