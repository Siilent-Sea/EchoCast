package bili

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func TestQRPassportCallbackFallback(t *testing.T) {
	for _, item := range []struct {
		name, origin, header string
		valid                bool
	}{
		{"passport game", "https://passport.biligame.com", "", true},
		{"passport web", "https://passport.bilibili.com", "", true},
		{"header preferred", "https://passport.biligame.com", "header-session", true},
		{"unrelated host", "https://media.example", "", false},
		{"untrusted scheme", "http://passport.biligame.com", "", false},
	} {
		t.Run(item.name, func(t *testing.T) {
			client, file := keepaliveFixture(t, func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/x/passport-login/web/qrcode/poll" {
					t.Fatal("unexpected secondary request")
				}
				callback := item.origin + "/crossDomain?SESSDATA=fixture%252Cvalue&bili_jct=fixture-csrf&DedeUserID=7001"
				body, _ := json.Marshal(map[string]any{"code": 0, "data": map[string]any{"code": 0, "url": callback, "refresh_token": "fixture-token"}})
				res := mockResponse(req, 200, string(body))
				if item.header != "" {
					res.Header.Add("Set-Cookie", "SESSDATA="+item.header+"; Secure")
				}
				return res, nil
			})
			_, err := client.PollQR(t.Context(), "fixture-key", 7)
			a := readKeepaliveFile(t, file)
			if !item.valid {
				if !errors.Is(err, ErrQRCredentials) || a.AccountGen != 7 || a.Session != oldSession {
					t.Fatal("an incomplete login must preserve the previous account")
				}
				return
			}
			wantSession := item.header
			if wantSession == "" {
				wantSession = "fixture%2Cvalue"
			}
			if err != nil || a.Session != wantSession || a.CSRF != "fixture-csrf" || a.WebCookies["DedeUserID"] != "7001" || a.RefreshToken != "fixture-token" || a.AccountGen != 8 {
				t.Fatal("passport callback failed to activate the account")
			}
		})
	}
}
