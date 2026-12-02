package bili

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"echocast/internal/store"
)

const (
	oldSession = "fixture-old-session"
	oldCSRF    = "fixture-old-csrf"
	oldToken   = "fixture-old-token"
	newSession = "fixture-new-session"
	newCSRF    = "fixture-new-csrf"
	newToken   = "fixture-new-token"
	htmlToken  = "fixture-refresh-csrf"
)

func keepaliveFixture(t *testing.T, transport testTransport) (*Client, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credentials.json")
	doc, err := store.OpenCredentials(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Edit(func(a *store.Credentials) error {
		a.AccountGen, a.Session, a.CSRF, a.RefreshToken = 7, oldSession, oldCSRF, oldToken
		a.Buvid3 = "fixture-device"
		a.WebCookies = map[string]string{"sid": "old-sid", "DedeUserID": "7007"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return New(doc, transport), path
}

func readKeepaliveFile(t *testing.T, path string) store.Credentials {
	t.Helper()
	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cred store.Credentials
	if json.Unmarshal(blob, &cred) != nil {
		t.Fatal("invalid credential document")
	}
	return cred
}

func TestQRStoresRefreshTokenAndClearsSessionOnLogout(t *testing.T) {
	client, file := keepaliveFixture(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.Host != "passport.bilibili.com" || r.URL.Query().Get("qrcode_key") != "fixture-qr" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected QR poll request")
		}
		res := mockResponse(r, 200, `{"code":0,"data":{"code":0,"refresh_token":"fixture-qr-token"}}`)
		res.Header.Add("Set-Cookie", "SESSDATA=fixture-qr-session; Secure")
		res.Header.Add("Set-Cookie", "bili_jct=fixture-qr-csrf; Secure")
		res.Header.Add("Set-Cookie", "sid=fixture-qr-sid; Secure")
		return res, nil
	})
	now := time.Now().UTC()
	if _, err := client.Cred.Edit(func(a *store.Credentials) error {
		a.SessionExpired = true
		a.LastRefreshedAt, a.LastRefreshCheckAt = &now, &now
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if code, err := client.PollQR(t.Context(), "fixture-qr", 7); err != nil || code != 0 {
		t.Fatalf("QR code %d: %v", code, err)
	}
	snap := readKeepaliveFile(t, file)
	if snap.RefreshToken != "fixture-qr-token" || snap.Session != "fixture-qr-session" || snap.CSRF != "fixture-qr-csrf" ||
		snap.WebCookies["sid"] != "fixture-qr-sid" || snap.WebCookies["DedeUserID"] != "" || snap.SessionExpired ||
		snap.LastRefreshedAt != nil || snap.LastRefreshCheckAt != nil || snap.AccountGen != 8 {
		t.Fatal("QR failed to atomically replace all account state")
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("credential file permissions: %v %v", info, err)
		}
	}
	if _, err := client.Cred.Edit(func(a *store.Credentials) error {
		a.SessionExpired, a.LastRefreshedAt, a.LastRefreshCheckAt = true, &now, &now
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if backup := readKeepaliveFile(t, file+".bak"); backup.RefreshToken != "" || backup.SessionExpired || backup.LastRefreshedAt != nil ||
		backup.LastRefreshCheckAt != nil || backup.Session != "" || backup.CSRF != "" || len(backup.WebCookies) != 0 {
		t.Fatal("backup included refresh or session secrets")
	}
	if err := client.Change("", "", 8); err != nil {
		t.Fatal(err)
	}
	snap = readKeepaliveFile(t, file)
	if snap.RefreshToken != "" || snap.Session != "" || snap.CSRF != "" || len(snap.WebCookies) != 0 ||
		snap.SessionExpired || snap.LastRefreshedAt != nil || snap.LastRefreshCheckAt != nil || snap.AccountGen != 9 || snap.Buvid3 != "fixture-device" {
		t.Fatal("logout did not clear the account while retaining device identity")
	}
}

func TestKeepaliveCurrentExpiredAndExplicitRecheck(t *testing.T) {
	var calls int
	payload := `{"code":0,"data":{"refresh":false,"timestamp":1700000000123}}`
	client, file := keepaliveFixture(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.Host != "passport.bilibili.com" || r.URL.Path != "/x/passport-login/web/cookie/info" ||
			r.URL.Query().Get("csrf") != oldCSRF || !strings.Contains(r.Header.Get("Cookie"), "SESSDATA="+oldSession) {
			t.Error("invalid cookie info request")
		}
		return mockResponse(r, 200, payload), nil
	})
	now := time.Unix(1700000000, 0).UTC()
	client.now = func() time.Time { return now }
	worker := NewKeepalive(t.Context(), client, nil)
	if err := worker.Check(false); err != nil {
		t.Fatal(err)
	}
	get := func(expired bool, count int) {
		t.Helper()
		a := readKeepaliveFile(t, file)
		if calls != count || a.Session != oldSession || a.CSRF != oldCSRF || a.RefreshToken != oldToken || a.SessionExpired != expired ||
			a.LastRefreshedAt != nil || a.LastRefreshCheckAt == nil || !a.LastRefreshCheckAt.Equal(now) || a.AccountGen != 7 {
			t.Fatal("unexpected check state")
		}
	}
	get(false, 1)
	now = now.Add(time.Hour)
	payload = `{"code":-101,"message":"not logged in","data":null}`
	if err := worker.Check(false); err != nil {
		t.Fatal(err)
	}
	get(true, 2)
	for range 4 {
		if err := worker.Check(false); err != nil {
			t.Fatal(err)
		}
	}
	get(true, 2)
	now = now.Add(time.Hour)
	payload = `{"code":0,"data":{"refresh":false}}`
	if err := worker.Check(true); err != nil {
		t.Fatal(err)
	}
	get(false, 3)
	if err := client.Change(oldSession, oldCSRF, 7); err != nil {
		t.Fatal(err)
	}
	if err := worker.Check(true); err != nil || calls != 3 {
		t.Fatal("legacy session attempted refresh")
	}
}

func TestWebPublicKeyAndCorrespondHTML(t *testing.T) {
	block, _ := pem.Decode([]byte(webRefreshPublicKey))
	if block == nil {
		t.Fatal("missing web public key")
	}
	if fingerprint := fmt.Sprintf("%x", sha256.Sum256(block.Bytes)); fingerprint != "815e4d3478ac66d6b189d5e3d0e0918b757365dff0dd963b2c6e04051544131a" {
		t.Fatal("unexpected web public key")
	}
	path, err := correspondPath(webRefreshPublicKey, 1700000000123)
	if raw, decodeErr := hex.DecodeString(path); err != nil || decodeErr != nil || len(raw) != 128 || path != strings.ToLower(path) {
		t.Fatalf("real key OAEP output failed: %v %v", err, decodeErr)
	}
	if _, err := correspondPath("bad key", 1700000000123); !errors.Is(err, errKeepaliveKey) {
		t.Fatal("invalid key accepted")
	}
	nice := `<!-- <div id="1-name">ignored</div> --><script>const x='<div id="1-name">script</div>'</script><div class="a" id='1-name'>  fixture-csrf  </div>`
	if val, err := parseRefreshCSRF([]byte(nice)); val != "fixture-csrf" || err != nil {
		t.Fatal("failed to select the correspond div")
	}
	for _, page := range []string{`<div id="1-name">  </div>`, `<div id="1-name">token`, `<div id="2-name">token</div>`} {
		if _, err := parseRefreshCSRF([]byte(page)); !errors.Is(err, errKeepaliveResponse) {
			t.Fatal("malformed correspond page accepted")
		}
	}
}

func TestKeepaliveRotationCommitsBeforeConfirm(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	key := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))
	const stamp = int64(1700000000123)
	for _, mode := range []string{"success", "confirm-failure", "refresh-failure", "incomplete", "same-token"} {
		t.Run(mode, func(t *testing.T) {
			now := time.UnixMilli(stamp).UTC()
			var file string
			var order []string
			client, file := keepaliveFixture(t, func(r *http.Request) (*http.Response, error) {
				path := r.URL.Path
				order = append(order, path)
				if r.Header.Get("User-Agent") != UA || r.Header.Get("Referer") != webOrigin+"/" {
					t.Error("incorrect browser headers")
				}
				token, csrf := oldSession, oldCSRF
				if path == "/confirm" {
					token, csrf = newSession, newCSRF
				}
				cookie := r.Header.Get("Cookie")
				if !strings.Contains(cookie, "SESSDATA="+token) || !strings.Contains(cookie, "bili_jct="+csrf) ||
					strings.Contains(cookie, oldToken) || strings.Contains(cookie, newToken) || strings.Contains(cookie, htmlToken) {
					t.Error("upstream cookie set is wrong")
				}
				switch {
				case path == "/info":
					if r.Method != "GET" || r.URL.Query().Get("csrf") != oldCSRF {
						t.Error("incorrect cookie check")
					}
					return mockResponse(r, 200, fmt.Sprintf(`{"code":0,"data":{"refresh":true,"timestamp":%d}}`, stamp)), nil
				case strings.HasPrefix(path, "/correspond/1/"):
					encoded := strings.TrimPrefix(path, "/correspond/1/")
					data, decodeErr := hex.DecodeString(encoded)
					plain, decryptErr := rsa.DecryptOAEP(sha256.New(), rand.Reader, private, data, nil)
					if r.Method != "GET" || decodeErr != nil || decryptErr != nil || string(plain) != fmt.Sprintf("refresh_%d", stamp) ||
						encoded != strings.ToLower(encoded) {
						t.Error("OAEP payload or encoding mismatch")
					}
					order[len(order)-1] = "/correspond"
					return mockResponse(r, 200, `<div id="1-name">`+htmlToken+`</div>`), nil
				case path == "/refresh":
					checkForm(t, r, url.Values{"csrf": {oldCSRF}, "refresh_csrf": {htmlToken}, "source": {"main_web"}, "refresh_token": {oldToken}})
					if snap := readKeepaliveFile(t, file); snap.RefreshToken != oldToken || snap.LastRefreshCheckAt != nil {
						t.Error("changed old credentials before refresh response")
					}
					if mode == "refresh-failure" {
						return mockResponse(r, 503, oldToken+" "+htmlToken), nil
					}
					token := newToken
					if mode == "same-token" {
						token = oldToken
					}
					res := mockResponse(r, 200, `{"code":0,"data":{"refresh_token":"`+token+`"}}`)
					res.Header.Add("Set-Cookie", "SESSDATA="+newSession+"; Secure")
					if mode != "incomplete" {
						res.Header.Add("Set-Cookie", "bili_jct="+newCSRF+"; Secure")
					}
					res.Header.Add("Set-Cookie", "sid=; Max-Age=0")
					res.Header.Add("Set-Cookie", "DedeUserID__ckMd5=fixture-new-hash; Secure")
					res.Header.Add("Set-Cookie", "refresh_csrf="+htmlToken)
					return res, nil
				case path == "/confirm":
					checkForm(t, r, url.Values{"csrf": {newCSRF}, "refresh_token": {oldToken}})
					snap := readKeepaliveFile(t, file)
					if snap.Session != newSession || snap.CSRF != newCSRF || snap.RefreshToken != newToken ||
						snap.LastRefreshedAt == nil || !snap.LastRefreshedAt.Equal(now) || snap.LastRefreshCheckAt == nil ||
						!snap.LastRefreshCheckAt.Equal(now) || snap.AccountGen != 7 || snap.SessionExpired ||
						snap.WebCookies["DedeUserID"] != "7007" || snap.WebCookies["DedeUserID__ckMd5"] != "fixture-new-hash" || len(snap.WebCookies) != 2 {
						t.Error("confirm ran before the new credentials were fully persisted")
					}
					if mode == "confirm-failure" {
						return nil, errors.New(oldToken + " " + htmlToken)
					}
					return mockResponse(r, 200, `{"code":0}`), nil
				}
				t.Error("unexpected request")
				return mockResponse(r, 400, ""), nil
			})
			client.now = func() time.Time { return now }
			client.keepalive = keepaliveProtocol{"https://auth.fixture/info", "https://site.fixture/correspond/1/", "https://auth.fixture/refresh", "https://auth.fixture/confirm", key}
			warns := 0
			worker := NewKeepalive(t.Context(), client, func() { warns++ })
			err := worker.Check(true)
			ran := []string{"/info", "/correspond", "/refresh"}
			snap := readKeepaliveFile(t, file)
			if mode == "success" || mode == "confirm-failure" {
				ran = append(ran, "/confirm")
				if err != nil || snap.RefreshToken != newToken || (warns == 1) != (mode == "confirm-failure") {
					t.Fatal("committed rotation or confirmation warning mismatch")
				}
			} else if err == nil || warns != 0 || snap.RefreshToken != oldToken || snap.Session != oldSession || snap.CSRF != oldCSRF ||
				snap.LastRefreshCheckAt != nil || snap.LastRefreshedAt != nil {
				t.Fatal("failed refresh altered the original session")
			}
			if !slices.Equal(order, ran) {
				t.Fatalf("steps %v, want %v", order, ran)
			}
		})
	}
}

func checkForm(t *testing.T, r *http.Request, expected url.Values) {
	t.Helper()
	if r.Method != "POST" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" ||
		r.Header.Get("Origin") != webOrigin || r.ParseForm() != nil || !reflect.DeepEqual(r.PostForm, expected) {
		t.Error("incorrect refresh form")
	}
}

func TestKeepaliveCoalescesChecksAndCancelsOnShutdown(t *testing.T) {
	started, release := make(chan struct{}, 2), make(chan struct{})
	var calls atomic.Int32
	client, _ := keepaliveFixture(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-release:
			return mockResponse(r, 200, `{"code":0,"data":{"refresh":false}}`), nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	worker := NewKeepalive(ctx, client, nil)
	results := make(chan error, 2)
	go func() { results <- worker.Check(false) }()
	<-started
	go func() { results <- worker.Check(true) }()
	select {
	case <-started:
		t.Fatal("overlapping check sent a second upstream request")
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("coalesced check used %d requests", calls.Load())
	}
	client.http.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		started <- struct{}{}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	shutdown := make(chan struct{})
	go func() { worker.run(0, time.Hour, time.Millisecond); close(shutdown) }()
	<-started
	cancel()
	select {
	case <-shutdown:
	case <-time.After(time.Second):
		t.Fatal("scheduled worker did not stop")
	}
}

func TestKeepaliveInFlightCannotOverwriteNewLogin(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	client, _ := keepaliveFixture(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/x/passport-login/web/cookie/info":
			return mockResponse(r, 200, `{"code":0,"data":{"refresh":true,"timestamp":1700000000123}}`), nil
		case "/x/passport-login/web/cookie/refresh":
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			res := mockResponse(r, 200, `{"code":0,"data":{"refresh_token":"`+newToken+`"}}`)
			res.Header.Add("Set-Cookie", "SESSDATA="+newSession)
			res.Header.Add("Set-Cookie", "bili_jct="+newCSRF)
			return res, nil
		}
		if strings.HasPrefix(r.URL.Path, "/correspond/1/") {
			return mockResponse(r, 200, `<div id="1-name">`+htmlToken+`</div>`), nil
		}
		t.Error("account switch must prevent confirmation")
		return mockResponse(r, 400, ""), nil
	})
	result := make(chan error, 1)
	worker := NewKeepalive(t.Context(), client, nil)
	go func() { result <- worker.Check(true) }()
	select {
	case <-started:
	case err := <-result:
		t.Fatalf("failed before rotation could race: %v", err)
	case <-time.After(time.Second):
		t.Fatal("rotation did not reach the fixture")
	}
	if err := client.changeAccount(webCookies{session: "other-session", csrf: "other-csrf"}, "other-token", 7); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-result; !errors.Is(err, store.ErrConflict) {
		t.Fatalf("want account conflict, got %v", err)
	}
	if a := client.Cred.Read(); a.AccountGen != 8 || a.RefreshToken != "other-token" || a.LastRefreshedAt != nil || a.LastRefreshCheckAt != nil {
		t.Fatal("rotation overwrote concurrent login")
	}
}

func TestKeepaliveSchedulerBoundsTransientRetries(t *testing.T) {
	requests := make(chan time.Time, 12)
	client, _ := keepaliveFixture(t, func(r *http.Request) (*http.Response, error) {
		requests <- time.Now()
		return mockResponse(r, 503, ""), nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	worker := NewKeepalive(ctx, client, nil)
	done := make(chan struct{})
	const step = 5 * time.Millisecond
	go func() { worker.run(0, time.Hour, step); close(done) }()
	var earlier time.Time
	for n := range 5 {
		select {
		case when := <-requests:
			if n > 0 && when.Sub(earlier) < step<<(n-1) {
				t.Fatal("scheduler retried before backoff expired")
			}
			earlier = when
		case <-time.After(time.Second):
			t.Fatal("scheduler did not retry a transient failure")
		}
	}
	select {
	case <-requests:
		t.Fatal("scheduler exceeded the transient retry budget")
	case <-time.After(2 * (step << 4)):
	}
	cancel()
	<-done
}

func TestWBIRotationDoesNotReuseInFlightOldSession(t *testing.T) {
	oldStarted, release := make(chan struct{}), make(chan struct{})
	var navCalls atomic.Int32
	client, _ := keepaliveFixture(t, func(r *http.Request) (*http.Response, error) {
		navCalls.Add(1)
		first := strings.Contains(r.Header.Get("Cookie"), "SESSDATA="+oldSession)
		key := strings.Repeat("a", 32)
		if first {
			close(oldStarted)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		} else {
			key = strings.Repeat("b", 32)
		}
		return mockResponse(r, 200, fmt.Sprintf(`{"code":0,"data":{"wbi_img":{"img_url":"https://i.hdslb.com/%s.png","sub_url":"https://i.hdslb.com/%s.png"}}}`, key, key)), nil
	})
	original := client.Cred.Read()
	pending := make(chan error, 1)
	go func() {
		_, err := client.key(t.Context(), original, "")
		pending <- err
	}()
	<-oldStarted
	now := time.Now().UTC()
	newCred, err := client.Cred.Edit(func(a *store.Credentials) error {
		a.Session, a.CSRF, a.RefreshToken, a.LastRefreshedAt = newSession, newCSRF, newToken, &now
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	once, err := client.key(ctx, newCred, "")
	if err != nil || once != strings.Repeat("b", 32) {
		t.Fatalf("new session did not acquire its own WBI key: %v", err)
	}
	close(release)
	if err := <-pending; err != nil {
		t.Fatal(err)
	}
	twice, err := client.key(t.Context(), newCred, "")
	if err != nil || twice != once || navCalls.Load() != 2 {
		t.Fatal("late previous session invalidated the current WBI cache")
	}
}
