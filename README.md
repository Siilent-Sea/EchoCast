# EchoCast 1.0 · 回声电台

EchoCast 是本地优先的 B 站录播电台与直播工作台。提供歌单、九画面监看、弹幕台、持久在线录制、媒体导出、动态和观看档案。四信号分析会把建议送入可撤销的审核流程。添加自己的创作者后，录播电台按固定时间轴播放，节目单可预览未来 24 小时、72 小时或完整轮播周期。直播间、弹幕和录播共用浏览器标签页内的播放器控制。应用初次运行时没有频道、账号或节目目录。

## 下载安装（v1.0.0）

提供 macOS（Apple Silicon / Intel `.dmg`）、Windows（`.exe` / `.zip`）与 Linux（`.tar.gz`）预编译安装包，均附带 `SHA256SUMS` 校验：

- **GitHub Releases**：[v1.0.0 发布页](https://github.com/Siilent-Sea/EchoCast/releases/tag/v1.0.0)
- **夸克网盘（国内分流）**：https://pan.quark.cn/s/d86213d40b77 （提取码：`PywF`）
- **百度网盘（国内分流）**：https://pan.baidu.com/s/1cerLMQ8noQqq2ZbRM7L44g （提取码：`f7ce`）

> macOS 安装包未购买苹果付费开发者签名，首次打开若提示「无法验证开发者」或「已损坏」，将 `EchoCast.app` 拖入「应用程序」后在终端运行一次 `xattr -cr /Applications/EchoCast.app`，或在「系统设置 → 隐私与安全性」点击「仍要打开」。

## 构建与运行

需要 Go 1.26+、Node.js 26 和 pnpm 10。发行二进制内嵌 React 19、TypeScript 和 Tailwind 工作台。FFmpeg 与 FFprobe 在运行时独立检测。录制、封面和片段导出需要 FFmpeg，片段发布前使用 FFprobe 校验音视频轨道。B 站录播、直播和弹幕通过网络访问平台。

在 **设置 → 媒体工具** 点击 **一键安装 FFmpeg / FFprobe**。默认走国内高速源 npmmirror，可切换 npm 官方源。智能分析和导出面板也提供同一入口。安装按需下载到资料目录的 `bin/`，两款工具通过校验后即时启用。高速网络下目标约 3 秒，实际耗时取决于下载源、带宽与平台。工具查找先验证自定义路径，其次使用已安装的工具，再查找系统 `PATH`。

在 **设置 → B 站账号** 查看扫码登录状态。启用自动保活后，EchoCast 会在启动后及每 12 小时检查登录是否需要续期，自动保存新凭据。也可在账号弹窗点击 **立即检查保活**。旧会话缺少续期凭据或 B 站判定会话已过期时，请重新扫码。

在仓库根目录执行以下命令。Go 服务和网页需要使用同一个构建时间。

```sh
export ECHOCAST_BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
(cd web && pnpm install --frozen-lockfile && pnpm exec tsc --noEmit && pnpm run build)
mkdir -p dist
CGO_ENABLED=0 go build \
  -ldflags "-X echocast/internal/buildinfo.Version=1.0.0 -X echocast/internal/buildinfo.BuildTime=$ECHOCAST_BUILD_TIME" \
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
| `--bookmark "echocast://open?view=recorder"` | 打开指定工作台的本机书签 |
| `--no-browser` | 启动时跳过浏览器 |
| `--no-auto-exit` | 即使浏览器没有连接也继续运行，局域网模式自动使用此行为 |
| `--stop` | 使用同一资料目录的实例身份和控制令牌结束服务 |
| `--allowed-hosts 主机名列表` | 增加局域网访问所用的 Host，逗号分隔 |
| `--lan-token 密钥` | 指定局域网配对密钥，默认随机生成 |
| `--lan-allow-control` | 允许已配对成员修改频道、歌单与标注、发送弹幕，以及控制已配置的录制 |
| `--lan-no-auth` | 明确允许免配对访问，终端及界面都会显示状态 |
| `--tls-cert PEM --tls-key PEM` | 使用指定证书提供 HTTPS |
| `--trusted-proxy` | 由反向代理提供 HTTPS，代理须保留公网 Host 并明确列入 `--allowed-hosts`，转发 WebSocket Upgrade |

从另一个终端停止实例时，使用启动时相同的 `--data-dir`。本机默认在首次连接前等待 60 秒，并在最后一个浏览器标签断开后等待 15 秒。局域网用户默认可以观看，账号登录、资料目录授权、媒体工具路径和服务退出由本机所有者管理。

## 使用入口

- 添加创作者时可输入 UID、直播房间号、空间链接或直播链接。首页的「从关注列表导入」会在扫码确认后直接打开关注选择，也可以只登录。频道设置可选择空间投稿、系列或合集，设置别名和颜色。
- 录播可按直播时钟播放，也可从节目单、目录或章节手动跳转。多分 P 视频可在播放器里切集，播放器与节目单均可打开 B 站原视频。默认左右方向键每次跳转 10 秒。剧场模式提供可折叠的章节和待播栏。录播标注支持 `M` 键添加标记、拆分与合并、静音候选确认、撤销、跳过已接受的静音，以及仅播放已标注的歌曲。
- 直播可按浏览器选择 WS-FLV 或 HLS，带独立弹幕、表情和快捷短语。重复发送由当前标签管理，后台强制最短一秒间隔。
- 设置中可授权具体的本地媒体文件夹，浏览并分析其中的音频或视频。关于页显示实际轮播周期、工具能力、构建时间、发布检查和本地诊断。

## 工作台

- **歌单**可导入视频、系列、合集与收藏夹。收藏夹在播放时才解析分 P。歌单支持收藏、批量改标签或移动、按筛选播放、记忆进度，以及带 LRCLIB 时间轴的音乐模式。
- **多画面**最多放置九路直播，可重排、缩放、聚焦或独听。刷新同一标签页会恢复房间、布局和隐藏状态。隐藏画面会释放播放器资源。双流同步只在画面相关性足够时给出估计，并可调整领先流或手动微调。
- **弹幕台**提供实时弹幕、醒目留言、点歌队列、付费礼物统计和观众名册。点歌队列管理顺序与状态。
- **录制台**使用已授权的输出目录，可配自动录制、切段、空间预留、文件名模板和 Webhook。浏览器断开后录制继续。关闭服务会请求 FFmpeg 收尾，再写入清单。录制文件可按关键帧跳转，随视频显示 XML 弹幕。Safari 可使用 FFmpeg 转封装成分片 MP4。
- **四信号分析**从录播标注抽屉启动。结合音量、关键帧画面变化、分 P 评论时间戳和弹幕密度。能量曲线使用 15 秒分箱，提示缺失信号。切换预设复用已缓存的观测。审核中可接受、拒绝、拆分、合并或撤销。静帧与弹幕热度本身不会产生自动跳过区间。
- **片段与封面导出**从录播的章节和当前时间进入。片段可选择关键帧对齐或精确重编码。16:9 与 3:4 封面只在确认后写入授权目录。
- **动态与观看档案**按当前创作者显示 B 站及可选微博动态、开播日历和每日粉丝采样。个人观看档案由本机所有者使用当前 B 站账号查询，显示已扫描范围。外部查询失败会在对应页面显示状态。

首次录制或导出时，本机用户可以直接在当前面板授权输出目录。也可在设置里管理目录权限。启用 `keep_alive_for_auto_record` 时，已启用的自动录制监视可以在无浏览器标签时继续运行。

## 局域网与 Docker

启动 `./dist/echocast --host 0.0.0.0 --no-browser --no-auto-exit` 后使用终端显示的配对地址。局域网浏览器有独立权限，修改操作须显式启用 `--lan-allow-control`。使用 TLS 时可配置 `--tls-cert` 与 `--tls-key`，或由保留 Host 的反代终止 TLS。

```sh
docker compose config -q
docker compose up --build
```

容器使用 UID/GID `10001` 和独立的 `/data`、`/recordings` 卷。默认只发布到宿主 `127.0.0.1:17321`。局域网发布另设 `ECHOCAST_BIND_IP` 与 `ECHOCAST_ALLOWED_HOSTS`。配对密钥见容器日志。已挂载的录制卷仍需从容器内的本机管理接口授权 `/recordings`，输入与输出继续受根目录权限约束。容器更新由部署方替换镜像。

## 桌面包装、书签与签名更新

- macOS 的 DMG 内含 EchoCast.app、原生托盘与书签启动器。Windows ZIP 与单独下载的 EXE 均内置托盘助手。Linux tarball 使用带 `desktop` 标签的纯 Go 程序，托盘由兼容 StatusNotifierItem 的桌面会话承载。
- 设置与录制台共用托盘开关。新建 Windows 资料时默认启用托盘。托盘提供打开控制台、录制数量、打开录制目录、安全停止并退出。无托盘的系统仍可用浏览器管理。
- 本机设置可创建启动快捷方式或直连 HTTP 书签。Windows 读取当前用户桌面重定向。注册后可用 `echocast://open?view=radio` 进入指定工作台。
- 仓库的发布流程将生产公钥编入二进制，生成 `SHA256SUMS` 与 Ed25519 签名的 `version.json`。发布配置使用变量 `ECHOCAST_RELEASE_PUBLIC_KEY` 和秘密 `ECHOCAST_RELEASE_SIGNING_KEY`。两者分别是 Base64 原始公钥与签名种子或私钥。
- 更新清单和安装文件依次尝试 GitHub 加速源和官方源。每个来源独立限时，镜像只负责传输。安装始终校验 Ed25519 签名、平台、精确字节数和 SHA-256。
- 在更新弹窗点「一键更新」可查看当前来源、下载进度和校验状态。重启前可取消并重试，服务就绪后页面自动刷新。录制期间不会安装更新；验证后的替换由独立助手持锁完成，启动失败时恢复旧二进制。没有编入发布公钥的本地构建可打开官方发布页。
- 如需自建镜像，在本机「设置 → 资料目录与更新源」填写静态 HTTPS 目录。该目录应直接提供 `latest/download/version.json` 和 `download/v版本号/<文件名>`，内容沿用官方签名清单和二进制。

完成前端构建后，从同一工作区打包。macOS 目标需要相应 SDK 和 Swift 编译器。

```sh
ECHOCAST_VERSION=1.0.0 bash scripts/package_release.sh darwin arm64 dist/release
ECHOCAST_VERSION=1.0.0 bash scripts/package_release.sh windows amd64 dist/release
ECHOCAST_VERSION=1.0.0 bash scripts/package_release.sh linux amd64 dist/release
go run ./cmd/echocast-release --checksums-only dist/release
(cd dist/release && shasum -a 256 -c SHA256SUMS)
```

## Android WebView 接入

[Android 示例](packaging/android/EchoCastActivity.kt) 演示宿主应用从本机 ABI 的可执行目录启动服务，使用应用私有 `filesDir/echocast` 和 `--no-auto-exit`。WebView 仅打开 `127.0.0.1`，等待 `/api/v1/health` 返回 `200` 后加载页面。宿主应用需要提供兼容目标 ABI 的可执行文件、声明 `INTERNET` 权限，并引用 [网络安全配置](packaging/android/network_security_config.xml) 来允许环回 HTTP。Android 示例可作为宿主控件接入，浏览器移动端测试覆盖 `390×844` 视口。

## 存储与媒体边界

`--data-dir` 优先，其次是 `ECHOCAST_DATA_DIR`。macOS 默认使用 `~/Library/Application Support/EchoCast`，Linux 默认使用 `$XDG_DATA_HOME/echocast`（未设置时用 `~/.local/share/echocast`）。

Windows 优先使用 EXE 旁可写的 `data\`。首次启动时，如果程序目录可写且 `%LOCALAPPDATA%\EchoCast` 没有旧资料，就创建 `data\`。如果已有旧资料，或程序目录只读且没有可用的便携目录，则使用 `%LOCALAPPDATA%\EchoCast`。本机设置显示实际路径和选择原因。

沿用默认旧目录的 Windows 用户可在设置中点「迁移到便携目录」。入口要求程序目录可写、目标尚不存在、当前没有录制。服务停止写入后复制并验证资料，再在原地址重连。旧目录保留为备份。已有快捷方式若通过 `--data-dir` 指向旧目录，可在迁移后重新创建。

| 位置 | 内容 |
| --- | --- |
| `.lock` / `instance.json` | 资料目录排他锁、当前实例身份和控制凭据 |
| `config.json` / `credentials.json` | 版本化配置、账号代数与 B 站设备凭据 |
| `store/annotations/` / `store/recordings_index.json` | 持久化章节、已应用决定、本地媒体身份与录制分段清单 |
| `store/playlists.json` / `store/song_tags_override.json` | 可编辑歌单、收藏、自定义标签与标签覆盖 |
| `store/follower_history/` / `store/rosters.json` | 每日粉丝采样与自定义团体名录 |
| `cache/` | 可重建的节目、抓取进度、头像色板、分析原始观测与临时重播转封装 |
| `logs/` / `feedback/` | 轮转日志以及经所有者预览确认的本地报告 |

Go 服务负责 `/api/v1/`、媒体中转与 WebSocket。媒体地址由服务端解析为临时句柄。浏览器访问经过同源代理的清单和媒体，FFmpeg 通过本地媒体描述符或受限的循环地址读取输入。分析任务由服务管理，切换页面后仍能运行，标注通过版本检查和原子写入保留。有关阶段范围和协议字段，见 [SPEC.md](./docs/SPEC.md)。

## 验证

在仓库根目录运行。以下示例为构建缓存和测试临时文件指定工作区目录。需要带 H.264/AAC 支持的 FFmpeg、FFprobe 和 Python 3。Playwright 使用工作区内的浏览器缓存。

```sh
mkdir -p .smoke-build/{tmp,gocache,gomod,pnpm,xdg,browsers}
export TMPDIR="$PWD/.smoke-build/tmp" GOTMPDIR="$PWD/.smoke-build/tmp"
export GOCACHE="$PWD/.smoke-build/gocache" GOMODCACHE="$PWD/.smoke-build/gomod"
export XDG_CACHE_HOME="$PWD/.smoke-build/xdg" npm_config_store_dir="$PWD/.smoke-build/pnpm"
export PLAYWRIGHT_BROWSERS_PATH="$PWD/.smoke-build/browsers" PYTHONDONTWRITEBYTECODE=1
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
(cd web && node --test tests/m2.test.mjs)
python3 scripts/smoke_m1.py
CGO_ENABLED=0 go build -tags m2smoke -o .smoke-build/echocast ./cmd/echocast
python3 scripts/smoke_m2.py .smoke-build/echocast
python3 scripts/bench_segments.py .smoke-build/echocast
(cd web && pnpm exec playwright install chromium firefox webkit)
(cd web && ECHOCAST_E2E_BINARY=.smoke-build/echocast pnpm exec playwright test)
```

Go 单元测试可在缺少嵌入式网页时使用 `go test ./internal/...`。冒烟检查使用临时端口与合成音视频，并在退出时清理测试资料目录。M2 的 `m2smoke` 构建标签只用于接入本机合成上游，发行构建使用上节的构建命令。

验收后可删除 `.smoke-build/` 与 `.smoke-m3-e2e/`，后者会保留失败的浏览器跟踪记录。

MIT 许可见 [LICENSE](./LICENSE)。
