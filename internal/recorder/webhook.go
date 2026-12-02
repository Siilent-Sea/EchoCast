package recorder

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"echocast/internal/media"
)

func webhookURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.Scheme != "https" && u.Scheme != "http" {
		return nil, ErrSettings
	}
	return u, nil
}
func SendWebhook(ctx context.Context, cfg Settings, event string, fragment Fragment) error {
	u, err := webhookURL(cfg.Webhook)
	if err != nil {
		return err
	}
	dial := media.DialContext
	if cfg.PrivateWebhook {
		dial = (&net.Dialer{Timeout: 3 * time.Second}).DialContext
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: dial, TLSHandshakeTimeout: 3 * time.Second}, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		// Only 307/308 preserve the explicitly configured POST semantics.
		if len(via) > 3 || r.Method != http.MethodPost {
			return http.ErrUseLastResponse
		}
		_, err := webhookURL(r.URL.String())
		return err
	}}
	defer client.CloseIdleConnections()
	data := map[string]any{"room_id": fragment.Room, "file_id": fragment.ID, "recording_id": fragment.RecordingID, "fragment_id": fragment.FragmentID,
		"duration_ms": fragment.DurationMS, "title": fragment.Title, "status": fragment.State, "reason": fragment.Reason}
	var payload any = data
	if cfg.WebhookVersion == 2 {
		payload = map[string]any{"Event": event, "EventData": data}
	} else {
		data["event"] = event
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode/100 != 2 {
		return ErrSettings
	}
	return nil
}
