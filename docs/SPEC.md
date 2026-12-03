# EchoCast（回声电台）— Clean-Room Product & Technical Specification

> **Document Status**: Authoritative Clean-Room Specification (v2.0 — Post-Dual-XHigh Architecture Review)
> **Repository**: `/Users/zjp/code/myProjects/EchoCast` (`Siilent-Sea/EchoCast`, MIT License)
> **Scope**: Complete zero-omission product specification, pure-Go single-binary architecture, security & containment boundaries, media & binary protocol contracts, storage & child-process lifecycle, frozen segmentation schemas, external platform guardrails, ergonomic UI principles, 3-milestone delivery plan, and Architecture Review Resolution Table.

---

## 1. Product Vision, Principles & Target Architecture

### 1.1 Vision
**EchoCast（回声电台）** is a cross-platform, local-first, single-binary desktop & LAN web workbench that transforms any user-selected Bilibili creator's archived live replays into a continuous **24/7 deterministic pseudo-live broadcast channel**, while unifying **real-time live room viewing & danmaku**, **EPG program scheduling**, **curated songlists with synced lyrics**, **1–9 stream multi-view monitoring**, **social feed & viewer archive analytics**, and **zero-transcode live recording with seekable local danmaku replay** in one cohesive, original web interface.

### 1.2 Core Product Principles
1. **Zero-Preset Neutrality**: Ships with zero pre-configured streamers, zero bundled accounts, zero cached catalogs, and zero developer artifacts. Users choose their own streamers during onboarding.
2. **Local-First & Zero-Dependency Pure-Go Runtime**: A single **`CGO_ENABLED=0` pure-Go** executable embeds the entire compiled React + TypeScript + Tailwind SPA (`go:embed`), brokers all upstream API/media/WebSocket traffic locally, stores all state strictly on the user's machine, and launches in the user's browser—zero cloud backend, zero ads, zero telemetry.
3. **Strict Audio Focus & Unified Media Shell**: Replay channels, playlists, live rooms, multi-view walls, and local recording replays share one tab-level `MediaController` with monotonic `generationId` and synchronous teardown so two audio sources never overlap.
4. **Defense-in-Depth Local & LAN Security**: Treats loopback browsers (CSRF/DNS rebinding), LAN peers, remote streamer titles, and third-party CDN redirects as untrusted boundaries by default.
5. **100% Original & Clean-Room**: Original Go packages, original `/api/v1/*` contract, original React + TypeScript + Tailwind CSS UI, original EchoCast visual identity, and an original 4-signal modular segmentation engine.

### 1.3 Target Runtime, Build & Delivery Architecture

| Layer | Technology & Contract |
| :--- | :--- |
| **Backend Runtime** | **Go 1.26+ (`CGO_ENABLED=0` mandatory)** (verified local toolchain: `go1.26.3 darwin/arm64`). 100% pure Go so cross-compilation (`GOOS=windows`, `GOOS=linux`, `GOOS=darwin`) succeeds natively with zero CGo toolchain dependencies. Recommended vetted pure-Go packages: `github.com/andybalholm/brotli` (WS `ver=3`), `google.golang.org/protobuf/encoding/protowire` (V2 danmaku), `nhooyr.io/websocket` or `github.com/gorilla/websocket`, and pure-Go storage (serialized atomic JSON or pure-Go SQLite e.g. `modernc.org/sqlite`). |
| **Frontend SPA & Embed Decoupling** | **React 19 + TypeScript + Vite + Tailwind CSS** (verified local toolchain: `node v26.0.0`, `pnpm 10.0.0`, `npm 11.12.1`). Compiled into `web/dist/`. A dedicated package owning `web/dist` (e.g., `web/embed.go` with `//go:embed all:dist` and a `-tags dev` stub) exposes an `fs.FS` injected into `server.New(cfg, spaFS)` so `internal/...` compiles and passes `go test -race ./...` cleanly without circular embed paths. |
| **Embedded Route Precedence** | Register handlers in strict order: (1) `/api/v1/*` (returns typed JSON `404` on unknown API paths—never HTML), (2) `/assets/*` & static files (returns real `404` on missing JS/CSS chunks—never `index.html`), (3) `GET`/`HEAD` SPA navigation fallback to `index.html` with `Cache-Control: no-store`. |
| **Build Metadata Injection** | Inject version & build timestamp at compile time via Go `-ldflags "-X <mod>/internal/buildinfo.Version=... -X <mod>/internal/buildinfo.BuildTime=..."` and Vite `define: { __ECHOCAST_BUILD_TIME__: ... }` so frontend/backend stale-instance detection works from Day 1. |
| **Optional Native Media Tools** | **FFmpeg & FFprobe** (verified local toolchain: `ffmpeg 9.0.1`). Probed independently at startup (`PATH` or local-owner configured path; never mutable by LAN clients). Required for live recording, HLS-to-FLV remuxing, MP4 clip/cover export, Safari `.flv` local-replay remux, and Smart Segmentation (`silencedetect`/`freezedetect`). Core VOD radio, native FLV/HLS live viewing, danmaku, schedule, songlist, and analytics work cleanly without FFmpeg, surfacing exact capability availability in UI. |
| **Deployment Modes** | 1. **Desktop Local Mode (Default)**: Binds `127.0.0.1:<port>` (auto-increment on conflict; `--port 0` supported for ephemeral port) and opens the system browser on macOS, Windows, and Linux.<br>2. **LAN Web Mode (`--host 0.0.0.0`)**: Authenticated via pairing secret (`HttpOnly; SameSite=Lax` cookie, optional `--tls-cert`/`--tls-key` or `--trusted-proxy` TLS termination) with strict loopback-only owner capability gates.<br>3. **Container Mode `[M3]`**: Multi-stage `Dockerfile` + `docker-compose.yml` mounting `/data` and `/recordings`.<br>4. **Native Packaged Desktop `[M3]`**: Lightweight tray/launcher wrappers packaged as macOS `.app`/`.dmg`, Windows `.exe` (with OneDrive-aware desktop shortcut & `echocast://` bookmark protocol), and Linux binaries via GitHub Actions CI/CD.<br>5. **Mobile / Android Companion Readiness**: Responsive touch-first UI (`env(safe-area-inset-*)`, 40–44px targets) and `--no-auto-exit` flag compatible with an Android WebView shell. |

### 1.4 Durable Storage Ownership, `<DataDir>` Layout & Recovery Contract
Packaged binaries may reside in read-only directories (`/Applications`, `Program Files`). EchoCast keeps profile state in a writable directory. An explicit `--data-dir` takes precedence over `ECHOCAST_DATA_DIR`, then the platform rules apply:
- **macOS**: `~/Library/Application Support/EchoCast/`
- **Windows**: Prefer an existing writable `data\` beside the executable. Create it for a fresh profile if the executable directory is writable. When no portable directory exists and legacy config, credentials or store files exist, keep using `%LOCALAPPDATA%\EchoCast\`. The local directory also serves as the fallback when portable storage is unavailable.
- **Windows migration**: Owner capabilities expose the selected directory and its reason. Owner Settings can migrate a legacy profile when the portable destination is absent and the executable directory is writable. Reject active recordings, quiesce the profile under its lock, verify the copy in a private staging directory, and publish only into a vacant destination. Rebind the existing console address and retain the source as a backup.
- **Linux**: `$XDG_DATA_HOME/echocast/` (default `~/.local/share/echocast/`)

**Strict 4-Domain Directory Separation** (durable user state MUST NEVER live inside disposable `cache/`):
1. **`.lock`** — OS-held exclusive lock (`flock` on Unix / `LockFileEx` on Windows) acquired on canonical `<DataDir>` before opening any writable store. Prevents two instances on different ports from corrupting the same data directory.
2. **`instance.json`** (`0600` on Unix / owner-only ACL on Windows) — Active `{ instance_id, pid, host, port, build_time, control_token }`. Written after bind; removed on clean shutdown. Used for profile-bound single-instance detection and authenticated `--stop`.
3. **`config.json`** (`schema_version: 1`) — App preferences, channel registry (strictly partitioned by streamer `uid`), shortcuts, startup view, recorder settings, manual category overrides, and owner-granted filesystem roots.
4. **`credentials.json`** (created directly with `0600` mode on Unix / owner-only ACL on Windows—never `0644` then `chmod`; `schema_version: 1`) — Bilibili session cookies, web refresh token and check timestamps, persisted `buvid3`/`buvid4`/`b_nut`, monotonic `account_gen`, and domain-isolated Weibo cookie jars. Never included in diagnostics or exports. Cookie rotation commits the new credentials before confirm and preserves `account_gen`.
5. **`store/` (Durable User-Authored State — NEVER cleared on cache purge)**:
   - `playlists.json` — User playlists, track favorites, custom tags.
   - `song_tags_override.json` — Upgrade-safe user overrides to bundled clean-room song tagging dictionary.
   - `annotations/<uid>.json` — Revisioned `AnnotationSet` records (`MediaRef`, manual `M` marks, accepted segments, rejected candidate IDs, deletion decisions, undo stack).
   - `follower_history/<uid>.json` — Daily-sampled streamer follower trends.
   - `recordings_index.json` — Published recording & fragment manifests (`recording_id`, `fragment_id`, duration, media-time origin, sidecar status, interruption reason).
   - *(Alternatively, `store/echocast.db` using pure-Go SQLite with WAL mode & `busy_timeout` is permitted as long as `CGO_ENABLED=0` and all revision/transaction/backup invariants hold.)*
6. **`cache/` (Strictly Disposable / Reconstructible)**:
   - `catalog_<uid>.json`, `signals/<uid>/<bvid>_<cid>.json` (raw segmentation observations separate from user annotations), `avatars/`, `vtbs_info.json`, `lyrics/`, `crawl_checkpoints/`.
7. **`logs/` & `feedback/`** — Rotating line-buffered server/recorder logs (e.g., 5 MB × 3; mandatory when running windowless) and self-contained local diagnostic archives.

**Persistence & Concurrency Invariants**:
- **Revision-Checked Transactions**: All user edits (`config`, `playlists`, `annotations`) serialize read-modify-write via per-store `sync.RWMutex` (or DB transaction) and check `expected_revision` so two open browser tabs cannot silently overwrite each other's changes.
- **Atomic Write & Windows Lock Resilience**: Write to a same-directory temp file -> `fsync` -> rename with bounded retry on Windows `ERROR_ACCESS_DENIED` / `ERROR_SHARING_VIOLATION` (antivirus/indexer hooks) + `fsync` parent dir on Unix.
- **Schema Versioning & Recovery**: Validate `schema_version` on load; refuse unsupported newer schemas cleanly with actionable error (never silently downgrade/wipe); back up before migrations; quarantine unparseable corrupt files to `.bak.<ts>` and recover from last-known-good backup when available.

### 1.5 Composition Root, Modularity & Canonical `/api/v1/*` Surface
A single composition root in `cmd/echocast` owns the lifecycle of: `store`, `credentials` (`account_gen` broker), `security` middleware, `http` transports (isolated per provider), `ffmpeg` process supervisor, `danmaku` hub, `recorder` orchestrator, `segmenter` job scheduler, and `ws/events` hub. Handlers never spawn ad-hoc credentials stores or untracked subprocesses.

**Canonical `/api/v1/*` Route Namespace** (shared cleanly across M1, M2, M3):
- **Health & Lifecycle**: `GET /api/v1/health`, `POST /api/v1/lifecycle/shutdown` *(owner/token)*, `GET /api/v1/capabilities` *(ffmpeg/ffprobe/os/buildinfo)*.
- **Auth & Pairing**: `POST /api/v1/auth/lan-unlock`, `GET /api/v1/auth/status`, `POST /api/v1/auth/qr/generate` *(owner)*, `GET /api/v1/auth/qr/poll` *(owner)*, `POST /api/v1/auth/csrf` *(owner)*, `POST /api/v1/auth/logout` *(owner)*, `POST /api/v1/auth/keepalive/check` *(owner)*, `POST /api/v1/auth/weibo/*` *(owner, M2)*. Keepalive status exposes eligibility, expiration and timestamps. Refresh credentials stay on the server.
- **Channels & Onboarding**: `GET/POST /api/v1/channels`, `PATCH/DELETE /api/v1/channels/{uid}`, `POST /api/v1/channels/probe`, `GET /api/v1/channels/followings`, `POST /api/v1/channels/batch-import`, `POST /api/v1/channels/{uid}/refresh`.
- **Radio & EPG**: `GET /api/v1/radio/schedule` *(returns immutable `ScheduleRevision`)*, `GET /api/v1/radio/epg?horizon=24h|72h|full`, `GET /api/v1/radio/playplan`, `POST /api/v1/radio/random`, `PATCH /api/v1/radio/category-override`.
- **Live Room & Danmaku**: `GET /api/v1/live/status`, `GET /api/v1/live/playplan?room_id=...`, `GET /api/v1/live/emoticons?room_id=...`, `POST /api/v1/live/send`, `GET /api/v1/live/dashboard/{room_id}/*` *(M2)*.
- **Brokered Media Proxy (Handle-Based)**: `GET/HEAD /api/v1/proxy/media/{handle}`, `GET /api/v1/proxy/image/{handle}`, `GET /api/v1/proxy/hls/{handle}`, `GET /api/v1/proxy/mpd/{handle}`, `WS /api/v1/proxy/ws/live/{handle}`.
- **Multiplexed Real-Time Event & Presence Bus**: `WS /api/v1/ws/events` *(single socket per tab: topics `danmaku:<room_id>`, `live_status`, `recorder`, `jobs`, plus auto-exit presence lease)*.
- **Annotations, Segments & Export**: `GET/PUT /api/v1/annotations/{ref}`, `POST /api/v1/annotations/{ref}/apply`, `POST /api/v1/segments/jobs`, `GET/DELETE /api/v1/segments/jobs/{id}`, `POST /api/v1/export/clips` *(M2)*, `POST /api/v1/export/cover-preview` *(M2)*, `POST /api/v1/export/cover-commit` *(M2)*.
- **Songlist, Lyrics, Dynamics & Analytics `[M2]`**: `/api/v1/playlists/*`, `GET /api/v1/lyrics/search`, `GET /api/v1/dynamics/{uid}`, `GET /api/v1/analytics/viewer/*`, `GET /api/v1/analytics/streamer/{uid}/*`, `GET /api/v1/discovery/*`.
- **Recorder & Local Replay `[M2]`**: `/api/v1/recorder/rooms/*`, `/api/v1/recorder/settings`, `/api/v1/recorder/files`, `GET /api/v1/recorder/replay/{file_id}?start=<sec>`, `GET /api/v1/recorder/danmaku/{file_id}`, `/api/v1/recorder/logs`.
- **Rooted Filesystem, Settings, Diagnostics & Updates**: `GET /api/v1/fs/roots` *(owner)*, `GET /api/v1/fs/list?root_id=...&rel=...` *(owner)*, `POST /api/v1/fs/open` *(owner)*, `GET/PATCH /api/v1/settings`, `POST /api/v1/diagnostics/report`, `GET /api/v1/updates/check`.

---

## 2. Security, Authorization & Containment Architecture (Mandatory)

### 2.1 Role & Route Capability Matrix

| Capability / Endpoint Group | Unpaired LAN Peer | Paired LAN Viewer (`HttpOnly` Cookie) | Local Owner (Loopback `127.0.0.1` / `::1`) |
| :--- | :---: | :---: | :---: |
| `GET /api/v1/health`, `POST /api/v1/auth/lan-unlock`, static SPA shell | Allow (minimal non-sensitive health) | Allow | Allow |
| Read channels, radio schedule, EPG, live status, dynamics, songlists, brokered media/HLS/WS-FLV handles, `WS /api/v1/ws/events` (read topics) | **Deny (`401`)** | **Allow** | **Allow** |
| Playback preferences (tab-local), viewing annotations, reading local recording replays | **Deny (`401`)** | **Allow** | **Allow** |
| Account-scoped mutations (send Bilibili danmaku, modify channels/playlists/annotations, start/stop configured room recording) | **Deny (`401`)** | **Deny by default** *(opt-in `--lan-allow-control` + CSRF header)* | **Allow** *(with `Origin` + CSRF check)* |
| **Host & Credential Owner Actions**: `/api/v1/fs/*`, `/api/v1/lifecycle/shutdown`, `/api/v1/auth/qr/*`, `/api/v1/auth/csrf`, `/api/v1/auth/logout`, `/api/v1/auth/keepalive/check`, `/api/v1/auth/weibo/*`, FFmpeg path config and installation, recorder output-root/webhook mutations, updater execution | **Deny (`403`)** | **ALWAYS Deny (`403` Loopback-Only)** | **Allow** *(loopback IP verified, ignoring untrusted `X-Forwarded-For`)* |

### 2.2 Loopback CSRF / DNS-Rebinding & LAN Transport Security
1. **Strict Host Validation (Both Listeners)**:
   - On loopback (`127.0.0.1` / `[::1]`), reject any request whose `Host` (port stripped) is not `127.0.0.1`, `localhost`, or `[::1]` (`403 Forbidden`, defeating DNS rebinding).
   - On LAN (`0.0.0.0`), accept loopback hosts, local interface IPs, or explicitly configured `--allowed-hosts`. Never emit `Access-Control-Allow-Origin: *`.
2. **Origin & CSRF Enforcement**:
   - Validate `Origin` matches the server's allowed authority on **every non-GET/HEAD/OPTIONS request AND every WebSocket upgrade** (browsers do not preflight WebSockets!). Absent `Origin` is accepted on mutating routes only when carrying the `X-EchoCast-Control-Token` from `instance.json` (CLI `--stop`) or non-browser direct loopback tools with `Sec-Fetch-Site` absent.
   - Require `X-EchoCast-CSRF` header (double-submit or session-bound token) on cookie-authenticated mutations.
3. **LAN Pairing & TLS**:
   - When `--host` is non-loopback, auto-generate a 32-byte cryptographically random pairing token (or accept `--lan-token`), print the pairing URL + QR in terminal, and exchange via `POST /api/v1/auth/lan-unlock` for an `HttpOnly; SameSite=Lax` cookie (`Secure` set when TLS is active via `--tls-cert`/`--tls-key` or `--trusted-proxy`). Optional explicit `--lan-no-auth` opt-in prints a prominent security warning in terminal and UI.
   - Media `<video>` GETs authenticate via the session cookie or short-lived handle token in the opaque handle path—never assuming `<video>` sends custom `Authorization` headers.
4. **Account Generation (`account_gen`) Revocation**:
   - Increment `account_gen` on login, logout, or account switch. Bind private caches, server-issued media handles, and private danmaku/viewer subscriptions to `account_gen` so pre-logout handles and caches become invalid immediately.

### 2.3 Closed Outbound Media Broker & Per-Hop SSRF Defense
1. **Server-Issued Scoped Media Handles (No Open Proxy)**:
   - Clients NEVER pass arbitrary raw upstream URLs to `/api/v1/proxy/media` or `/api/v1/proxy/image`. Instead, EchoCast's own resolver endpoints (`playplan`, `dynamics`, `channels`, `hls` rewriter) mint short-lived, HMAC-signed or server-stored opaque handles bound to `{ target_url, purpose, referer_policy, account_gen, representation_id, expires_at }`.
2. **Per-Hop Destination & Dial Validation**:
   - Centralized outbound policy checker validates every initial URL AND every HTTP redirect hop (`CheckRedirect`, max 5 hops):
     - Scheme MUST be `https` (except explicitly owner-configured webhooks).
     - Host normalized (lowercased, trailing dot trimmed) MUST match exact domain or dot-prefixed subdomain (`host == d || strings.HasSuffix(host, "."+d)`) of the purpose allowlist:
       - *Bilibili Media/Images*: `bilivideo.com`, `bilivideo.cn` (including non-standard ports e.g. `:8082`), `hdslb.com`, `bilibili.com`, `akamaized.net`, `szbdyd.com`.
       - *Weibo Images*: `sinaimg.cn` (strictly `Referer: https://weibo.com/`, zero Bilibili cookies).
       - *`b23.tv` Short-Link Expansion*: zero cookies; final destination must be `*.bilibili.com`.
     - Custom `DialContext` resolves DNS, rejects loopback/link-local/RFC1918/ULA/multicast IPs, and dials the validated IP directly while preserving normal TLS `ServerName` certificate verification (defeating DNS-rebinding SSRF). Apply equivalent destination checks when falling back to OS proxy.
   - Strip ambient cookies and upstream `Set-Cookie` headers in both directions on media/image proxy responses; force `Content-Type: image/*` on image handles.
   - **Webhooks**: Treat as owner-granted outbound destinations (`http`/`https` only); block private/loopback IPs by default unless local owner explicitly enables `allow_private_webhooks: true`.
3. **FFmpeg Brokered Input Policy**: Pass FFmpeg only brokered local loopback handles or validated policy URLs with restricted `-protocol_whitelist file,http,https,tcp,tls,crypto` (or local `file,pipe`) and fixed argument arrays (zero shell interpolation).

### 2.4 Rooted Filesystem Containment (`os.Root`) & Template Sanitization
1. **Owner-Granted Roots & `os.Root` (Go 1.26)**:
   - Local owner configures allowed roots with explicit permissions (`list`, `read-media`, `create-output`). APIs expose opaque `root_id`, `dir_rel`, and `file_id`—never raw arbitrary host paths to non-owner clients. `<DataDir>` and `credentials.json` are permanently excluded from browsable roots.
   - Perform all browsing, media reads, clip exports, and recorder file creation relative to **`os.OpenRoot(rootPath)`** (`os.Root`), enforcing kernel/OS traversal-resistant open/create semantics across symlinks and Windows junctions/reparse points.
2. **Template Component Sanitization & Safe Publication**:
   - Sanitize every substituted placeholder (`{{ title }}`, `{{ name }}`, `{{ roomid }}`, etc.) BEFORE path assembly: replace `/`, `\`, `..`, control chars (`\x00-\x1f`), Windows-illegal chars (`<>:"|?*`), trailing dots/spaces, and prefix Windows reserved names (`CON`, `PRN`, `AUX`, `NUL`, `COM1-9`, `LPT1-9`).
   - Claim new outputs exclusively (`O_CREATE|O_EXCL`) inside `os.Root` or write to service-owned `.part` staging files inside the rooted directory and atomically publish upon completion/validation.

---

## 3. Lifecycle, Child-Process Supervision & Auto-Exit State Machine

### 3.1 Single Lifecycle Ownership & `internal/ffmpeg` Supervisor
- **Context Ownership**:
  - *Recorders & Background Segmentation/Export Jobs*: Owned by the application root context (survive browser tab closes or HTTP client disconnects!).
  - *Live Media Proxy / WS-FLV Streams*: Owned by the subscriber connection context (cancelled immediately on client disconnect, WS Close frame, or write deadline timeout).
- **Single `ffmpeg` / `ffprobe` Supervisor**:
  - Every successful `cmd.Start()` is paired with exactly one tracked `cmd.Wait()`.
  - **Mandatory Concurrent Pipe Draining**: Always drain both `stdout` and `stderr` concurrently into bounded ring buffers (e.g., 64 KB) so FFmpeg can NEVER deadlock on a full OS pipe buffer.
  - **Two Execution Modes**:
    1. `RunInteractiveRecorder`: Keeps `stdin` pipe open strictly for control (media input passed via URL/file arg, never stdin). On graceful stop: write `"q\n"` + close stdin -> wait up to `5s` -> `SIGTERM` -> wait `2s` -> terminate process group (`Setpgid: true` on Unix; Windows Job Object `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`).
    2. `RunCancellable` (HLS remux, clip export, cover preview, segmenter, `ffprobe`): Passes `-nostdin`, binds process group / Windows Job Object, terminates group immediately on `ctx.Done()`.

### 3.2 Explicit Auto-Exit Presence Lease & Authenticated `--stop`
- **Presence Lease via `/api/v1/ws/events`**: Every open browser tab maintains one `/api/v1/ws/events` socket.
- **Auto-Exit Invariants**:
  - Auto-exit is **disabled** whenever: `--no-auto-exit` is passed, `--host` is non-loopback, System Tray is active `[M3]`, `activeRecordings > 0`, OR `keep_alive_for_auto_record` is enabled with armed Auto-Record monitors.
  - When enabled: **60-second startup grace** waiting for the first browser tab, and **15-second post-last-tab-disconnect grace** (surviving reloads and channel switches cleanly) before triggering ordered shutdown.
- **Single-Instance & `--stop` Protocol**:
  - On bind conflict on default port, inspect `<DataDir>/instance.json` and probe `/api/v1/health` verifying matching `instance_id`; if the same profile is already running, open its URL in the browser and exit cleanly; if a different service occupies the port, auto-increment up to 20 ports.
  - On `runtime.GOOS == "windows"`, set `SO_EXCLUSIVEADDRUSE` via `net.ListenConfig.Control` in `listener_windows.go` so another `SO_REUSEADDR` process cannot hijack the bound port.
  - `--stop` reads `<DataDir>/instance.json`, authenticates via `X-EchoCast-Control-Token: <token>` to `POST /api/v1/lifecycle/shutdown` (strictly targeting that profile's bound host:port), waits up to 12s for ordered finalization, and verifies process exit.
- **Ordered Shutdown Sequence**: Stop accepting new requests/jobs -> stop schedulers -> close tracked HTTP/WS playback streams -> request graceful `q\n` finalization on all active recorders (up to deadline) -> kill any lingering child process groups -> `Wait()` and reap every child -> persist final/interrupted recording manifests -> remove `instance.json` -> release `<DataDir>/.lock`.

---

## 4. Zero-Omission 3-Milestone Execution Plan

Every single feature in Section 5 is mandatory for EchoCast v1.0. To guarantee rock-solid engineering with zero shortcuts or stubs, implementation is cleanly sequenced into **3 independently runnable, verified milestones**:

| Milestone | Scope (100% Zero-Omission Parity Across M1+M2+M3) | Exit Gate |
| :--- | :--- | :--- |
| **Milestone 1 (M1): Rock-Solid Foundation, Media Engine & Primary Workbench** | **Backend Foundation**: `CGO_ENABLED=0` pure-Go single binary + `web/embed.go` `fs.FS` decoupling, build-timestamp injection, per-`<DataDir>` `.lock` + `instance.json` + 4-domain store (`config`, `0600` `credentials`, durable `store/` with revisioned atomic transactions, disposable `cache/`), full Security & Capability boundary (loopback Host/Origin/CSRF, LAN pairing token + loopback-only owner gate, scoped media handles + per-hop SSRF, `os.Root` rooted FS browser), single `ffmpeg`/`ffprobe` supervisor, `/api/v1/ws/events` multiplexed hub + auto-exit presence lease + authenticated `--stop`, frozen `MediaRef`/`AnalysisRun`/`AnnotationSet` schemas + real M1 `silencedetect` job runner.<br>**Bilibili & Streaming Engine**: WBI (`%20` encoding, 6h TTL, singleflight, one-shot `-352` retry), persistent `buvid3`, dual-bucket `main`/`live` 412 backoff (breaker generations, `Retry-After`, HTTP `412` + JSON `-412`), token bucket, QR login + `account_gen` invalidation, followings batch import, series/season discovery, `PlaybackPlan` (root-relative DASH MPD + 2-byte edge warm + iOS Safari `durl` fallback), live v2 + HLS `.m3u8`/`#EXT-X-MAP` URI rewriter + WS-FLV proxy + corrected FLV shared-epoch normalizer, server-side Live Danmaku WS (zlib/brotli, `DANMU_MSG` + V2 Protobuf, bounded payloads, 6-room pool, send + emoticons).<br>**Polished M1 SPA Views** *(zero dead placeholder tabs!)*: Onboarding (single + UID/room disambiguation + QR + paginated following drag-box batch import + server-side 8-swatch WCAG AA accents), **24/7 Replay Radio & Custom Player** (immutable `ScheduleRevision`, hash-sorted shuffle, 4-state loop machine, Theater 3-col, manual `M` annotation drawer + `Apply`/Undo, Song-Only, Skip-Silence, basic `silencedetect` job), **Live Room & Danmaku** (FLV/HLS playback, chat, emoticons, quick phrases, repeat sender with server >=1s floor, manual CSRF fallback), **EPG Schedule** (24h/72h/Full), **Settings, About & Redacted Local Diagnostics** (3 switcher modes, 11-action physical-code shortcuts + `M` + layered `Esc`, Dark/Light zero-flash, `zh-Hans`/`zh-Hant` compile-time parity, build-mismatch detector, non-destructive update-check modal opening release page, allowlisted diagnostics + client compressed screenshots, responsive mobile/tablet). | `tsc --noEmit` + Vite build clean; `go vet ./...` + `go test -race ./...` + `CGO_ENABLED=0` cross-builds (`windows`/`linux`/`darwin`); workspace-local ephemeral-port behavioral harness passing real media/FLV/HLS/Range/security/storage/FFmpeg-silencedetect/active-shutdown checks; clean `git status`. |
| **Milestone 2 (M2): Full Operational Workbench Parity** | 1. **Songlist / Playlist Workbench + Music-Player Overlay + LRCLIB Two-Pass Lyrics** (lazy favorites `cid` hydration, bundled clean-room tag dictionary + `store/song_tags_override.json`, hidden single-value axes, table click safety, boundary notices, isolated LRCLIB client).<br>2. **1–9 Multi-View Monitoring Wall** (Adaptive/Fixed 1,2,4,6,9/Freeform/Portrait, drag-reorder, Spotlight focus + focused chat sidebar, minimized-tile stream teardown, auto low-bandwidth at >=4 tiles, `mpegts.js` MSE eviction, Discovery tabs including Agency Rosters via cached `vtbs.moe`, Two-Stream leading-stream slowdown sync with lag/confidence/headroom).<br>3. **5-Panel Live Danmaku Dashboard** (Live Chat, SC backfill, Song Request queue workflow, Gifts/Memberships accounting, 3-tab Audience).<br>4. **Live Recorder & In-App Seekable Local Replay** (4-subview manager, serialized per-room capture state machine, destination disk reserve + low watermark, `.part` -> indexed fragment manifest, zero-transcode FLV + split-synced XML sidecar rotation + recorder danmaku priority, `os.Root`-contained sanitized templates, Webhook v1/v2 with SSRF guard, server-side FLV keyframe index `?start=<sec>` seekable replay + Safari remux fallback + scaled scrolling danmaku).<br>5. **MP4 Clip Export & On-Demand 16:9/3:4 Cover Preview/Export** (keyframe-fast + frame-accurate paths, A/V probe, atomic publish, bounded 20 MB cover preview LRU).<br>6. **Social Feed & Viewer Archive / Insights** (Bilibili Space dynamics, Floating Status Drawer, optional Weibo feed with numeric UID + domain-isolated cookie jars + `sinaimg.cn` Referer proxy, `vtb.cat` 2-tab Viewer Archive & Streamer Insights with isolated provider timeouts/budgets). | All M1 + M2 unit/integration tests pass with `-race`; full end-to-end recording chain verified (capture -> disconnect -> graceful shutdown -> restart -> authenticated seekable replay with synced danmaku); multi-view 9-tile + HLS-only room verified. |
| **Milestone 3 (M3): Full 4-Signal Smart Segmentation Explorer, Native Packaging/CI & Browser E2E** | 1. **Full 4-Signal Smart Segmentation Explorer** (§6: audio-only `silencedetect` + 360P keyframe-only `freezedetect` + WBI comment timestamps + `seg.so` 15s-bin danmaku energy curve + interactive sparkline/review UI + 4h/8h resource benchmarks).<br>2. **Native System Tray, Verified Auto-Updater & Cross-Platform Packaging/CI**: System tray synced with Recorder Settings + active-recording exit guard; signed/SHA-256 verified opt-in updater (`version.json` + OS update lock + atomic staging); macOS `.app`/`.dmg`, Windows `.exe`/OneDrive Shell Folders shortcut/`echocast://`, Linux/`Dockerfile`/`docker-compose.yml`, GitHub Actions release matrix, Android WebView shell integration hooks.<br>3. **Automated Cross-Browser Playwright E2E Suite & Final Independent Parity Audit**: Chrome/Firefox/Safari + mobile portrait verification across all 9 domains. | Full M1–M3 tests + Playwright E2E pass; reproducible CI release artifacts across macOS/Windows/Linux; 100% feature parity certified. |

---

## 5. Complete Feature Parity Matrix (Zero Omissions)

### 5.1 Onboarding & Multi-Streamer Channel Management `[M1]`
- **First-Run Channel Selection Screen**: Card grid of configured streamers (avatar + full display name; click enters channel) + "Add Streamer" card. Shown on fresh browser sessions; `sessionStorage` suppresses repeat prompts on reload within the same tab, with a one-click "Continue with last streamer" shortcut. Deleting the last streamer returns cleanly to empty onboarding.
- **Single-Streamer Probe & Numeric UID/Room Disambiguation**: Accepts Bilibili UID (`mid`), live room ID, or pasted space/live URL. Probes both `Room/get_info` and `Master/info`: if numeric input `N` resolves to a live room whose `uid != N` and `N` has no live room of its own, auto-resolves to `room.uid` with a transparent confirmation banner; if both exist as distinct creators, prompts the user with both names/IDs to choose. Discovers profile, avatar, live room, and all **Series** (`series_id`) and **Season/Collection** (`season_id`) replay archives.
- **First-Run QR Sign-In & Paginated Following Batch Import**: Direct QR sign-in button on onboarding (outside single-streamer form). Signed-in users can expand their full paginated followed-streamers list (filtered to accounts with live rooms), search by name/UID, multi-select via click or **click-and-drag box selection**, and batch-import (skipping duplicates, deferring heavy archive probes until needed).
- **Custom Display Aliases**: Defaults to platform nickname; user-editable alias reflected across header, browser tab title, channel header, onboarding cards, and About attribution. Stored without hard truncation; narrow containers truncate via CSS ellipsis.
- **Server-Side Avatar 8-Swatch Accent Extraction**: Go backend extracts up to **8 perceptually distinct candidate swatches** from cached avatars (`image/jpeg`, `image/png`, `golang.org/x/image/webp`; excluding pure background/transparent pixels and consolidating neutral grays) with coverage percentages, defaulting to a prominent chromatic swatch and precomputing WCAG AA Dark & Light accent tokens. Users can pick any swatch or custom hex color during onboarding or in Settings.
- **Multi-Channel Management, Default Channel & 3 Top-Bar Switcher Modes**: Settings section to add/edit aliases, pick/re-extract accents, choose/override archive source, set default landing channel, or delete. Header quick-switcher supports **multi-channel blending** (at least 1 active; right-click isolates single channel) in **3 user-selectable presentations**: (1) collapsible color-dot bar with hover expansion, (2) vertical dropdown with avatar + live badge, (3) two-column popover card grid.

### 5.2 24/7 Deterministic Wall-Clock Replay Timeline & Custom Media Player `[M1; Clip/Cover Export in M2; Full 4-Signal Segmenter in M3]`
- **Immutable `ScheduleRevision` & Deterministic Wall-Clock Broadcast**:
  - Publishes an immutable `ScheduleRevision` (`revision_id`, ordered `part_ids[]` with deterministic tie-breaks, validated positive integer durations, `seed`, `activation_epoch`, `total_cycle_sec`) consumed identically by both the Replay Player and EPG Schedule.
  - Guards `total_cycle_sec == 0` cleanly (no divide-by-zero). Background catalog refreshes publish a new revision applied on the next track transition or explicit "Resync to Live Clock"—never jumping the active video mid-playback.
  - Shows a **Blended-Mode banner** when multiple channels are blended, and an **Empty-Archive notice** when a channel has no archives yet.
- **Timeline Orders, Playback State Model & Unified 4-State Loop**:
  - Broadcast order: Chronological, Reverse-Chronological, and **Hash-Sorted Deterministic Shuffle** (`SHA-256(channel_seed || bvid || cid)` so adding one new archive never scrambles the schedule). Table display sort (Newest, Oldest, High-Activity) is independent.
  - Explicit playback clock state: `followClock` vs `manualOffset` vs `paused`. Tab visibility resync automatically resyncs ONLY when in `followClock` mode (preserving explicit EPG jumps!).
  - Shared **4-State Loop Machine** (Replay + Playlist): **Off**, **Single-Item Loop** (overrides Auto-Advance Off), **List Loop**, and **Random Next** (playlist overlay). With Loop Off + Auto-Advance Off, playback pauses cleanly at segment end without advancing title/clock.
  - Actions: **"Enter Live / Unmute"**, **"Random Program"** (weighted by activity/highlight score within filtered catalog), **"Resync to Live Clock"**, **"Reload Stream Preserving Position"**, and **Flicker-Free Reload Transition Veil** (hard 1500ms safety timeout).
- **Catalog Filtering, Manual Category Overrides & Search**: Category tag pills (with counts) filter without interrupting playback; local user category overrides persisted in `config.json`; keyword search (title/date) + paginated table.
- **Custom-Skinned Media Player Controls**: Hover-revealed top info & bottom control bars; RAF-previewed scrubbing progress bar committing once on pointer release (handles outside-window pointerup); buffered bar; hover/click vertical volume slider (hover-bridge + 120–320ms close grace); elapsed/total time; quality selector; playback speed (`0.5x–2.0x`); Picture-in-Picture (hidden if unsupported); fullscreen; in-player settings popover (mirror, loop, auto-advance, aspect fit, volume); native `<video>` controls strictly suppressed via DOM + CSS.
- **Theater / Widescreen Mode**: Full-viewport 3-column layout (collapsible left chapters/segments rail, center video stage, collapsible right upcoming queue / live chat rail); collapsing removes grid track cleanly; auto-exits when navigating to non-player views.
- **Skip-Silence, Chapter Navigation, Song-Only Mode & Manual Annotation (`M`)**:
  - Global persisted **Skip Silent/Idle Segments** toggle (consumes accepted `idle` intervals).
  - Chapter panel listing intervals with transparent provenance badges (`Verified` / `Comment` / `Auto-Estimate`) and one-click jump.
  - **Song-Only Mode**: Plays marked `song` segments sequentially with helpful empty-state prompt when none exist.
  - Interactive manual annotation drawer (`M` marks boundary at current time; split, merge, label, delete, undo, atomic revision-checked save via `AnnotationSet`) + M1 real FFmpeg `silencedetect` background job runner using the frozen `AnalysisRun` / `Apply(runID, baseRevision)` contract.
- **Local MP4 Clip Export & On-Demand Cover Frame Selection `[M2]`**:
  - Multi-select segments from chapter panel, customize filenames (sanitized + collision numbering), select output directory via rooted in-app folder browser.
  - Supports **Keyframe-Aligned Fast Mode** (`-c copy`) and **Frame-Accurate Re-Encode Mode** (reporting actual cut timestamps, encoding cost, and source resolution transparently), resolving both DASH video+audio tracks, probing output streams/duration, and publishing atomically from `.part` with per-clip batch outcome reporting.
  - On-demand in-memory **16:9 landscape** and **3:4 portrait** cover frame previews stored in a bounded LRU (`max 20 MB`, 5-min TTL); full-resolution cover files written to disk **only** after explicit user confirmation.

### 5.3 Real-Time Live Room `[M1]` & 5-Panel Danmaku Dashboard `[M2]`
- **Authoritative Live Status & Dual-Format Playback `[M1]`**: Online/offline determined strictly by `Room/get_info` / `get_status_info_by_uids` + WS `LIVE`/`PREPARING` push. Plays via `PlaybackPlan` supporting WS-FLV (`mpegts.js`) and brokered HLS/fMP4 (`hls.js` / native Safari HLS), showing live title, category, online/watched counters, and external link.
- **Live Danmaku Sidebar, QR Login & Manual CSRF Fallback `[M1]`**: Streaming chat sidebar (side-by-side landscape / stacked portrait) with persisted on/off toggle; global QR login modal (extracts `SESSDATA` + `bili_jct`, shows avatar/nickname/UID/VIP, sign out); quality selector with clear auth-tier guidance; masked manual `bili_jct` paste fallback in chat settings if missing.
- **Sending Danmaku, Quick Phrases, Emoticons & Repeat Sender `[M1]`**: 30-char indicator, Enter-to-send, clear-only-on-success, auto-refocus, saveable quick phrases, room-scoped native/fan-club emoticon picker (`dm_type=1`, lock icons), and optional tab-owned rate-limited repeat sender (`1–60s` in `0.5s` steps, `1–200` count, live remaining count, policy warning, auto-halt on 3 consecutive failures, backed by server-side hard `>=1.0s` send interval floor).
- **Centralized Room Danmaku Hub & 6-Room Viewer Cap `[M1]`**: At most one upstream Bilibili WS per canonical `room_id` + `account_gen`, shared via fan-out across Live Room, Dashboard, Multi-View overlays, and Recorder sidecars. Enforces a 6-room cap on viewer subscriptions (with 5–10s linger grace on unsubscribe), while **Recorder sidecar subscriptions always take priority** (sharing an open worker or preempting the oldest Multi-View overlay if at cap) and surfacing an explicit capacity-denied state when viewers exceed 6 rooms.
- **5-Panel Live Danmaku Dashboard `[M2]`**: Full-width synchronized view with room switcher + live counters and 5 uniform-header panels:
  1. **Live Danmaku** (All / Members / Fan-Badge filters + integrated composer).
  2. **SuperChat** (All / Unread filters, mark-read / mark-all-read, `live_start_time - 120` snapshot backfill deduped by `id`).
  3. **Song Requests** (`Pending -> Approved -> Playing -> Played`, Approve / Skip / Next / Clear Queue; queue management only).
  4. **Gifts & Memberships** (All / Memberships / Gifts; deduped by stable `tid`; excludes free gifts; `1,000` gold seeds = `¥1`; transparent note that pre-open history is unavailable).
  5. **Audience** (Online Viewers, Recent Entries/Follows deduped by `(uid, second)`, Active Guard/Membership Roster shown without inflating session gift totals or flooding the live gift stream).

### 5.4 Schedule / Electronic Program Guide (EPG) `[M1]`
- Segmented switch projecting the active `ScheduleRevision` forward across **Next 24 Hours**, **Next 72 Hours**, and **Full Cycle**, showing projected start time, title, category, duration, and summary stats.
- Click any item to jump immediately (entering `manualOffset` clock mode until the user clicks "Resync to Live Clock").

### 5.5 Songlist / Playlist Workbench & Synced Lyrics `[M2]`
- **Multi-Source Import**: Single video URL/BV, collection/series URL, favorites folder URL (with **lazy on-playback `cid` hydration** to prevent 412 storms on large folders!), or `b23.tv` short link (auto-expanding full collection).
- **Multi-Playlist Management & Incremental Refresh**: Switch/create (auto-deduplicating duplicate names with numeric suffix)/rename/delete; incremental refresh pulls newly added upstream videos while preserving user favorites and custom tags in `store/playlists.json`.
- **Bundled Clean-Room Song Tagging Dictionary & Smart Filters**: Embedded starter `default_tags.json` merged non-destructively with `store/song_tags_override.json`; standardized **Language** (`Chinese`, `Japanese`, `English`, `Korean`, `Other`), **Style** (`Pop`, `Ballad`, `Rock`, `Dance`, `Folk`, `Traditional`, `Jazz`, `Classic`, `Children's`, `ACG`, `Uncategorized`), and **Vocalist** filters. Auto-hides any axis with `<2` distinct values; multi-select batch tag edit & move.
- **Click Safety, Playback Resume & Music-Player Overlay**: Table row click NEVER triggers playback (explicit Play button only); Play All / non-repeating Shuffle Play; resumes last track & timestamp on re-entry; Prev/Next stop cleanly at boundaries with notice when List Loop is Off; Music-Player Overlay covers video stage only (rotating cover art, metadata, **LRCLIB two-pass synced/plain lyrics**, heart favorite, seek, transport, volume, slide-out queue drawer).

### 5.6 Multi-View Monitoring Wall (1–9 Streams) `[M2]`
- **Layouts, Discovery & Resource Budget**:
  - 1–9 concurrent streams in full-width grid; entering cleanly tears down single-channel playback audio.
  - Layouts: **Adaptive** (uncropped `contain` fit across landscape & portrait), **Fixed Grids** (`1, 2, 4, 6, 9`), and **Freeform** (draggable/resizable). Drag-to-reorder (suppressing post-drag synthetic clicks), **Spotlight Focus**, per-tile **Minimize/Restore** (`Hidden N` toolbar popover + **Minimize-All Recovery Card**).
  - **Resource Discipline**: Minimized tiles tear down their live WS stream immediately and reconnect on restore; auto-default to low-bandwidth quality (`qn=150` or lowest non-source tier) when adding the 4th+ active tile unless overridden; `mpegts.js` strict MSE eviction (`autoCleanupSourceBuffer: true`, `maxBackwardDuration: 15`, `minBackwardDuration: 8`, `liveBufferLatencyChasing: true`).
  - Discovery sidebar tabs: **Configured Channels** (auto-hides "Collapse Streamer List" button unless Focused Chat is open), **Followed Live**, **Recommended Category Live** (`Area/getRoomList`), and **Agency / Group Rosters** (built-in & extensible directories with `vtbs.moe`-filtered non-destructive append-only sync), plus manual ad-hoc room add.
- **Per-Tile Controls, Danmaku & Two-Stream Sync**:
  - Container-width progressive-disclosure hover bar (always preserving Solo Audio, Focus, Fullscreen, External Link); independent persisted volume per stream (invalid/missing defaults safely to **muted**, never 100%); global & per-tile quality; click-on-tile single-stream reconnect (short cooldown + generational watchdog token resetting stall baseline).
  - Per-tile floating danmaku overlay (width-scaled font, respects 6-room viewer cap) + Focused Tile Sidebar Chat/Composer swap.
  - **Physically Valid Two-Stream Sync**: Samples downscaled luma vectors (`32×18` @ 5 fps over 15–20s ring buffer via same-origin offscreen canvas), computes normalized cross-correlation lag `Δt` + confidence + available buffer headroom, and **briefly slows down (`playbackRate: 0.85–0.92`) the LEADING stream** (stopping rate correction at the playable live edge, or only speeding up the lagging stream when buffered headroom `> Δt`), plus manual `±0.5s` nudge buttons and honest feedback on dissimilar scenes.

### 5.7 Social Feed Aggregation & Viewer Archive / Insights `[M2]`
- **Bilibili Space Dynamics & Floating Streamer Status Drawer**: Renders Space posts/media/live reservations (`ADDITIONAL_TYPE_RESERVE`) with brokered HTTPS images. Subtle corner status button (icon-only on portrait) opens quick-glance drawer preferring WS push, falling back to HTTP, and retaining last-known-good state on transient error.
- **Optional External Microblog (Weibo) Feed**: Per-streamer numeric UID binding (`/u/<uid>` / `/profile/<uid>`); local-owner manual cookie paste with strict domain-isolated jars (`weibo.com` vs `m.weibo.cn`), empirical post-body login verification (`visitor` vs `logged`, never caching a 200 login HTML page as empty feed), `Referer: https://weibo.com/` proxy for `*.sinaimg.cn` (optional local browser CDP helper strictly local-owner authorized in M3).
- **Viewer Archive & Streamer Insights (2-Tab Analytics via `vtb.cat`)**:
  - **Tab 1 — Personal Viewing Archive** (signed-in viewer's outbound activity): Spending Leaderboard, Danmaku Leaderboard, stat cards with scope & scan-coverage indicators, interaction donut chart, 24h histogram, searchable/filterable log (list & card views; >=5-page scan on streamer filter), word cloud.
  - **Tab 2 — Broadcast Calendar & Follower Trends** (strictly scoped to currently selected streamer): Monthly broadcast calendar with click-to-inspect sessions + daily-sampled follower trend chart (`store/follower_history/<uid>.json`).

### 5.8 Live Recorder & In-App Seekable Local Replay `[M2]`
- **Independent Room Recording Manager**: Full-width workspace with left nav rail (`Rooms`, `Recorded Files`, `Runtime Logs`, `Settings` — horizontal tabs on narrow viewports), quick-jump room list, master `Auto-Record` toggle, live header pill (`Idle` / `Waiting N` / `Recording N` with 1s ticking timers), bulk Start All / Stop All / Open Output Folder / Refresh, and View Menu (sort by None / Room ID / Recording State; display toggles noting tray dependency for desktop notifications). Add rooms independently by Room ID, URL, or UID.
- **Serialized Capture State Machine, Durability & Webhooks**:
  - One serialized state machine per room owning monotonic `recording_id` and `fragment_id`, making `Stop` and `Split` idempotent even when title-change split, stream reconnect, and manual Stop arrive concurrently.
  - Zero-transcode `.flv` capture via `internal/ffmpeg` interactive mode (`-c copy`, reconnect flags, `q\n` stdin finalization); writes `.part` media + sidecar files inside `os.Root`-contained sanitized template paths (`{{ roomid }}`, `{{ name }}`, `{{ title }}`, `{{ uid }}`, `{{ time }}`, `{{ date }}`, `{{ seq }}`, default toggle + live preview); publishes indexed fragment manifest to `store/recordings_index.json` upon closure/validation; reconciles interrupted partials cleanly on startup.
  - Per-volume disk-space reservation + running low-watermark monitor (halts new admission early enough to finalize active captures); max concurrent cap; flaky-fragment exponential backoff; title regex skip rules validated on save; optional cover capture; optional async **Webhook v1** (flat) and **Webhook v2** (`Event`/`EventData`) with SSRF guard.
- **Split-Synced Guest Danmaku Sidecar & Keyframe-Indexed Local Replay**:
  - Independent guest-capable (`uid=0` + `buvid3`) XML sidecar writer that rotates in lockstep with auto-splits (size/duration/title change), resetting `rel_sec` per fragment, flushing periodically, and never aborting video capture on WS error.
  - **Recorded Files** scans root & nested template subdirectories via `os.Root` + manifest index.
  - **Seekable Local FLV Replay (`GET /api/v1/recorder/replay/<file_id>?start=<sec>`)**: Scans FLV tag headers via `os.File.Seek` (zero payload read; ~50ms for 4 GB) into an LRU keyframe index keyed by `(path, mtime, size)`. Serves synthetic FLV header + cached AVC/AAC sequence headers (`ts=0`) + tags from nearest keyframe `<= start` re-based to `0` (works without FFmpeg and on crash-truncated `.flv`!). Serves `.mp4` via `http.ServeContent` (`Range`/`206`/`416`); on Safari/WebKit `.flv`, supports FFmpeg copy-remux to fragmented MP4 (`-movflags frag_keyframe+empty_moov+default_base_moof`). In-app modal renders synchronized multi-track scrolling danmaku with viewport-width-scaled fonts and last-complete-`</d>` truncated-XML recovery.

### 5.9 Appearance, i18n, Shortcuts, About, Diagnostics & Lifecycle `[M1; Tray/Verified Auto-Replace Updater/Packaging in M3]`
- **Zero-Flash Themes & Compile-Time i18n**: Inline pre-paint theme script in `index.html` (Dark default, Light with WCAG AA contrast-adjusted accents, video viewports stay dark). Instant `zh-Hans` / `zh-Hant` toggle backed by compile-time TypeScript key parity (`Record<keyof typeof zhHans, string>`). Dynamic tab title: `<Active Alias> - <Current View Name>`.
- **Full 11-Action Physical-Code Shortcuts + `M` + Layered `Esc`**: Keyed by `KeyboardEvent.code`, conflict detection, "Clear All", one-time seeding of 4 arrow-key defaults (`ArrowUp`/`ArrowDown` vol ±10%, `ArrowLeft`/`ArrowRight` seek ±10 seconds on VOD with live-stream toast notice) across all 11 actions (Play/Pause, Mute, Vol+, Vol-, Seek-, Seek+, Theater, Fullscreen, Random Program, Switch to Radio, Switch to Live). Contextual `M` marks segment boundary in annotation mode. Layered `Esc`: popovers/modals -> side drawers -> Theater mode. Strictly suppressed inside inputs/textareas/selects/sliders/contenteditable/IME composition.
- **Dedicated About View & Stale-Backend Detector**: Attribution + external link, non-official fan-tool copyright/takedown notice, plain-language explanation of deterministic broadcast model + **honest actual cycle duration & conditions for 24-hour non-repetition** (never falsely claiming 24h non-rep on a 2-hour catalog!), proxy/tier/limitations + FFmpeg capability status, catalog stats, synchronized update controls, and Settings About **Frontend vs. Backend Build Timestamp** mismatch banner.
- **Startup View, Rate-Limit Pill & Opt-In Updates**: Configurable default tab (URL hash takes precedence; empty onboarding always runs at 0 channels), default-muted & skip-silence toggles, top-bar 3-state rate-limit pill (Normal / Checking / Cooldown Countdown), footer "Stop Local Service" button.
  - *Updater Contract*: In **M1**, opt-in silent version check (GitHub Releases + `version.json` fallback) shows aggregated plain-language release notes with "Open Download Page", "Later", "Snooze 24h", and "Mute Auto-Prompts" (zero binary self-replacement in M1). In **M3**, the install uses an Ed25519-verified manifest and enforces exact byte length and SHA-256 before staging and again before replacement. Manifest and binary retrieval attempt HTTPS acceleration sources with GitHub fallback, strict redirect scope, public-IP dialing, response bounds and independent timeouts. The owner can optionally configure a static HTTPS prefix with the release directory layout. Owner-only install, status and cancel routes drive checking, download byte progress, verification and restart in the modal. The helper retains the active profile and console port, holds the update lock and rolls back on failed readiness. Install and profile migration coordinate with the active-recording guard.
- **Allowlisted Redacted Local Diagnostics & Feedback**: Structured feedback form + up to 3 client-compressed screenshots (max 1400px JPEG, previewed separately with warning against exposing QR codes). Diagnostic bundle emits **allowlisted structured fields at the source** (version/build, view, viewport/theme/locale, active children/stream-gen/queue-drop/cooldown/disk-reserve/finalization counters, sanitized log tail)—strictly excluding raw headers, cookies, signed query strings, QR payloads, FFmpeg argv, and user home paths. Collapsible exact payload preview before saving locally; prefilled GitHub issue links never leak local diagnostic blobs.

---

## 6. Independent Smart Segmentation & Frozen Schema Design (100% Original)

### 6.1 Frozen M1 Data Contract (`store/annotations/<uid>.json`)
Frozen in M1 so M2/M3 add extractors with zero schema migration or user-data loss:
- **`MediaRef`**: `{ kind: "bilibili", uid, bvid, cid }` OR `{ kind: "local_recording", recording_id, fragment_id, media_revision }`.
- **`AnalysisRun`** (immutable record stored in `cache/signals/<uid>/<key>.json`): `{ run_id, media_ref, source_fingerprint, analyzer_version, preset_name, params, phase, completed_windows[], missing_inputs[], raw_observations: { silences[], freezes[], comments[], danmaku_bins_15s[] }, candidates[] }`.
- **`Candidate`**: `{ candidate_id, start_ms, end_ms, track: "chapter" | "overlay", kind: "song" | "talk" | "idle" | "highlight", title, source: "comment_timestamp" | "auto_detected", confidence, evidence[] }` (integer millisecond half-open `[start_ms, end_ms)` intervals).
- **`AnnotationSet`** (durable user-owned record in `store/annotations/<uid>.json`): `{ schema_version: 1, media_ref, revision, chapters[], overlays[], rejected_candidate_ids[], deleted_ranges[], undo_stack[] }`.
- **Atomic `Apply(runID, baseRevision, decisions)`**: Rejects stale `baseRevision` with `409 Conflict` (surfacing UI conflict resolution), persists explicit rejection/deletion decisions so re-runs never resurrect deleted segments or clobber manual `M` edits, and records an undo snapshot across Apply.

### 6.2 Four Modular Signal Extractors & Performance Architecture
1. **Signal A — Audio Silence (`ffmpeg silencedetect`)** `[M1 real runnable extractor]`: Targets finalized local file first, otherwise **DASH audio-only track** (30–50× less bandwidth than video, decodes 50–150× real-time). Emits raw silence observations + FFmpeg `-progress pipe:1` (`0–100%`).
2. **Signal B — Visual Freeze (`ffmpeg freezedetect`)** `[M3]`: Targets **lowest-resolution AVC track (`qn=16` 360P / `qn=32` 480P)** with **`-skip_frame nokey`** before `-i` and **`-threads 2`** (I-frame-only decoding cuts CPU 50–100× and bandwidth ~10×). Treated as weak evidence alone (never skips quiet vocals over static avatar without audio silence corroboration).
3. **Signal C — Bilibili Comment Timestamps** `[M3]`: Queries WBI-signed `GET /x/v2/reply/wbi/main?oid=<aid>&type=1&mode=3` (top/pinned + replies), binds `P<n>` prefixes strictly to verified `cid` and part duration, clusters timestamps within ±5s, tags provenance `comment_timestamp`.
4. **Signal D — VOD Danmaku-Density High-Energy Curve** `[M3]`: Streams `dm/web/seg.so` (or raw-deflate XML fallback) into online 15-second bins (8h = only 1,920 bins), explicitly distinguishing missing chat from observed zero density; outputs sparkline overlay + `track: "overlay"` highlight candidates.

**Presets (100% Original Ergonomic Defaults, Instant Re-Fusion From Cached Raw Signals)**:
- **Loose**: Silence `-45 dB / 8.0s`, Freeze `0.003 / 15.0s`
- **Standard** *(Default)*: Silence `-38 dB / 4.0s`, Freeze `0.005 / 8.0s`
- **Strict**: Silence `-32 dB / 2.0s`, Freeze `0.008 / 4.0s`
- **Custom**: User-tuned numeric thresholds.

**Global Resource Budget & Checkpointing**: Global cap of **1–2 concurrent background analysis jobs** (strictly yielding priority to active live recorders), bounded CPU threads/scratch disk, and seekable window checkpointing with overlap deduplication so interrupted 4h–8h jobs resume without redoing finished windows. Auto-skip consumes ONLY accepted `idle` intervals.

---

## 7. External Platform Protocol, Media & Browser Guardrails

### 7.1 Bilibili HTTP, WBI, Rate-Limits & Caching
1. **Headers & Fingerprints**: Consistent desktop Chromium UA; domain-matched `Referer`; `Origin` on live POST/WS; single authoritative `buvid3`/`buvid4`/`b_nut` fetched once via `/x/frontend/finger/spi` (**bypassing `buvid3` injection to prevent recursion**) and persisted in `credentials.json`.
2. **WBI Signing (Go-Safe Encoding & Rotation)**:
   - Fetch `wbi_img.{img_url, sub_url}` from `/x/web-interface/nav`, permute `img_key+sub_key` with the 64-entry standard table (`[46,47,18,2,53,8,23,32,15,50,10,31,58,3,45,35,27,43,5,49,33,9,42,19,29,28,14,39,12,38,41,13,37,48,7,16,24,55,40,61,26,17,0,1,60,51,30,4,22,25,54,21,56,59,6,63,57,62,11,36,20,34,44,52]`) truncated to 32 chars.
   - **Go `%20` Trap**: Strip `[!'()*]` from param values, sort keys lexicographically, URL-encode with **`%20` for spaces** (NEVER Go's default `url.Values.Encode()` `+`!), append `wts`, compute lowercase hex `md5(query + mixin_key)` as `w_rid`.
   - **Key TTL & Singleflight**: Cache WBI key with **6-hour TTL**, coalesce refreshes via `singleflight`, and perform **one-shot key refresh + retry on `code=-352`** (when outside 412 cooldown).
3. **Dual-Bucket 412 Cooldowns & Breaker Generations**:
   - Maintain separate `main` (`api.bilibili.com`) and `live` (`api.live.bilibili.com`) cooldown breakers with monotonic **breaker generations** (so a late `code=0` from an older in-flight request can NEVER clear a newer `412`!).
   - Trigger exponential backoff (`120s -> 240s -> ... -> 1800s`, honoring `Retry-After`) on **BOTH HTTP `412` and JSON `code == -412`**. Fast-fail non-playback metadata during cooldown; never retry ambiguous chat POSTs.
   - **Separate Cooldown Expiry vs. Media URL Validity**: Allow scoped anonymous fallback ONLY on playback streams; tag degraded DASH results (`degraded: true`), key caches by `(account_gen, entitlement, resource, qn)`, and set degraded cache TTL to `min(url_expiry, max(short_floor, remaining_cooldown))`.
4. **Rate Shaping & Crawl Discipline**: Wait-and-recheck token bucket (~6 QPS, burst 12, exempting media streams); 3s metadata dedup; bounded concurrency (`<=6` followings/batch live, `<=4` favorites/avatars, `<=8` archive detail) + 400ms pauses; per-page disk checkpoints; preserve prior valid cache on partial failure; never use `>50%` live-count drop heuristics (cap live list disk cache <=1h).
5. **Key Endpoint Quirks**:
   - Followings: derive pages from page 1's `data.total` (no 60-page cap), deduplicate across pages.
   - Series vs Season: `/x/polymer/web-space/seasons_series_list` (hyphenated **`web-space`**!); dispatch `series_id` -> `/x/series/archives`, `season_id` -> `/x/polymer/web-space/seasons_archives_list`.
   - Favorites: missing `cid` -> **lazy on-playback hydration**; skip non-video entries lacking `bvid`.
   - Batch live status: `Room/get_status_info_by_uids` up to 150 UIDs/batch; keep cached `uname`/`face` if upstream blanks them.
   - QR Login: extract BOTH `SESSDATA` and `bili_jct`; immediately increment `account_gen` and invalidate cached self-UID (never cache `uid=0` on transient `/nav` failures).
   - Dynamics: omit `features=itemOpusStyle`; extract `ADDITIONAL_TYPE_RESERVE`; upgrade `http://i*.hdslb.com` to `https://`.

### 7.2 `PlaybackPlan`, HLS Rewriter, Range Relay & FLV Binary Normalizer
6. **Explicit `PlaybackPlan` & Browser Matrix**:
   - Every VOD/live/local playback returns a `PlaybackPlan` `{ plan_id, generation, container, transport, video_codec, audio_codec, init_range, index_range, seek_model, media_handle, fallbacks[] }`, checking video & audio codecs independently (preferring AVC `codecid=7` / `codec_name="avc"` + compatible AAC).
   - **VOD**: MSE available -> DASH MPD (`fnval=16`, startup ABR ladder of all AVC tracks `<= target_qn` + compatible highest-bitrate audio, root-relative `<BaseURL>`, async 2-byte edge warm `Range: bytes=0-1`); MSE unavailable (iOS Safari / WKWebView) -> progressive MP4 `durl` (`fnval=1`).
   - **Live**: Safari/WebKit -> native `http_hls` via brokered `.m3u8` first; Chrome/Firefox/Edge -> WS-FLV (`/api/v1/proxy/ws/live/{handle}`) with `mpegts.js`, falling back to `http_hls` via `hls.js` + brokered `.m3u8` (or FFmpeg HLS->FLV remux when needed).
7. **HLS `.m3u8` / `#EXT-X-MAP` Rewriter (`GET /api/v1/proxy/hls/{handle}`)**:
   - Fetches upstream playlist using policy `Referer` (`https://live.bilibili.com/<room_id>`), resolves every non-comment URI and attribute URI (`#EXT-X-MAP:URI="..."`, `#EXT-X-KEY:URI="..."`, `#EXT-X-MEDIA:URI="..."`) against the playlist base URL, validates every rewritten destination against the outbound policy, mints scoped handles, and emits root-relative `/api/v1/proxy/hls/{sub}` or `/api/v1/proxy/media/{seg}` URLs with `Content-Type: application/vnd.apple.mpegurl` and `Cache-Control: no-store`.
8. **Range Relay Representation Identity & Recovery**:
   - Distinguish immutable remote representations, finalized local files, growing files, live streams, and seekable local FLV segments.
   - Forward `Range` + `If-Range`, request `Accept-Encoding: identity`, validate returned range/length, preserve legitimate `200`, emit exact `206` or `416` (`Content-Range: bytes */<N>`), handle `HEAD`, open-ended/suffix ranges, and derive MIME from resolved representation metadata (never blindly forcing FLV/binary to `video/mp4`).
   - Stream via single `io.Reader.Read(buf)` chunks (32–64 KB) + immediate `http.Flusher.Flush()` (never blocking `io.ReadFull`); use shared `http.Transport` draining completed bodies cleanly.
   - Resume mid-response ONLY with proof of identical representation identity and exact next byte; otherwise terminate cleanly so the player reopens at media time.
9. **Multi-View 1–9 Transport Matrix**:
   - *Plain H1 (Loopback/LAN)*: WS-FLV binary frames per active FLV tile (requiring `HTTP/1.1 101 Switching Protocols` on the H1 Upgrade path—Firefox strictly rejects `HTTP/1.0`!), **one shared `/api/v1/ws/events` socket per tab**, and bounded staggered HLS fragment requests where HLS-only rooms are active.
   - *Trusted-TLS H2 / Reverse Proxy*: Supports H2 multiplexing for HLS fragments and RFC 8441 / H1 WS Upgrade. Enforce 10–15s `SetWriteDeadline` on WS media writes so frozen/slow tabs never leak upstream sockets.
10. **Live FLV Binary Wire Protocol & Shared A/V Epoch Normalizer**:
    - Parse 9-byte FLV header (honoring `DataOffset >= 9`) + `PreviousTagSize0` + incremental `[11-byte tag header + DataSize + 4-byte PreviousTagSize]` state machine across arbitrary TCP read boundaries (never assuming 1 read == 1 tag).
    - **Split 24+8-Bit Timestamp Encoding**:
      - Read: `ts = (uint32(hdr[7])<<24) | (uint32(hdr[4])<<16) | (uint32(hdr[5])<<8) | uint32(hdr[6])`
      - Write: `hdr[4] = byte(ts>>16); hdr[5] = byte(ts>>8); hdr[6] = byte(ts); hdr[7] = byte(ts>>24)`
    - **Exact Sequence Header Predicates**:
      - **AVC Sequence Header**: `tagType == 9 && len(payload) >= 2 && (payload[0]&0x0F) == 7 && payload[1] == 0` (e.g., `0x17 0x00`; preserve signed 24-bit AVC `CompositionTime` bytes `2..4` for B-frames!).
      - **AAC Sequence Header**: `tagType == 8 && len(payload) >= 2 && (payload[0]>>4) == 10 && payload[1] == 0`.
      - **ScriptData**: `tagType == 18` -> preserve at timestamp `0`.
    - **Shared A/V Epoch Policy**: Establish a single shared epoch from the first media frame (preserving natural A/V lip-sync offset unless initial cross-track divergence exceeds `5,000 ms`, in which case rebase the divergent track once); handle 32-bit rollover, intra-track discontinuities `>5,000 ms` smoothly across the shared epoch, and codec-change resets. On malformed framing or oversized tags (`>8 MB`), emit a typed format error / start a fresh stream generation—NEVER silently switch back to raw un-normalized timestamps mid-stream!

### 7.3 Live Danmaku WebSocket, VOD Danmaku & External Providers
11. **Live Danmaku WS**: WBI `getDanmuInfo` -> `wss://<host>:<port>/sub` with `Origin: https://live.bilibili.com`, UA, Cookie. 16-byte big-endian frame (`uint32 totalLen`, `uint16 headerLen(16)`, `uint16 protoVer(0/1/2/3)`, **`uint32 op` (4 bytes!)**, `uint32 seq(1)`). Auth `op=7` (`proto_ver: 2` zlib; handle `ver=3` brotli gracefully; guest `uid=0` + `buvid3` without `SESSDATA`, authenticated real `mid` with `SESSDATA`). Heartbeat `op=2` every 25–30s; reply ping/pong. Bound compressed/decompressed bytes, nesting depth, frame lengths, event counts, and per-subscriber queues (preventing zip-bomb / slow-consumer stalls). Preserve platform IDs as lossless strings; deduplicate paid events by stable ID (`id`/`tid`).
    - `DANMU_MSG`: `info[0]` style (`info[0][13]` emoticon validated `https://*.hdslb.com/`), `info[1]` text, `info[2]` `[uid, uname, is_admin]`, `info[3]` **fan medal** (NOT style!), `info[7]` guard level; permissive numeric parsing; isolate per-event errors inside `op=5` batches.
    - V2 Protobuf (`data.pb` base64): `SEND_GIFT_V2` (`1=uid, 2=uname, 3=face [15.2.2], 5=guard, 10={2=name,3=cnt,7=coin,8=type,9=tid,10=ts}`), `INTERACT_WORD_V2` (`1=uid, 2=uname, 5=action[1=enter,2=follow], 7=ts, 22.2.2=face`), `ONLINE_RANK_V3`.
    - Supplementary live APIs: `SuperChat/getMessageList` (`ts >= live_start_time - 120`, dedup `id`, ignore `_JPN`); `guardTab/topList` stop on empty `data.list` or `len(unique) >= info.num` (server clamps page size to 25); `msg/send` requires `SESSDATA`+`bili_jct` (`-111`), 30 chars, emoticons `dm_type=1` + `emoticonOptions`.
12. **VOD Danmaku & XML Safety**: `comment.bilibili.com/<cid>.xml` sends raw deflate (`compress/flate`; support gzip/zlib/raw/plain with bounded decompression limits) capped at ~9,600 entries (use `stat.danmaku` for counts; `dm/web/seg.so` for full timelines). Strip XML 1.0 illegal control bytes (`\x00-\x08`, `\x0b`, `\x0c`, `\x0e-\x1f`) and escape entities; recover crash-truncated sidecars by streaming/slicing through the last complete `</d>` and appending `</i>`.
13. **Isolated External Providers (Dedicated Clients, Budgets & Deadlines)**:
    - **Direct-First Transport**: Probe direct dial first (short ~3s dial timeout) and cache working mode (direct vs OS proxy) for 2–5 minutes; fall back to OS proxy ONLY on dial/transport errors (never HTTP `4xx`/`412`), with bundled root CA fallback.
    - **LRCLIB (`https://lrclib.net/api/search`, 6s timeout, 24h pos / 1h neg cache)**: Direct connection bypassing stale OS proxy; strip trailing `(YYYY.MM.DD)` & decorative brackets; Pass 1 `track_name` + `artist_name` (omit empty artist); run Pass 2 `track_name`-only strictly after a valid zero-match (never on timeout/5xx).
    - **`vtb.cat` (10s timeout, dedicated worker budget)**: Viewer archive scoped to signed-in viewer; broadcast calendar scoped to selected streamer; interpret `start_at` in named local zone without double-shifting UTC; never compute duration from corrupt `end_at - start_at`; scan >=5 pages on per-streamer filter and report scan coverage; hydrate avatars via `live_user/v1/Master/info` (`<=4` concurrency, disk-cache hits only).
    - **Weibo (10s timeout)**: Numeric UIDs only; domain-isolated jars (`weibo.com` vs `m.weibo.cn`); verify response JSON shape & actual post body (never cache a `200` HTML login redirect as an empty feed); proxy `*.sinaimg.cn` with `Referer: https://weibo.com/`.
    - **`api.vtbs.moe/v1/info` (30s background timeout, 12h stale-while-revalidate disk cache)**: Parse into lean `mid -> {uname, face, follower}` map; never trust its live-status flags.

---

## 8. Ergonomic Original UI & Mandatory UX Acceptance Criteria

### 8.1 Original Broadcast-Console Visual & Layout Principles
1. **Original EchoCast Identity**: Bespoke concentric-echo / acoustic-wave SVG mark + **EchoCast · 回声电台** wordmark; high-contrast studio slate surfaces (Dark) and warm alabaster surfaces (Light); `tabular-nums` monospace for all timecodes/counters/timers; WCAG AA contrast-checked per-channel accents (`>=4.5:1` text, `>=3:1` UI).
2. **Cohesive Header**: Brand + active channel, auto-scrolling primary workspace tabs (zero page-level horizontal overflow; shows only implemented views in M1), 3-mode channel switcher, compact utility cluster (3-state rate-limit pill, account/QR trigger, theme toggle, `简/繁` switch, narrow-screen overflow). Measures effective height into `--echocast-header-h` via `ResizeObserver`.
3. **Stage + Collapsible Rail & Full-Width Workspaces**: Core playback views pair a generous main stage with a collapsible contextual right rail (complete track removal on collapse, zero dead space); Theater expands full-viewport with independently collapsible left/right rails and auto-exits on view change. Dense operational views (Multi-View, Danmaku Dashboard, Recorder, Analytics, Settings) take 100% viewport width.
4. **Top-Level Portal Layer**: Popovers, hover switchers (with hit bridges + 120–320ms close grace + touch click-toggle), emoticon pickers, rooted folder browser, local replay modal, and auth dialogs render outside overflow-clipped/CSS-contained ancestors. Non-interactive overlays (Offline/Buffering) use `pointer-events: none`.

### 8.2 Mandatory UX & Runtime Invariants
1. **Singleton `MediaController` (React 19 StrictMode Safe)**: One tab-level controller with monotonic `generationId` and explicit tile leases aborts stale loaders, removes listeners, destroys adapters, detaches `<video>`, revokes object URLs, and rejects late callbacks so rapid Radio->Live->Multi-View transitions can NEVER overlap audio.
2. **Separated Volume / Mute / Autoplay Suppression**: Store `userVolume`, `userMuted`, and `autoplaySuppressed` independently—reloading twice under browser autoplay block NEVER overwrites saved volume; invalid multi-view tile volume defaults safely to **muted** (never 100%).
3. **Idempotent Track Advancement & Non-Fighting Scrubbing**: Deduplicate native `ended` + duration-threshold advancement per item generation; scrub bar previews via RAF, commits once on release, ignores transient `timeupdate`, handles pointerup outside window.
4. **Flicker-Free Buffering & Watchdog Discipline**: ~250ms show delay, ~400ms min display, honors `prefers-reduced-motion`; multi-view reconnect/quality switch resets watchdog baseline and increments generational token.
5. **Input/Scroll Stability, Avatar Resilience & Zero Raw Stack Traces**: Background WS/status updates never overwrite active inputs or reset scroll; failed avatars retry once with cache-busting before falling back to centered initial monogram; all errors map to localized actionable user copy.

---

## 9. Architecture Review Resolution Table (Dual-XHigh Audit Sign-Off)

Every P0 blocker from both independent XHigh reviews (**Gemini 4 Neon XHigh**: 7 P0s; **GPT-6.2-Astra XHigh**: 12 P0s) and all high-impact P1 findings are explicitly resolved in this specification:

| Review Finding ID | Core Issue Identified | Where Resolved in `docs/SPEC.md` |
| :--- | :--- | :--- |
| **Neon P0-1** / **Astra P0-1** | LAN (`0.0.0.0`) authorization boundary, localhost CSRF/DNS-rebinding, Host-header injection in MPD, `account_gen` revocation | **§2.1–§2.2** (Role-by-Route Capability Matrix, loopback Host/Origin/CSRF checks, LAN pairing secret + `HttpOnly` cookie + TLS option, strict Loopback-Only owner gate, `account_gen` invalidation, root-relative MPD/HLS URLs) |
| **Neon P0-1** / **Astra P0-2** | Shared filesystem boundary, symlink/junction escape, untrusted `{{ title }}` template traversal, FFmpeg executable trust | **§2.4** (Owner-granted roots with `list`/`read-media`/`create-output`, Go 1.26 `os.Root` traversal-resistant operations, `<DataDir>` excluded, template component sanitization + Windows reserved names + exclusive claim/staging, owner-only FFmpeg config + fixed argv) |
| **Neon P0-1** / **Astra P0-3** | Open-proxy suffix bypass, redirect SSRF, nested HLS URIs, ambient cookie leakage, FFmpeg outbound escape | **§2.3** (Server-issued scoped opaque media handles, dot-boundary allowlist + per-hop `CheckRedirect` + validated-IP `DialContext`, bidirectional cookie stripping, full HLS URI rewriting, FFmpeg brokered inputs + `-protocol_whitelist`, Webhook private-IP guard) |
| **Neon P0-2** / **Astra P0-10** | FLV AVC sequence header bug (`payload[0]==0` wrong), split 24+8-bit timestamp format, shared A/V epoch, B-frame CTS, oversized tag handling | **§7.2 #10** (Exact `(payload[0]&0x0F)==7 && payload[1]==0`, split `hdr[7]<<24 \| hdr[4..6]` read/write, `tagType==18`, incremental cross-chunk parser, shared A/V epoch, signed CTS preservation, typed error / fresh generation on malformed/`>8 MB` tags) |
| **Neon P0-3** / **Astra P0-8** | Missing HLS `.m3u8`/`#EXT-X-MAP` rewriter; container/codec/transport/seekability conflation; iOS Safari non-MSE VOD failure | **§7.2 #6–#7** (Explicit `PlaybackPlan` decoupling container/codec/transport/seekability + independent A/V codec checks, `/api/v1/proxy/hls/{handle}` full URI rewriter, browser matrix with iOS Safari progressive `durl` VOD fallback & native HLS live path) |
| **Neon P0-4** / **Astra P0-6** | Raw HTTP Range seeking fails on recorded `.flv`; missing XML sidecar rotation on auto-split; recording durability beyond pre-start disk check | **§5.8** (Serialized per-room capture state machine, monotonic `recording_id`/`fragment_id`, per-volume disk reserve + low watermark, `.part` -> indexed fragment manifest, split-synchronized XML sidecar rotation, server-side FLV keyframe index `?start=<sec>` replay + Safari remux fallback) |
| **Neon P0-5** | Milestone 1 over-scoping (~95% of v0.1+v0.2 in one Sol turn) | **§4** (Clean 3-Milestone Zero-Omission Plan: M1 Core Foundation + Primary Workbench, M2 Operational Suites Parity, M3 Full 4-Signal Smart Segmentation + Packaging/Tray/CI + Playwright E2E; zero features dropped, zero dead placeholders) |
| **Neon P0-6** / **Astra P0-4** | User playlists/annotations in disposable `cache/`; CGo cross-compile breakage; missing per-data-dir lock, revisioned transactions & `go:embed` decoupling | **§1.3–§1.4** (Mandatory `CGO_ENABLED=0` pure Go, `web/embed.go` `fs.FS` decoupling + strict route precedence, 4-domain `<DataDir>` separating durable `store/` from disposable `cache/`, OS per-data-dir `.lock`, `instance.json`, `0600` creation-time creds, revision-checked atomic writes + Windows retry + `schema_version`/`.bak` recovery) |
| **Neon P0-7** / **Astra P0-5** | Unspecified auto-exit semantics, unauthenticated `--stop`, `ffmpeg` stdin `q\n` vs `CommandContext` SIGKILL, stderr pipe deadlock, orphan reaping | **§3.1–§3.2** (Single `internal/ffmpeg` supervisor with concurrent stderr draining, `RunInteractiveRecorder` two-phase `q\n` vs `RunCancellable` `-nostdin` + Unix `Setpgid` / Windows JobObject, `/api/v1/ws/events` presence lease auto-exit state machine, `instance.json` token-authenticated `--stop`, ordered shutdown reaping all children before releasing `.lock`) |
| **Astra P0-7** | 1–9 Multi-View transport contract & HTTP/1.1 6-connection vs H2/WS semantics | **§5.6 & §7.2 #9** (Explicit H1 vs H2 transport matrix, WS-FLV + single multiplexed `/api/v1/ws/events` per tab + staggered native HLS, minimized-tile teardown, `>=4`-tile low-bandwidth default, `mpegts.js` buffer eviction, 10–15s WS `SetWriteDeadline`) |
| **Astra P0-9** | Range relay representation identity, `200`/`206`/`416` semantics, MIME derivation, mid-stream drop recovery | **§7.2 #8** (5 resource classes, `Range`+`If-Range`+identity encoding, exact `200`/`206`/`416`+`HEAD`, resource-derived MIME, resume only with identical representation + exact byte proof else clean termination) |
| **Astra P0-11** | Segmentation schema must freeze before M1 writes annotations | **§6.1** (Frozen M1 `MediaRef`, immutable `AnalysisRun`, half-open ms `Candidate` with `chapter`/`overlay` tracks, revisioned `AnnotationSet`, atomic `Apply(runID, baseRevision, decisions)` with rejection/deletion persistence and undo across Apply) |
| **Astra P0-12** | Weak smoke test (zero decoded/proxied media, fixed port/`/tmp` conflict, vacuous orphan check) | **§4 Exit Gates & `sol_prompt_m1.txt` §5** (Workspace-local scratch dir, ephemeral port `--port 0` + `instance.json` binding, behavioral media/FLV/HLS/Range/security/storage/FFmpeg-silencedetect/active-child-shutdown harness + domain evidence table) |
| **Neon P1-1–P1-6** / **Astra P1-1–P1-11** | Multiplexed WS, leading-stream Two-Stream Sync, 360P keyframe-only `freezedetect` + audio-only `silencedetect`, Go WBI `%20`/6h TTL, lazy favorites `cid`, breaker generations, `ScheduleRevision`, React 19 `MediaController`, M1 vs M3 updater split, allowlisted diagnostics | Integrated across **§1.3, §1.5, §5.2, §5.3, §5.5, §5.6, §5.9, §6.2, §7.1–§7.3, §8.2** |
