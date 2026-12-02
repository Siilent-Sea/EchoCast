package bili

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"echocast/internal/media"
	"echocast/internal/radio"
)

func (c *Client) FreezeTrack(ctx context.Context, b *media.Broker, ref radio.Part) (string, error) {
	for _, requested := range []int{16, 32} {
		data, a, _, err := c.vod(ctx, ref, requested, true)
		if err != nil {
			return "", err
		}
		choices := []track{}
		for _, t := range data.Dash.Video {
			if (t.ID == 16 || t.ID == 32) && t.ID <= requested && t.address() != "" && (t.CodecID == 7 || strings.HasPrefix(t.Codec, "avc")) {
				choices = append(choices, t)
			}
		}
		slices.SortFunc(choices, func(a, b track) int {
			if a.ID != b.ID {
				return a.ID - b.ID
			}
			return a.Bandwidth - b.Bandwidth
		})
		for _, top := range choices {
			r, err := mirrorResource(top.address(), append(slices.Clone(top.Backup), top.BackupAlt...), media.Media, "https://www.bilibili.com/", "video/mp4", a.AccountGen)
			if err != nil {
				continue
			}
			return b.Mint(r)
		}
	}
	return "", errors.New("360p/480p AVC unavailable")
}

type Comment struct {
	ID      json.Number `json:"rpid"`
	Content struct{ Message string }
	Replies []Comment
}

func (c *Client) Comments(ctx context.Context, aid string) ([]string, error) {
	if !radio.Positive(aid) {
		return nil, errors.New("invalid archive ID")
	}
	var body struct {
		Replies []Comment
		Top     struct {
			Upper *Comment
			Admin *Comment
			Vote  *Comment
		}
		TopReplies []Comment `json:"top_replies"`
	}
	q := url.Values{"oid": {aid}, "type": {"1"}, "mode": {"3"}, "pagination_str": {`{"offset":""}`}}
	if err := c.Get(ctx, Main, "/x/v2/reply/wbi/main", q, true, &body); err != nil {
		return nil, err
	}
	comments := []string{}
	seen := map[string]bool{}
	var collect func(Comment, int)
	collect = func(row Comment, depth int) {
		if len(comments) >= 256 || depth > 2 {
			return
		}
		if row.Content.Message != "" {
			id := string(row.ID)
			if id == "" {
				id = row.Content.Message
			}
			if !seen[id] {
				seen[id] = true
				comments = append(comments, row.Content.Message)
			}
		}
		for _, reply := range row.Replies {
			collect(reply, depth+1)
		}
	}
	for _, row := range []*Comment{body.Top.Upper, body.Top.Admin, body.Top.Vote} {
		if row != nil {
			collect(*row, 0)
		}
	}
	for _, row := range append(body.TopReplies, body.Replies...) {
		collect(row, 0)
	}
	return comments, nil
}
func (c *Client) DanmakuPage(ctx context.Context, cid string, page int) ([]byte, string, error) {
	if !radio.Positive(cid) || page < 0 || page > 240 {
		return nil, "", errors.New("invalid comment page")
	}
	const limit = 4 << 20
	gen := c.Generation()
	_, cooldown := c.MainBreaker.Snapshot(c.now())
	if cooldown > 0 {
		return nil, "", ErrCooldown
	}
	if err := c.wait(ctx); err != nil {
		return nil, "", err
	}
	seq, left := c.MainBreaker.Snapshot(c.now())
	if left > 0 {
		return nil, "", ErrCooldown
	}
	address := "https://comment.bilibili.com/" + cid + ".xml"
	if page > 0 {
		q := url.Values{"type": {"1"}, "oid": {cid}, "segment_index": {strconv.Itoa(page)}}
		address = Main + "/x/v2/dm/web/seg.so?" + q.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, "", err
	}
	request.Header.Set("User-Agent", UA)
	request.Header.Set("Referer", "https://www.bilibili.com/")
	request.Header.Set("Accept-Encoding", "identity")
	if page > 0 {
		request.Header.Set("Cookie", c.Cookies(c.Cred.Read(), false))
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, "", errors.New("danmaku transport failed")
	}
	defer response.Body.Close()
	if response.StatusCode == 412 {
		c.MainBreaker.Observe(seq, c.now(), true, false, retryAfter(response.Header.Get("Retry-After"), c.now()))
		return nil, "", ErrCooldown
	}
	if response.StatusCode != 200 {
		return nil, "", fmt.Errorf("danmaku HTTP %d", response.StatusCode)
	}
	if page > 0 && strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/") {
		return nil, "", errors.New("danmaku is not binary")
	}
	bytes, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(bytes) > limit || gen != c.Generation() {
		return nil, "", errors.New("danmaku source unavailable")
	}
	encoding := strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Encoding")))
	if page > 0 && encoding != "" && encoding != "identity" {
		return nil, "", errors.New("unexpected danmaku encoding")
	}
	return bytes, encoding, nil
}
