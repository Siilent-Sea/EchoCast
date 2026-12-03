package bili

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"echocast/internal/media"
	"echocast/internal/store"
	"golang.org/x/sync/singleflight"
)

var UA = media.WebUserAgent
const Main = "https://api.bilibili.com"
const Live = "https://api.live.bilibili.com"
const Passport = "https://passport.bilibili.com"
const webOrigin = "https://www.bilibili.com"
const navPath = "/x/web-interface/nav"

var ErrCooldown = errors.New("bilibili cooldown")
var ErrLogin = errors.New("bilibili sign-in required")
var ErrQRCredentials = errors.New("incomplete bilibili QR credentials")
var ErrSendInterval = errors.New("one second minimum danmaku interval")

type APIError struct{ Code int }

func (e *APIError) Error() string { return fmt.Sprintf("bilibili code %d", e.Code) }

type Breaker struct {
	mu    sync.Mutex
	gen   uint64
	until time.Time
	delay time.Duration
}

func (b *Breaker) Snapshot(now time.Time) (uint64, time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.gen, max(0, b.until.Sub(now))
}
func (b *Breaker) Observe(gen uint64, now time.Time, limited, success bool, retry time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if limited {
		b.gen++
		b.delay = min(30*time.Minute, max(2*time.Minute, b.delay*2))
		until := now.Add(max(b.delay, retry))
		if until.After(b.until) {
			b.until = until
		}
	} else if success && gen == b.gen && !now.Before(b.until) {
		b.until = time.Time{}
		b.delay = 0
	}
}

type cached struct {
	data  json.RawMessage
	until time.Time
}
type Client struct {
	send                     SendLimiter
	http                     *http.Client
	Cred                     *store.Document[store.Credentials]
	now                      func() time.Time
	MainBreaker, LiveBreaker Breaker
	flight                   singleflight.Group
	mu                       sync.Mutex
	cache                    map[string]cached
	wbi                      string
	wbiExpiry                time.Time
	wbiSession               string
	keepalive                keepaliveProtocol
	tokens                   float64
	refill                   time.Time
}

func New(cred *store.Document[store.Credentials], transport http.RoundTripper) *Client {
	if transport == nil {
		transport = media.NewTransport()
	}
	return &Client{http: &http.Client{Transport: transport, Timeout: 16 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, Cred: cred, now: time.Now, cache: map[string]cached{}, tokens: 12, refill: time.Now(), keepalive: webKeepalive}
}
func (c *Client) Generation() uint64 { return c.Cred.Read().AccountGen }
func (c *Client) Cookies(a store.Credentials, anon bool) string {
	var cookies []string
	add := func(name, value string) {
		if value != "" {
			cookies = append(cookies, (&http.Cookie{Name: name, Value: value}).String())
		}
	}
	add("buvid3", a.Buvid3)
	add("buvid4", a.Buvid4)
	add("b_nut", a.BNut)
	if !anon {
		add("SESSDATA", a.Session)
		add("bili_jct", a.CSRF)
		for _, name := range webCookieNames {
			add(name, a.WebCookies[name])
		}
	}
	return strings.Join(cookies, "; ")
}
func (c *Client) wait(ctx context.Context) error {
	for {
		c.mu.Lock()
		now := time.Now()
		c.tokens = min(12, c.tokens+now.Sub(c.refill).Seconds()*6)
		c.refill = now
		if c.tokens >= 1 {
			c.tokens--
			c.mu.Unlock()
			return nil
		}
		delay := time.Duration((1 - c.tokens) / 6 * float64(time.Second))
		c.mu.Unlock()
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

type envelope struct {
	Code   int             `json:"code"`
	Data   json.RawMessage `json:"data"`
	Result json.RawMessage `json:"result"`
}

func (c *Client) call(ctx context.Context, base, endpoint, query string, form url.Values, a store.Credentials, anon, play bool) (envelope, []*http.Cookie, error) {
	var result envelope
	breaker := &c.MainBreaker
	if base == Live {
		breaker = &c.LiveBreaker
	}
	gen, left := breaker.Snapshot(c.now())
	if base != Passport && left > 0 && !(anon && play) {
		return result, nil, ErrCooldown
	}
	if err := c.wait(ctx); err != nil {
		return result, nil, err
	}
	gen, left = breaker.Snapshot(c.now())
	if base != Passport && left > 0 && !(anon && play) {
		return result, nil, ErrCooldown
	}
	address := base + endpoint
	if query != "" {
		address += "?" + query
	}
	method := "GET"
	var body io.Reader
	if form != nil {
		method = "POST"
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return result, nil, err
	}
	req.Header.Set("User-Agent", UA)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "identity")
	origin := webOrigin
	if base == Live {
		origin = "https://live.bilibili.com"
	}
	req.Header.Set("Referer", origin+"/")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
	}
	if value := c.Cookies(a, anon); value != "" && base != Passport {
		req.Header.Set("Cookie", value)
	}
	if base == Live && endpoint == "/msg/send" && !c.send.Allow() {
		return result, nil, ErrSendInterval
	}
	if c.Generation() != a.AccountGen && a.SchemaVersion == 1 {
		return result, nil, store.ErrConflict
	}
	res, err := c.http.Do(req)
	if err != nil {
		return result, nil, errors.New("bilibili transport unavailable")
	}
	defer res.Body.Close()
	retry := retryAfter(res.Header.Get("Retry-After"), c.now())
	if res.StatusCode == 412 {
		breaker.Observe(gen, c.now(), true, false, retry)
		return result, nil, ErrCooldown
	}
	if res.StatusCode != 200 {
		return result, nil, fmt.Errorf("bilibili HTTP %d", res.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, 16<<20))
	if err := decoder.Decode(&result); err != nil {
		return result, nil, errors.New("bilibili invalid JSON")
	}
	if result.Code == -412 {
		breaker.Observe(gen, c.now(), true, false, retry)
		return result, nil, ErrCooldown
	}
	if result.Code == 0 && (!play || !anon) && base != Passport {
		breaker.Observe(gen, c.now(), false, true, 0)
	}
	return result, res.Cookies(), nil
}
func retryAfter(raw string, now time.Time) time.Duration {
	if n, err := strconv.ParseInt(raw, 10, 32); err == nil && n >= 0 {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		return max(0, t.Sub(now))
	}
	return 0
}
func (c *Client) Identity(ctx context.Context) (store.Credentials, error) {
	if a := c.Cred.Read(); a.Buvid3 != "" {
		return a, nil
	}
	_, err, _ := c.flight.Do("identity", func() (any, error) {
		if a := c.Cred.Read(); a.Buvid3 != "" {
			return nil, nil
		}
		raw, _, err := c.call(ctx, Main, "/x/frontend/finger/spi", "", nil, store.Credentials{}, true, false)
		if err != nil {
			return nil, err
		}
		var data struct {
			B3 string `json:"b_3"`
			B4 string `json:"b_4"`
		}
		if raw.Code != 0 || json.Unmarshal(raw.Data, &data) != nil || data.B3 == "" {
			return nil, errors.New("bilibili fingerprint unavailable")
		}
		return c.Cred.Edit(func(a *store.Credentials) error {
			a.Buvid3 = data.B3
			a.Buvid4 = data.B4
			a.BNut = strconv.FormatInt(c.now().Unix(), 10)
			return nil
		})
	})
	return c.Cred.Read(), err
}

var wbiOrder = []int{46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35, 27, 43, 5, 49, 33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13, 37, 48, 7, 16, 24, 55, 40, 61, 26, 17, 0, 1, 60, 51, 30, 4, 22, 25, 54, 21, 56, 59, 6, 63, 57, 62, 11, 36, 20, 34, 44, 52}

func Sign(params url.Values, key string, now time.Time) string {
	q := make(url.Values, len(params)+1)
	for k, values := range params {
		if k == "w_rid" || k == "wts" {
			continue
		}
		for _, v := range values {
			q.Add(k, strings.Map(func(r rune) rune {
				if strings.ContainsRune("!'()*", r) {
					return -1
				}
				return r
			}, v))
		}
	}
	q.Set("wts", strconv.FormatInt(now.Unix(), 10))
	encoded := strings.ReplaceAll(q.Encode(), "+", "%20")
	sum := md5.Sum([]byte(encoded + key))
	return encoded + "&w_rid=" + hex.EncodeToString(sum[:])
}

// Login and cookie rotation version nav and WBI independently of media handles.
func sessionCacheKey(a store.Credentials) string {
	key := strconv.FormatUint(a.AccountGen, 10)
	if a.LastRefreshedAt != nil {
		key += ":" + a.LastRefreshedAt.Format(time.RFC3339Nano)
	}
	return key
}

func (c *Client) key(ctx context.Context, a store.Credentials, stale string) (string, error) {
	session := sessionCacheKey(a)
	v, err, _ := c.flight.Do("wbi:"+session, func() (any, error) {
		c.mu.Lock()
		cached, expiry, version := c.wbi, c.wbiExpiry, c.wbiSession
		c.mu.Unlock()
		if version == session && cached != "" && cached != stale && c.now().Before(expiry) {
			return cached, nil
		}
		raw, _, err := c.call(ctx, Main, navPath, "", nil, a, false, false)
		if err != nil {
			return nil, err
		}
		var data struct {
			WBI struct {
				Img string `json:"img_url"`
				Sub string `json:"sub_url"`
			} `json:"wbi_img"`
		}
		if json.Unmarshal(raw.Data, &data) != nil {
			return nil, errors.New("bilibili WBI unavailable")
		}
		stem := func(v string) string { return strings.TrimSuffix(path.Base(v), path.Ext(v)) }
		full := stem(data.WBI.Img) + stem(data.WBI.Sub)
		if len(full) != 64 {
			return nil, errors.New("invalid WBI key")
		}
		var mix [32]byte
		for i := range mix {
			mix[i] = full[wbiOrder[i]]
		}
		c.mu.Lock()
		if sessionCacheKey(c.Cred.Read()) == session {
			c.wbi, c.wbiExpiry, c.wbiSession = string(mix[:]), c.now().Add(6*time.Hour), session
		}
		c.mu.Unlock()
		return string(mix[:]), nil
	})
	if err != nil {
		return "", err
	}
	return v.(string), nil
}
func (c *Client) request(ctx context.Context, base, endpoint string, query, form url.Values, signed, anon, play bool, a store.Credentials) (json.RawMessage, error) {
	encoded := query.Encode()
	var key string
	var err error
	if signed {
		key, err = c.key(ctx, a, "")
		if err != nil {
			return nil, err
		}
		encoded = Sign(query, key, c.now())
	}
	raw, _, err := c.call(ctx, base, endpoint, encoded, form, a, anon, play)
	if err != nil {
		return nil, err
	}
	if raw.Code == -352 && signed && form == nil {
		key, err = c.key(ctx, a, key)
		if err != nil {
			return nil, err
		}
		raw, _, err = c.call(ctx, base, endpoint, Sign(query, key, c.now()), nil, a, anon, play)
		if err != nil {
			return nil, err
		}
	}
	if c.Generation() != a.AccountGen {
		return nil, errors.New("bilibili account changed")
	}
	if raw.Code != 0 {
		return nil, &APIError{raw.Code}
	}
	if len(raw.Data) > 0 && string(raw.Data) != "null" {
		return raw.Data, nil
	}
	if len(raw.Result) > 0 && string(raw.Result) != "null" {
		return raw.Result, nil
	}
	return json.RawMessage("{}"), nil
}
func (c *Client) Get(ctx context.Context, base, endpoint string, q url.Values, signed bool, out any) error {
	return c.getMetadataTTL(ctx, base, endpoint, q, signed, false, 3*time.Second, out)
}

func (c *Client) GetCached(ctx context.Context, base, endpoint string, q url.Values, signed bool, ttl time.Duration, out any) error {
	return c.getMetadataTTL(ctx, base, endpoint, q, signed, false, ttl, out)
}

func (c *Client) getMetadata(ctx context.Context, base, endpoint string, q url.Values, signed, fresh bool, out any) error {
	return c.getMetadataTTL(ctx, base, endpoint, q, signed, fresh, 3*time.Second, out)
}

func (c *Client) getMetadataTTL(ctx context.Context, base, endpoint string, q url.Values, signed, fresh bool, ttl time.Duration, out any) error {
	a, err := c.Identity(ctx)
	if err != nil {
		return err
	}
	isNav := base == Main && endpoint == navPath
	key := fmt.Sprintf("%d:%s%s?%s", a.AccountGen, base, endpoint, q.Encode())
	if isNav {
		key = "nav:" + sessionCacheKey(a) + "?" + q.Encode()
	}
	var data json.RawMessage
	if fresh {
		data, err = c.request(ctx, base, endpoint, q, nil, signed, false, false, a)
	} else {
		data, err = c.cached(ctx, key, func() (json.RawMessage, time.Duration, error) {
			data, err := c.request(ctx, base, endpoint, q, nil, signed, false, false, a)
			return data, ttl, err
		})
	}
	if err != nil {
		return err
	}
	latest := c.Cred.Read()
	if latest.AccountGen != a.AccountGen || isNav && sessionCacheKey(latest) != sessionCacheKey(a) {
		return store.ErrConflict
	}
	return json.Unmarshal(data, out)
}
func (c *Client) cached(ctx context.Context, key string, load func() (json.RawMessage, time.Duration, error)) (json.RawMessage, error) {
	done := c.flight.DoChan(key, func() (any, error) {
		c.mu.Lock()
		cached := c.cache[key]
		c.mu.Unlock()
		if c.now().Before(cached.until) {
			return cached.data, nil
		}
		data, ttl, err := load()
		if err != nil {
			return nil, err
		}
		if ttl > 0 {
			c.mu.Lock()
			if len(c.cache) >= 2048 {
				for k, v := range c.cache {
					if !c.now().Before(v.until) {
						delete(c.cache, k)
					}
				}
				if len(c.cache) >= 2048 {
					clear(c.cache)
				}
			}
			c.cache[key] = struct {
				data  json.RawMessage
				until time.Time
			}{data, c.now().Add(ttl)}
			c.mu.Unlock()
		}
		return data, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-done:
		if result.Err != nil {
			return nil, result.Err
		}
		return result.Val.(json.RawMessage), nil
	}
}
func (c *Client) Change(session, csrf string, base uint64) error {
	return c.changeAccount(webCookies{session: session, csrf: csrf}, "", base)
}

func (c *Client) changeAccount(cookies webCookies, token string, base uint64) error {
	_, err := c.Cred.Edit(func(a *store.Credentials) error {
		if a.AccountGen != base {
			return store.ErrConflict
		}
		a.AccountGen++
		a.ClearBilibiliSession()
		cookies.apply(a)
		a.RefreshToken = token
		return nil
	})
	return err
}

type Account struct {
	UID   json.Number `json:"mid"`
	Name  string      `json:"uname"`
	Face  string      `json:"face"`
	VIP   int         `json:"vipType"`
	Login bool        `json:"isLogin"`
}

func (c *Client) Account(ctx context.Context) (Account, error) {
	if a := c.Cred.Read(); a.Session == "" || a.SessionExpired {
		return Account{}, nil
	}
	var a Account
	err := c.Get(ctx, Main, navPath, nil, false, &a)
	if err == nil && (!a.Login || a.UID == "" || a.UID == "0") {
		return Account{}, ErrLogin
	}
	return a, err
}

type QR struct {
	URL string `json:"url"`
	Key string `json:"qrcode_key"`
}

func (c *Client) QR(ctx context.Context) (QR, error) {
	raw, _, err := c.call(ctx, Passport, "/x/passport-login/web/qrcode/generate", "", nil, store.Credentials{}, true, false)
	var qr QR
	if err == nil {
		if raw.Code != 0 {
			return qr, &APIError{raw.Code}
		}
		err = json.Unmarshal(raw.Data, &qr)
	}
	return qr, err
}
func (c *Client) PollQR(ctx context.Context, key string, gen uint64) (int, error) {
	raw, cookies, err := c.call(ctx, Passport, "/x/passport-login/web/qrcode/poll", url.Values{"qrcode_key": {key}}.Encode(), nil, store.Credentials{}, true, false)
	if err != nil {
		return 0, err
	}
	if raw.Code != 0 {
		return 0, &APIError{raw.Code}
	}
	var data struct {
		Code         *int   `json:"code"`
		URL          string `json:"url"`
		RefreshToken string `json:"refresh_token"`
	}
	if json.Unmarshal(raw.Data, &data) != nil || data.Code == nil {
		return 0, errors.New("invalid bilibili QR response")
	}
	if *data.Code != 0 {
		return *data.Code, nil
	}
	auth := readWebCookies(cookies, c.now())
	// A passport callback carries cookie values in its query. Never navigate to it.
	if u, e := url.Parse(data.URL); e == nil && u.Scheme == "https" && u.User == nil && u.Fragment == "" &&
		(strings.EqualFold(u.Host, "passport.biligame.com") || strings.EqualFold(u.Host, "passport.bilibili.com")) {
		query := u.Query()
		if auth.session == "" {
			auth.session = query.Get("SESSDATA")
		}
		if auth.csrf == "" {
			auth.csrf = query.Get("bili_jct")
		}
		for _, name := range webCookieNames {
			if value := query.Get(name); value != "" && auth.extra[name] == "" {
				if auth.extra == nil {
					auth.extra = make(map[string]string, len(webCookieNames))
				}
				auth.extra[name] = value
			}
		}
	}
	if auth.session == "" || auth.csrf == "" {
		return 0, ErrQRCredentials
	}
	return 0, c.changeAccount(auth, strings.TrimSpace(data.RefreshToken), gen)
}

// GuestGet uses only the persisted device identity.
func (c *Client) GuestGet(ctx context.Context, base, path string, q url.Values, signed bool, out any) error {
	a, err := c.Identity(ctx)
	if err != nil {
		return err
	}
	a.Session, a.CSRF = "", ""
	data, err := c.request(ctx, base, path, q, nil, signed, true, false, a)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
