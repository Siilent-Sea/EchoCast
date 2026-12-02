package providers

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Weibo struct{ web, mobile *http.Client }

func NewWeibo(web, mobile http.RoundTripper) *Weibo {
	return &Weibo{HTTP(10*time.Second, web, false), HTTP(10*time.Second, mobile, false)}
}
func WeiboHost(host string) bool { return host == "weibo.com" || host == "m.weibo.cn" }
func WeiboUID(raw string) string {
	raw = strings.TrimSpace(raw)
	if u, err := url.Parse(raw); err == nil && WeiboHost(u.Hostname()) && u.Scheme == "https" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) == 2 && (parts[0] == "u" || parts[0] == "profile") {
			raw = parts[1]
		}
	}
	if uidRE.MatchString(raw) {
		return raw
	}
	return ""
}

var uidRE = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

func WeiboCookies(raw string) (string, error) {
	if len(raw) > 8192 {
		return "", ErrUnavailable
	}
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	cookies, err := http.ParseCookie(raw)
	if err != nil {
		return "", ErrUnavailable
	}
	var items []string
	hasSUB := false
	for _, cookie := range cookies {
		switch cookie.Name {
		case "SUB", "SUBP", "SSOLoginState", "SINAGLOBAL", "ULV", "XSRF-TOKEN", "MLOGIN", "WEIBOCN_FROM", "M_WEIBOCN_PARAMS":
			items = append(items, cookie.String())
			hasSUB = hasSUB || cookie.Name == "SUB" && cookie.Value != ""
		}
	}
	if !hasSUB {
		return "", ErrUnavailable
	}
	return strings.Join(items, "; "), nil
}

type Post struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	At      string   `json:"created_at"`
	Images  []string `json:"images"`
	Link    string   `json:"link,omitempty"`
	Reserve string   `json:"reservation,omitempty"`
}
type WeiboFeed struct {
	State string `json:"state"`
	Posts []Post `json:"posts"`
}
type weiboPost struct {
	ID       json.Number
	IDStr    string
	MID      string
	Text     string
	TextRaw  string `json:"text_raw"`
	At       string `json:"created_at"`
	Pictures []struct {
		URL   string
		Large struct{ URL string }
	} `json:"pics"`
	PictureIDs []string `json:"pic_ids"`
	User       struct{ ID json.Number }
}

var tags = regexp.MustCompile(`(?s)<[^>]*>`)

func stripHTML(content string) string {
	content = strings.ReplaceAll(content, "<br />", "\n")
	content = strings.ReplaceAll(content, "<br/>", "\n")
	return strings.TrimSpace(html.UnescapeString(tags.ReplaceAllString(content, "")))
}
func (w *Weibo) Fetch(ctx context.Context, uid, host, cookie string) (WeiboFeed, error) {
	result := WeiboFeed{State: "visitor", Posts: []Post{}}
	if !uidRE.MatchString(uid) || !WeiboHost(host) {
		return result, ErrUnavailable
	}
	q := url.Values{}
	address := ""
	client := w.web
	if host == "weibo.com" {
		q.Set("uid", uid)
		q.Set("page", "1")
		q.Set("feature", "0")
		address = "https://weibo.com/ajax/statuses/mymblog?"
	} else {
		client = w.mobile
		q.Set("type", "uid")
		q.Set("value", uid)
		q.Set("containerid", "107603"+uid)
		address = "https://m.weibo.cn/api/container/getIndex?"
	}
	headers := http.Header{"Referer": {"https://" + host + "/u/" + uid}}
	if cookie != "" {
		headers.Set("Cookie", cookie)
	}
	b, err := get(ctx, client, address+q.Encode(), headers, 3<<20)
	if err != nil {
		return result, err
	}
	var envelope struct {
		OK   int
		Data struct {
			List  []weiboPost
			Cards []struct {
				Type  int `json:"card_type"`
				Mblog *weiboPost
			}
		}
	}
	if json.Unmarshal(b, &envelope) != nil || envelope.OK != 1 {
		return result, ErrUnavailable
	}
	posts := envelope.Data.List
	if host == "m.weibo.cn" && envelope.Data.Cards != nil {
		posts = []weiboPost{}
		for _, card := range envelope.Data.Cards {
			if card.Type == 9 && card.Mblog != nil {
				posts = append(posts, *card.Mblog)
			}
		}
	}
	if posts == nil {
		return result, ErrUnavailable
	}
	for _, post := range posts {
		if post.User.ID != "" && string(post.User.ID) != uid {
			continue
		}
		text := post.TextRaw
		if text == "" {
			text = stripHTML(post.Text)
		}
		id := post.IDStr
		if id == "" {
			id = string(post.ID)
		}
		if text == "" || id == "" {
			continue
		}
		item := Post{ID: id, Text: text, At: post.At, Images: []string{}}
		if post.MID != "" {
			item.Link = "https://weibo.com/" + uid + "/" + url.PathEscape(post.MID)
		}
		for _, pic := range post.Pictures {
			raw := pic.Large.URL
			if raw == "" {
				raw = pic.URL
			}
			if raw != "" {
				item.Images = append(item.Images, raw)
			}
		}
		for _, id := range post.PictureIDs {
			if strings.ContainsAny(id, "/\\?#:") || id == "" {
				continue
			}
			item.Images = append(item.Images, "https://wx1.sinaimg.cn/large/"+url.PathEscape(id)+".jpg")
		}
		result.Posts = append(result.Posts, item)
	}
	if cookie != "" && len(result.Posts) > 0 {
		result.State = "logged"
	}
	return result, nil
}
