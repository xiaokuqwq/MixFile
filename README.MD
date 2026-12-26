# MixFile 2.0.1 (Windows Desktop · MyGo + Go)

基于 [InvertGeek/MixFile](https://github.com/InvertGeek/MixFile) Fork 改造的 Windows / macOS 桌面版加密云盘，使用纯 Go 后端与 [MyGo](https://mygo.run/) 桌面前端（零 cgo，单文件交叉编译 Windows 产物），100% 兼容 MixFile 分享码、AES-GCM 加密分片、SHA-256 防篡改、WebDAV 与 `mixfile-scripts` 自定义 JS 线路。

## 主要改造与特性

- **一等公民自定义线路与高宽容度**：
  - 自定义 HTTP 端点与自定义 JS 脚本（纯 Go `goja` 沙箱，兼容 `InvertGeek/mixfile-scripts`）默认享有与内置线路同等的 **AES-256-GCM 加密**、**SHA-256 分片防篡改**、**图像伪装头（GIF/PNG/JPEG/WebP）**、并发分片、指数退避重试、HTTP/SOCKS5 代理、宽容自签名 TLS 与多线路故障转移。
  - **高宽容链接提取**：支持 JSONPath、正则、`Location` 响应头、纯文本直链以及针对非标准 JSON/转义斜杠/HTML 的自动 URL 扫描与模板重写。
  - **一键回环测速**：加密上传 → 回读 → 去伪装头 → 解密 → SHA-256 校验端到端验证。
- **修复上游合理 Issue**：
  - `#16` 批量上传大量文件闪退：改为有界并发 worker 池 + `sync.Pool` 复用缓冲，峰值堆内存平稳。
  - `#58` 多文件夹批量移动仅生效一个：实现原子级多文件 + 多目录 `BatchMove`。
  - `#61` MD5 秒传去重：新增本地流式 MD5 索引，重复文件秒传复用分享码。
  - `#46` 自定义下载路径：支持在设置中配置默认下载目录。
  - `#13` / `#47` WebDAV 与账户数据备份：支持密码加密导出/恢复 `.mix_backup` 全量存档（含文件库、目录与自定义线路）。
  - `#37` / `#45` / `#54` / `#56` AList 自定义线路与线路稳定性：内置 AList PUT、通用图床与 JS 脚本模板，并支持多线路优先级故障转移。
- **性能优化**：
  - 自研 64 位 `62^10` 批处理 Base62 编解码、缓存 AEAD 与 `sync.Pool` 零分配加解密路径、复用 `gzip.Writer/Reader` 索引序列化，以及 3 分片预取环形流式播放（完整支持 HTTP `Range` 进度条拖拽）。
- **Claude 风格桌面界面**：
  - 基于 MyGo 桌面窗口，界面按 Claude Design System 设计：浅色为暖色羊皮纸底（亚麻色侧栏、象牙色画布、暖白卡片），深色为暖调炭黑，可跟随系统或在侧栏底部切换；页面标题使用衬线字体。
  - 下拉框为应用内统一风格的菜单，不再弹出系统原生列表；新建和编辑线路在居中弹窗中完成，底部有「取消」和「确认保存」。
  - 按钮按压回弹、抽屉进出、弹窗开合、骨架屏扫光等动效遵循 CDS 规范，并尊重系统的「减少动态效果」设置。
  - 可选的提示音效用 Web Audio 即时合成，可在设置中关闭。
  - 支持文件库管理、拖拽上传、分享码即时解析、在线音视频/图片加密预览、自定义线路管理与 WebDAV 一键挂载。

## 快速构建

```bash
# 运行测试与竞态检测
go vet ./...
go test -race -count=1 ./...

# 运行性能基准对比
go test -bench=. -benchmem ./internal/bench/...

# 交叉编译 Windows 64位桌面包（纯 Go，无需 cgo）
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/MixFile.exe .

# 无头/局域网服务模式运行
./MixFile --headless --listen 0.0.0.0:4719
```

### 数据与下载目录（v2.0.1 起为便携目录）

- 数据默认保存在程序同目录的 `data/`（`data/mixfile_store.json`），下载默认保存到程序同目录的 `downloads/`。
- macOS 以 `MixFile.app` 所在的文件夹为准，不会写进 `.app` 内部。
- 若程序所在目录不可写（如 macOS `/Applications`、Windows `Program Files`），回退到旧位置：数据在系统配置目录下的 `MixFile`（Windows `%APPDATA%\MixFile`、macOS `~/Library/Application Support/MixFile`、Linux `~/.config/MixFile`），下载在 `~/Downloads/MixFile`。
- 从 v2.0.0 升级时，旧数据目录里的文件会自动复制到新的 `data/`，旧文件保留；下载目录若仍是旧默认值 `~/Downloads/MixFile` 会改为新的 `downloads/`，自定义过的下载目录保持不变。
- 可用 `--data <目录>` 或环境变量 `MIXFILE_DATA_DIR` 指定数据目录。

### macOS 运行说明

- Apple Silicon (M1/M2/M3/M4)：解压 `MixFile-macos-arm64.zip`，将 `MixFile.app` 拖入应用程序或直接打开。
- Intel Mac：解压 `MixFile-macos-amd64.zip`。
- 因安装包未做 Apple 公证签名，首次打开若提示无法验证开发者，请在终端执行：`xattr -cr MixFile.app` 后再打开。
