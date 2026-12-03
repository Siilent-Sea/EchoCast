# EchoCast 1.0 · 回声电台

- 全天录播电台、节目表、歌单、直播弹幕、九画面监看、动态与观看档案统一在本地工作台。
- 新增四信号片段分析、即时预设切换与可撤销的候选审核，支持智能跳过静音。
- 录制可在关闭浏览器后继续，支持分段、本地关键帧重播及片段和封面导出。
- 支持一键安装 FFmpeg / FFprobe（默认走国内高速源 `npmmirror`，免重启即时启用）。
- 支持 B 站扫码登录自动续期保活，凭据以 `0600` 权限安全保存于本机。
- 桌面构建提供 macOS `.dmg`（`EchoCast.app` + 原生托盘）、Windows `.exe`/`.zip`、Linux `.tar.gz` 及 Ed25519 签名自动更新。

## 下载渠道

- **GitHub Releases**：本页下方附件（含 `SHA256SUMS` 与签名清单 `version.json`）
- **夸克网盘（国内分流）**：https://pan.quark.cn/s/d86213d40b77 （提取码：`PywF`）
- **百度网盘（国内分流）**：https://pan.baidu.com/s/1cerLMQ8noQqq2ZbRM7L44g （提取码：`f7ce`）

## 首次使用提示

- **macOS（无苹果付费开发者签名）**：首次打开 `EchoCast.app` 若提示「无法验证开发者」或「已损坏」，将应用拖入「应用程序」后在终端运行一次 `xattr -cr /Applications/EchoCast.app`，或在「系统设置 → 隐私与安全性」点击「仍要打开」。
- **Windows**：若 SmartScreen 弹出未知发布者提示，点击「更多信息 → 仍要运行」即可。
- **校验文件**：所有安装包均附带 `SHA256SUMS` 与签名清单 `version.json`。
