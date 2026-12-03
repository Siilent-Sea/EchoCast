package recorder

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"echocast/internal/radio"
	"echocast/internal/segments"
	"echocast/internal/store"
)

var ErrSettings = errors.New("invalid recording configuration")
var ErrBusy = errors.New("recording capacity reached")
var ErrRoom = errors.New("recording room not configured")

type Settings struct {
	Auto           bool   `json:"auto_record"`
	KeepAlive      bool   `json:"keep_alive_for_auto_record"`
	Root           string `json:"root_id"`
	CustomTemplate bool   `json:"custom_template"`
	Template       string `json:"template"`
	Max            int    `json:"max_concurrent"`
	ReserveMB      int    `json:"reserve_mb"`
	LowMB          int    `json:"low_mb"`
	SplitMB        int    `json:"split_mb"`
	SplitSec       int    `json:"split_sec"`
	SplitTitle     bool   `json:"split_title"`
	Cover          bool   `json:"cover"`
	SkipPattern    string `json:"skip_pattern"`
	Webhook        string `json:"webhook_url"`
	WebhookVersion int    `json:"webhook_version"`
	PrivateWebhook bool   `json:"allow_private_webhooks"`
}
type Room struct {
	ID      string `json:"room_id"`
	UID     string `json:"uid"`
	Name    string `json:"name"`
	Auto    bool   `json:"auto"`
	Quality int    `json:"quality"`
}
type Source struct {
	URL, Format, Title, Cover string
	Live                      bool
}
type Status struct {
	Room
	State       string    `json:"state"`
	Started     time.Time `json:"started_at,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	Title       string    `json:"title,omitempty"`
	RecordingID uint64    `json:"recording_id,omitempty"`
	FragmentID  uint64    `json:"fragment_id,omitempty"`
}
type LocalFile struct {
	Fingerprint string            `json:"fingerprint"`
	Ref         segments.MediaRef `json:"media_ref"`
	Root        string            `json:"root_id"`
	Relative    string            `json:"relative"`
	Size        int64             `json:"size"`
	Modified    int64             `json:"modified"`
}
type Fragment struct {
	Finalization string    `json:"finalization,omitempty"`
	Container    string    `json:"container,omitempty"`
	ID           string    `json:"file_id"`
	RecordingID  uint64    `json:"recording_id"`
	FragmentID   uint64    `json:"fragment_id"`
	Room         string    `json:"room_id"`
	Title        string    `json:"title"`
	Name         string    `json:"name"`
	Root         string    `json:"-"`
	Dir          string    `json:"-"`
	File         string    `json:"-"`
	Sidecar      string    `json:"-"`
	Started      time.Time `json:"started_at"`
	OriginMS     int64     `json:"origin_ms"`
	DurationMS   int64     `json:"duration_ms"`
	Bytes        int64     `json:"bytes"`
	State        string    `json:"state"`
	SidecarState string    `json:"sidecar_status"`
	Reason       string    `json:"interruption_reason,omitempty"`
}

// Manifest preserves the M1 local-file index with additional recording fields.
type Index struct {
	Schema        int                       `json:"schema_version"`
	Files         map[string]LocalFile      `json:"files"`
	NextRecording uint64                    `json:"next_recording"`
	NextFragment  uint64                    `json:"next_fragment"`
	Fragments     map[string]StoredFragment `json:"fragments"`
}
type StoredFragment struct {
	Fragment
	RootPathID  string `json:"storage_root_id"`
	RelativeDir string `json:"storage_relative_dir"`
	MediaName   string `json:"storage_media"`
	SidecarName string `json:"storage_sidecar"`
	Basename    string `json:"storage_basename"`
}

const defaultTemplate = "{{ name }}/{{ date }}/{{ time }}-{{ roomid }}-{{ seq }}"

var variables = regexp.MustCompile(`{{\s*([a-z]+)\s*}}`)

func Defaults() Settings {
	return Settings{Max: 3, ReserveMB: 512, LowMB: 256, SplitMB: 2048, Template: defaultTemplate, WebhookVersion: 1}
}
func RenderTemplate(cfg Settings, room Room, title string, at time.Time, seq uint64) (string, error) {
	template := defaultTemplate
	if cfg.CustomTemplate {
		template = cfg.Template
	}
	if len(template) > 1024 || template == "" || strings.HasPrefix(template, "/") || strings.Contains(template, "\\") {
		return "", ErrSettings
	}
	v := map[string]string{"roomid": room.ID, "name": room.Name, "title": title, "uid": room.UID, "time": at.Format("150405"), "date": at.Format("2006-01-02"), "seq": fmt.Sprint(seq)}
	parts := strings.Split(template, "/")
	if len(parts) > 12 {
		return "", ErrSettings
	}
	for i, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(variables.ReplaceAllString(part, ""), "{}") {
			return "", ErrSettings
		}
		unknown := false
		part = variables.ReplaceAllStringFunc(part, func(raw string) string {
			key := variables.FindStringSubmatch(raw)[1]
			value, ok := v[key]
			if !ok {
				unknown = true
				return raw
			}
			return store.Component(value)
		})
		if unknown {
			return "", ErrSettings
		}
		// Leave room for the sequence, opaque ID and extension on filesystems
		// that limit each component to 255 UTF-8 bytes.
		count := 0
		for offset, ch := range part {
			if count == 65 || offset+utf8.RuneLen(ch) > 210 {
				part = part[:offset]
				break
			}
			count++
		}
		parts[i] = store.Component(part)
	}
	return path.Join(parts...), nil
}
func (c Settings) Validate() error {
	if c.Max < 1 || c.Max > 16 || c.ReserveMB < 32 || c.ReserveMB > 1000000 || c.LowMB < 16 || c.LowMB > c.ReserveMB ||
		c.SplitMB < 0 || c.SplitMB > 1000000 || c.SplitSec < 0 || c.SplitSec > 86400 || len(c.SkipPattern) > 1024 ||
		c.WebhookVersion != 1 && c.WebhookVersion != 2 {
		return ErrSettings
	}
	if _, err := regexp.Compile(c.SkipPattern); err != nil {
		return ErrSettings
	}
	if _, err := RenderTemplate(c, Room{ID: "1", UID: "1", Name: "Preview"}, "Example", time.Now(), 1); err != nil {
		return err
	}
	if c.Webhook != "" {
		if _, err := webhookURL(c.Webhook); err != nil {
			return ErrSettings
		}
	}
	return nil
}
func (r Room) Valid() bool {
	return radio.Positive(r.ID) && radio.Positive(r.UID) && len(r.Name) <= 1024 && r.Name != "" && r.Quality >= 0 && r.Quality <= 20000
}
