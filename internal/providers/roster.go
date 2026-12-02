package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"echocast/internal/radio"
	"echocast/internal/store"
)

type Member struct {
	UID       json.Number `json:"mid"`
	Name      string      `json:"uname"`
	Avatar    string      `json:"face"`
	Followers int64       `json:"follower"`
}
type registrySnapshot struct {
	At      time.Time
	Members map[string]Member
}
type Registry struct {
	mu         sync.Mutex
	file       string
	ctx        context.Context
	client     *http.Client
	snapshot   registrySnapshot
	refreshing bool
	wait       sync.WaitGroup
	closed     bool
}

func NewRegistry(ctx context.Context, file string, transport http.RoundTripper) *Registry {
	r := &Registry{file: file, ctx: ctx, client: HTTP(30*time.Second, transport, false)}
	if data, err := os.ReadFile(file); err == nil {
		json.Unmarshal(data, &r.snapshot)
	}
	return r
}
func (r *Registry) Close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.wait.Wait()
	r.client.CloseIdleConnections()
}
func (r *Registry) Members(ctx context.Context) (map[string]Member, error) {
	r.mu.Lock()
	current := r.snapshot
	if r.closed || time.Since(current.At) < 12*time.Hour {
		r.mu.Unlock()
		return current.Members, nil
	}
	if r.refreshing {
		r.mu.Unlock()
		if current.Members != nil {
			return current.Members, nil
		}
		return nil, ErrUnavailable
	}
	r.refreshing = true
	r.wait.Add(1)
	r.mu.Unlock()
	fetch := func() (map[string]Member, error) {
		defer r.wait.Done()
		defer func() { r.mu.Lock(); r.refreshing = false; r.mu.Unlock() }()
		data, err := get(r.ctx, r.client, "https://api.vtbs.moe/v1/info", nil, 12<<20)
		if err != nil {
			return nil, err
		}
		var entries []Member
		if json.Unmarshal(data, &entries) != nil || len(entries) == 0 {
			return nil, ErrUnavailable
		}
		out := map[string]Member{}
		for _, entry := range entries {
			if radio.Positive(string(entry.UID)) {
				out[string(entry.UID)] = entry
			}
		}
		record := registrySnapshot{time.Now(), out}
		store.Atomic(r.file, record)
		r.mu.Lock()
		r.snapshot = record
		r.mu.Unlock()
		return out, nil
	}
	if current.Members != nil {
		go fetch()
		return current.Members, nil
	}
	// The initial lookup shares the refresh and has a cancellable waiting caller.
	type response struct {
		value map[string]Member
		err   error
	}
	result := make(chan response, 1)
	go func() { v, e := fetch(); result <- response{v, e} }()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case v := <-result:
		return v.value, v.err
	}
}

type Roster struct {
	Name string   `json:"name"`
	UIDs []string `json:"uids"`
}
type Rosters struct {
	Schema   int      `json:"schema_version"`
	Revision uint64   `json:"revision"`
	Groups   []Roster `json:"groups"`
}

type AgencyDirectory struct {
	mu     sync.Mutex
	client *http.Client
	file   string
	loaded time.Time
	groups map[string][]string
}

func NewAgencyDirectory(file string) *AgencyDirectory {
	d := &AgencyDirectory{client: HTTP(10*time.Second, nil, false), file: file}
	var cached struct {
		At     time.Time
		Groups map[string][]string
	}
	if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &cached) == nil {
		d.loaded, d.groups = cached.At, cached.Groups
	}
	return d
}

// Groups loads the provider-maintained public agency assignments. Membership
// is subsequently intersected with the VTBS registry, never with live flags.
func (d *AgencyDirectory) Groups(ctx context.Context) map[string][]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Since(d.loaded) < 12*time.Hour {
		return d.groups
	}
	b, err := get(ctx, d.client, "https://storage.vtb.cat/d/R2/bili_guild_infos.json", nil, 3<<20)
	if err != nil {
		return d.groups
	}
	var rows []struct {
		UID  json.Number `json:"uid"`
		Name string      `json:"guild_name"`
	}
	if json.Unmarshal(b, &rows) != nil || len(rows) == 0 {
		return d.groups
	}
	groups := map[string][]string{}
	for _, row := range rows {
		name := strings.TrimSpace(row.Name)
		uid := string(row.UID)
		if name == "" || len(name) > 200 || !radio.Positive(uid) {
			continue
		}
		groups[name] = append(groups[name], uid)
	}
	d.loaded, d.groups = time.Now(), groups
	store.Atomic(d.file, struct {
		At     time.Time
		Groups map[string][]string
	}{d.loaded, groups})
	return groups
}
