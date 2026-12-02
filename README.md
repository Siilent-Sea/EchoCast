# EchoCast · 回声电台

EchoCast 是本地优先的 B 站录播电台和直播工作台。添加自己的创作者后，录播电台按固定时间轴播放，节目单可预览未来 24 小时、72 小时或完整轮播周期。直播间、弹幕和录播共用浏览器标签页内的播放器控制。应用初次运行时没有频道、账号或节目目录。

## 构建与运行

需要 Go 1.26+、Node.js 26 和 pnpm 10。发行二进制内嵌 React 19、TypeScript 和 Tailwind 工作台。FFmpeg 与 FFprobe 在运行时独立检测，静音分析使用 FFmpeg。B 站录播、直播和弹幕通过网络访问平台。

在仓库根目录执行以下命令。Go 服务和网页需要使用同一个构建时间。

```sh
export ECHOCAST_BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
(cd web && pnpm install --frozen-lockfile && pnpm exec tsc --noEmit && pnpm run build)
mkdir -p dist
CGO_ENABLED=0 go build \
  -ldflags "-X echocast/internal/buildinfo.Version=0.1.0 -X echocast/internal/buildinfo.BuildTime=$ECHOCAST_BUILD_TIME" \
  -o dist/echocast ./cmd/echocast
./dist/echocast
```

默认在 `127.0.0.1:17321` 打开系统浏览器。端口被占用时，最多向后查找 20 个端口。可用 `--port 0` 由系统分配端口。实例启动后会输出 URL 并写入当前资料目录的 `instance.json`。

| 参数 | 用途 |
| --- | --- |
| `--data-dir 路径` | 指定资料目录，也可设置 `ECHOCAST_DATA_DIR` |
| `--host 127.0.0.1` 或 `::1` | 仅允许本机访问 |
| `--host 0.0.0.0` 或 `::` | 开启局域网访问，终端显示配对密钥并在找到局域网 IPv4 地址时显示 URL 和二维码 |
| `--port 端口` | 指定起始端口，`0` 为自动分配 |
| `--no-browser` | 启动时跳过浏览器 |
| `--no-auto-exit` | 即使浏览器没有连接也继续运行，局域网模式自动使用此行为 |
| `--stop` | 使用同一资料目录的实例身份和控制令牌结束服务 |
| `--allowed-hosts 主机名列表` | 增加局域网访问所用的 Host，逗号分隔 |
| `--lan-token 密钥` | 指定局域网配对密钥，默认随机生成 |
| `--lan-allow-control` | 允许已配对成员修改频道、标注和发送弹幕 |
| `--lan-no-auth` | 明确允许免配对访问，终端及界面都会显示状态 |
| `--tls-cert PEM --tls-key PEM` | 使用指定证书提供 HTTPS |
| `--trusted-proxy` | 由反向代理提供 HTTPS，代理须保留公网 Host 并明确列入 `--allowed-hosts`，转发 WebSocket Upgrade |

从另一个终端停止实例时，使用启动时相同的 `--data-dir`。本机默认在首次连接前等待 60 秒，并在最后一个浏览器标签断开后等待 15 秒。局域网用户默认可以观看，账号登录、资料目录授权、媒体工具路径和服务退出由本机所有者管理。

## 使用入口

- 添加创作者时可输入 UID、直播房间号、空间链接或直播链接。扫码登录后可以搜索和批量导入关注。频道设置可选择空间投稿、系列或合集，设置别名和颜色。
- 录播可按直播时钟播放，也可从节目单、目录或章节手动跳转。剧场模式提供可折叠的章节和待播栏。录播标注支持 `M` 键添加标记、拆分与合并、静音候选确认、撤销、跳过已接受的静音，以及仅播放已标注的歌曲。
- 直播可按浏览器选择 WS-FLV 或 HLS，带独立弹幕、表情和快捷短语。重复发送由当前标签管理，后台强制最短一秒间隔。
- 设置中可授权具体的本地媒体文件夹，浏览并分析其中的音频或视频。关于页显示实际轮播周期、工具能力、构建时间、发布检查和本地诊断。

## 存储与媒体边界

默认资料目录为 macOS 的 `~/Library/Application Support/EchoCast`、Windows 的 `%LOCALAPPDATA%\EchoCast`、Linux 的 `$XDG_DATA_HOME/echocast`（默认 `~/.local/share/echocast`）。

| 位置 | 内容 |
| --- | --- |
| `.lock` / `instance.json` | 资料目录排他锁、当前实例身份和控制凭据 |
| `config.json` / `credentials.json` | 版本化配置、账号代数与 B 站设备凭据 |
| `store/annotations/` / `store/recordings_index.json` | 持久化章节、已应用决定和本地媒体身份 |
| `cache/` | 可重建的节目、抓取进度、头像色板与分析观测 |
| `logs/` / `feedback/` | 轮转日志以及经所有者预览确认的本地报告 |

Go 服务负责 `/api/v1/`、媒体中转与 WebSocket。媒体地址由服务端解析为临时句柄。浏览器访问经过同源代理的清单和媒体，FFmpeg 通过本地媒体描述符或受限的循环地址读取输入。分析任务由服务管理，切换页面后仍能运行，标注通过版本检查和原子写入保留。有关阶段范围和协议字段，见 [SPEC.md](./docs/SPEC.md)。

## 验证

在仓库根目录运行。以下示例为构建缓存和测试临时文件指定工作区目录。需要本机的 FFmpeg、FFprobe 和 Python 3。

```sh
mkdir -p .smoke-build/{tmp,gocache,gomod,pnpm,xdg}
export TMPDIR="$PWD/.smoke-build/tmp" GOTMPDIR="$PWD/.smoke-build/tmp"
export GOCACHE="$PWD/.smoke-build/gocache" GOMODCACHE="$PWD/.smoke-build/gomod"
export XDG_CACHE_HOME="$PWD/.smoke-build/xdg" npm_config_store_dir="$PWD/.smoke-build/pnpm"
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
python3 scripts/smoke_m1.py
```

Go 单元测试可在缺少嵌入式网页时使用 `go test ./internal/...`。冒烟检查使用临时端口与合成音视频，并在退出时清理测试资料目录。

MIT 许可见 [LICENSE](./LICENSE)。
