package bili

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"echocast/internal/store"
	"golang.org/x/net/html"
	"golang.org/x/sync/singleflight"
)

// SPKI representation of the web key published in Bilibili's wasm_rsa_encrypt_bg.wasm.
const webRefreshPublicKey = `-----BEGIN PUBLIC KEY-----
MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDLgd2OAkcGVtoE3ThUREbio0Eg
Uc/prcajMKXvkCKFCWhJYJcLkcM2DKKcSeFpD/j6Boy538YXnR6VhcuUJOhH2x71
nzPjfdTcqMz7djHum0qSZA0AyCBDABUqCrfNgCiJ00Ra7GmRj+YCK1NJEuewlb40
JNrRuoEUXpabUzGB8QIDAQAB
-----END PUBLIC KEY-----`

type keepaliveProtocol struct {
	info, correspond, refresh, confirm string
	publicKeyPEM                       string
}

var webKeepalive = keepaliveProtocol{
	info:         Passport + "/x/passport-login/web/cookie/info",
	correspond:   webOrigin + "/correspond/1/",
	refresh:      Passport + "/x/passport-login/web/cookie/refresh",
	confirm:      Passport + "/x/passport-login/web/confirm/refresh",
	publicKeyPEM: webRefreshPublicKey,
}

var (
	errKeepaliveTransient = errors.New("bilibili cookie service temporarily unavailable")
	errKeepaliveRejected  = errors.New("bilibili cookie request rejected")
	errKeepaliveResponse  = errors.New("invalid bilibili cookie response")
	errKeepaliveInput     = errors.New("incomplete bilibili refresh credentials")
	errKeepaliveKey       = errors.New("invalid bilibili web refresh key")
	errKeepaliveSave      = errors.New("cannot save bilibili cookie state")
)

var webCookieNames = [...]string{"sid", "DedeUserID", "DedeUserID__ckMd5"}

type webCookies struct {
	session, csrf string
	extra         map[string]string
}

func readWebCookies(cookies []*http.Cookie, now time.Time) webCookies {
	var auth webCookies
	for _, cookie := range cookies {
		value := cookie.Value
		if cookie.MaxAge < 0 || cookie.MaxAge == 0 && !cookie.Expires.IsZero() && !cookie.Expires.After(now) {
			value = ""
		}
		switch cookie.Name {
		case "SESSDATA":
			auth.session = value
		case "bili_jct":
			auth.csrf = value
		case "sid", "DedeUserID", "DedeUserID__ckMd5":
			if auth.extra == nil {
				auth.extra = make(map[string]string, len(webCookieNames))
			}
			auth.extra[cookie.Name] = value
		}
	}
	return auth
}

func (w webCookies) apply(a *store.Credentials) {
	a.Session, a.CSRF = w.session, w.csrf
	for name, value := range w.extra {
		if value == "" {
			delete(a.WebCookies, name)
			continue
		}
		if a.WebCookies == nil {
			a.WebCookies = make(map[string]string, len(webCookieNames))
		}
		a.WebCookies[name] = value
	}
}

func correspondPath(keyPEM string, timestamp int64) (string, error) {
	block, _ := pem.Decode([]byte(keyPEM))
	if block == nil || block.Type != "PUBLIC KEY" || timestamp <= 0 {
		return "", errKeepaliveKey
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	key, ok := parsed.(*rsa.PublicKey)
	if err != nil || !ok {
		return "", errKeepaliveKey
	}
	msg := []byte("refresh_" + strconv.FormatInt(timestamp, 10))
	encrypted, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, key, msg, nil)
	if err != nil {
		return "", errKeepaliveKey
	}
	return hex.EncodeToString(encrypted), nil
}

func parseRefreshCSRF(body []byte) (string, error) {
	doc := html.NewTokenizer(bytes.NewReader(body))
	for token := doc.Next(); token != html.ErrorToken; token = doc.Next() {
		if token != html.StartTagToken {
			continue
		}
		tag, hasAttr := doc.TagName()
		if string(tag) != "div" {
			continue
		}
		for hasAttr {
			name, value, more := doc.TagAttr()
			hasAttr = more
			if string(name) != "id" || string(value) != "1-name" {
				continue
			}
			if doc.Next() != html.TextToken {
				return "", errKeepaliveResponse
			}
			csrf := strings.TrimSpace(string(doc.Text()))
			end := doc.Next()
			tag, _ := doc.TagName()
			if csrf == "" || end != html.EndTagToken || string(tag) != "div" {
				return "", errKeepaliveResponse
			}
			return csrf, nil
		}
	}
	return "", errKeepaliveResponse
}

// Use the shared Bilibili transport and token bucket, with no redirect following.
// Upstream text, response bodies, URLs and transport errors never escape this flow.
func (c *Client) keepaliveRequest(ctx context.Context, addr string, form url.Values, a store.Credentials, accept string) ([]byte, []*http.Cookie, error) {
	if err := c.wait(ctx); err != nil {
		return nil, nil, err
	}
	method := http.MethodGet
	var body io.Reader
	if form != nil {
		method = http.MethodPost
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, addr, body)
	if err != nil {
		return nil, nil, errKeepaliveResponse
	}
	req.Header.Set("User-Agent", UA)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Referer", webOrigin+"/")
	req.Header.Set("Cookie", c.Cookies(a, false))
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", webOrigin)
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, errKeepaliveTransient
	}
	defer res.Body.Close()
	if res.StatusCode >= 500 || res.StatusCode == 412 || res.StatusCode == 429 {
		return nil, nil, errKeepaliveTransient
	}
	if res.StatusCode != http.StatusOK {
		return nil, nil, errKeepaliveRejected
	}
	const maxBody = 512 << 10
	payload, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, errKeepaliveTransient
	}
	if len(payload) > maxBody {
		return nil, nil, errKeepaliveResponse
	}
	return payload, res.Cookies(), nil
}

func (c *Client) keepaliveJSON(ctx context.Context, addr string, form url.Values, a store.Credentials, dest any) (int, []*http.Cookie, error) {
	body, cookies, err := c.keepaliveRequest(ctx, addr, form, a, "application/json")
	if err != nil {
		return 0, nil, err
	}
	var reply struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &reply) != nil || reply.Code == nil {
		return 0, nil, errKeepaliveResponse
	}
	if *reply.Code == -412 || *reply.Code == -500 || *reply.Code == -503 {
		return 0, nil, errKeepaliveTransient
	}
	if *reply.Code == 0 && dest != nil && json.Unmarshal(reply.Data, dest) != nil {
		return 0, nil, errKeepaliveResponse
	}
	return *reply.Code, cookies, nil
}

func sameWebSession(a, b store.Credentials) bool {
	return a.AccountGen == b.AccountGen && a.Session == b.Session && a.CSRF == b.CSRF && a.RefreshToken == b.RefreshToken
}

func (c *Client) saveRefreshCheck(ctx context.Context, old store.Credentials, expired bool, rotate func(*store.Credentials, *time.Time)) (store.Credentials, error) {
	now := c.now().UTC()
	saved, err := c.Cred.Edit(func(a *store.Credentials) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !sameWebSession(old, *a) {
			return store.ErrConflict
		}
		a.LastRefreshCheckAt = &now
		a.SessionExpired = expired
		if rotate != nil {
			rotate(a, &now)
		}
		return nil
	})
	if err != nil && !errors.Is(err, store.ErrConflict) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		err = errKeepaliveSave
	}
	return saved, err
}

// checkWebCookie returns a separate confirmation flag because a revocation failure
// after a durable rotation must never retry that rotation or roll back credentials.
func (c *Client) checkWebCookie(ctx context.Context, a store.Credentials) (confirmFailed bool, err error) {
	p := c.keepalive
	var info struct {
		Refresh   *bool `json:"refresh"`
		Timestamp int64 `json:"timestamp"`
	}
	code, _, err := c.keepaliveJSON(ctx, p.info+"?"+url.Values{"csrf": {a.CSRF}}.Encode(), nil, a, &info)
	if err != nil {
		return false, err
	}
	if code == -101 || (code == 0 && info.Refresh != nil && !*info.Refresh) {
		_, err := c.saveRefreshCheck(ctx, a, code == -101, nil)
		return false, err
	}
	if code != 0 {
		return false, errKeepaliveRejected
	}
	if info.Refresh == nil || info.Timestamp <= 0 {
		return false, errKeepaliveResponse
	}
	if a.CSRF == "" {
		return false, errKeepaliveInput
	}
	path, err := correspondPath(p.publicKeyPEM, info.Timestamp)
	if err != nil {
		return false, err
	}
	page, _, err := c.keepaliveRequest(ctx, p.correspond+path, nil, a, "text/html")
	if err != nil {
		return false, err
	}
	refreshCSRF, err := parseRefreshCSRF(page)
	if err != nil {
		return false, err
	}
	if !sameWebSession(a, c.Cred.Read()) {
		return false, store.ErrConflict
	}
	var rotation struct {
		Token string `json:"refresh_token"`
	}
	form := url.Values{"csrf": {a.CSRF}, "refresh_csrf": {refreshCSRF}, "source": {"main_web"}, "refresh_token": {a.RefreshToken}}
	code, cookies, err := c.keepaliveJSON(ctx, p.refresh, form, a, &rotation)
	if err != nil {
		return false, err
	}
	if code != 0 {
		return false, errKeepaliveRejected
	}
	auth := readWebCookies(cookies, c.now())
	rotation.Token = strings.TrimSpace(rotation.Token)
	if auth.session == "" || auth.csrf == "" || rotation.Token == "" || rotation.Token == a.RefreshToken {
		return false, errKeepaliveResponse
	}
	saved, err := c.saveRefreshCheck(ctx, a, false, func(next *store.Credentials, at *time.Time) {
		auth.apply(next)
		next.RefreshToken, next.LastRefreshedAt = rotation.Token, at
	})
	if err != nil {
		return false, err
	}
	if ctx.Err() != nil || !sameWebSession(saved, c.Cred.Read()) {
		return false, nil
	}
	form = url.Values{"csrf": {saved.CSRF}, "refresh_token": {a.RefreshToken}}
	code, _, err = c.keepaliveJSON(ctx, p.confirm, form, saved, nil)
	return ctx.Err() == nil && (err != nil || code != 0), nil
}

// Keepalive coalesces scheduled and manual checks. The worker uses the server's
// lifetime so disconnecting one browser cannot interrupt a shared rotation.
type Keepalive struct {
	ctx           context.Context
	client        *Client
	flight        singleflight.Group
	confirmFailed func()
}

func NewKeepalive(ctx context.Context, client *Client, confirmFailed func()) *Keepalive {
	return &Keepalive{ctx: ctx, client: client, confirmFailed: confirmFailed}
}

func (k *Keepalive) Check(manual bool) error {
	eligible := func(a store.Credentials) bool {
		return a.Session != "" && a.RefreshToken != "" && (!a.SessionExpired || manual)
	}
	if !eligible(k.client.Cred.Read()) {
		return nil
	}
	_, err, _ := k.flight.Do("web_cookie", func() (any, error) {
		a := k.client.Cred.Read()
		if !eligible(a) {
			return nil, nil
		}
		ctx, cancel := context.WithTimeout(k.ctx, time.Minute)
		defer cancel()
		failed, err := k.client.checkWebCookie(ctx, a)
		if failed && k.confirmFailed != nil {
			k.confirmFailed()
		}
		return nil, err
	})
	return err
}

func (k *Keepalive) Run() {
	k.run(10*time.Second, 12*time.Hour, 2*time.Minute)
}

func (k *Keepalive) run(start, interval, retry time.Duration) {
	timer := time.NewTimer(start)
	defer timer.Stop()
	failures := 0
	for {
		select {
		case <-k.ctx.Done():
			return
		case <-timer.C:
		}
		delay := interval
		err := k.Check(false)
		if (errors.Is(err, errKeepaliveTransient) || errors.Is(err, context.DeadlineExceeded)) && failures < 4 {
			delay = min(interval, retry<<failures)
			failures++
		} else {
			failures = 0
		}
		timer.Reset(delay)
	}
}
