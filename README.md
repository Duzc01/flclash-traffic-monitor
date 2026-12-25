# FlClash Traffic Monitor

一个轻量、零侵入、跨平台（**macOS + Windows**）的 **FlClash 流量精细监测与审计工具**。

在不修改 FlClash 源码的前提下，通过 FlClash 原生内置的 Mihomo **外部控制器（External Controller）** 高频采集连接流量并持久化到本地 SQLite，解决 FlClash 内存仅保留最近 2,000 条请求、无法回溯历史按**进程 / 域名 / 出口节点（机场 vs 自建 vs 直连）**流量排行的问题。

---

## 核心特性

- **零改动接入 FlClash**：自动读取本机 FlClash 的 `config.yaml` 获取外部控制器端口与 Secret（macOS / Windows 自动识别路径），无需手动复制配置。
- **业界常见托盘图标 + 精致小面板（Popover）**：
  - **macOS**：纯菜单栏应用（`LSUIElement`，不占 Dock），图标旁可选显示实时网速 `↓1.2M`；左键弹出原生毛玻璃 `NSPopover` 小面板，失焦自动收起；右键原生菜单支持一键开机自启。
  - **Windows**：无黑框常驻系统托盘，左键在任务栏上方弹出无边框圆角 WebView2 小面板（无 WebView2 环境自动优雅降级打开浏览器）；右键原生托盘菜单支持开机自启。
- **内置本地完整流量看板 (`http://127.0.0.1:19090`)**：
  - 按 **今日 / 昨天 / 本周末 / 近 3 天 / 近 7 天 / 近 30 天** 快速筛选；
  - 区分 **机场代理 / 自建节点（可自定义关键字如 `GCP-,AWS-`）/ 直连 DIRECT**，支持按具体节点筛选；
  - 按 **应用（进程）/ 域名 / 出口节点** 排行榜 + **点击任意行下钻明细**（例如查看某应用访问了哪些域名、分别走了哪个出口）；
  - 堆叠趋势图、实时活跃连接列表、一键导出 CSV、自动浅色/深色主题。
- **超低资源占用与总账校验**：
  - Go 单二进制 + 纯 Go SQLite（WAL 模式，按小时/分钟聚合写入），常驻内存约 15–25 MB，长期运行不膨胀；
  - 同步比对内核全局 `uploadTotal/downloadTotal`，计算 **采样覆盖率** 与 **短连接残差**，账单透明可信。
- **自带 CLI 查询命令**：可直接在终端或自动化脚本中查询历史排行。

---

## 使用前准备（仅需一步，在 FlClash 内开启）

FlClash 已原生内置 Mihomo 外部控制器，只需打开一次开关：

1. 打开 **FlClash → 设置 → 通用（General）**
2. 打开 **外部控制器（External controller）** 开关（FlClash 会自动生成 `Secret` 并监听 `127.0.0.1:9090`，请保持 Secret 非空）
3. 建议确认 **始终查找进程（Always find process）** 已开启（FlClash 默认已开启），以获得准确的进程名。

打开后，**FlClash Traffic Monitor** 会自动探测并开始记录，无需重启 FlClash。

---

## 快速构建与运行

### macOS（生成 `.app` 菜单栏应用）

```bash
chmod +x scripts/build-macos-app.sh
./scripts/build-macos-app.sh
open "dist/FlClash Traffic Monitor.app"
```

也可以将 `dist/FlClash Traffic Monitor.app` 拖入 `/Applications`，并在托盘右键菜单勾选 **开机自动启动**。

> **macOS（尤其是 Apple Silicon）从 GitHub Releases 下载后提示“已损坏，无法打开”怎么办？**
> 本项目为免费开源软件，未使用 Apple Developer 付费公证证书。通过浏览器下载解压后会被 macOS 自动加上 `com.apple.quarantine` 隔离属性，导致 Gatekeeper 拦截并误报“已损坏”。在终端执行一次以下命令移除隔离属性即可正常打开：
>
> ```zsh
> xattr -cr "/Applications/FlClash Traffic Monitor.app"
> # 如果尚未拖入应用程序目录，请替换为实际路径，例如：
> # xattr -cr ~/Downloads/"FlClash Traffic Monitor.app"
> ```

### Windows（交叉编译或在 Windows 本机编译）

在 macOS / Linux 上交叉编译（零 CGO 依赖）：

```bash
chmod +x scripts/build-windows.sh
./scripts/build-windows.sh
# 输出：dist/flclash-traffic-monitor-windows-amd64.exe
```

在 Windows PowerShell 上本机编译：

```powershell
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist\flclash-traffic-monitor.exe .\cmd\flclash-monitor
```

直接双击运行即可常驻右下角系统托盘（右键可开启开机自启）。

---

## 命令行（CLI）用法

除了托盘小面板和 Web 看板，二进制还内置了命令行工具：

```bash
# 查看本机状态与 FlClash 探测结果
flclash-traffic-monitor status

# 查询本周末消耗机场流量最多的应用排行
flclash-traffic-monitor top --since weekend --exit proxy --by process

# 查询最近 3 天所有代理（含自建）消耗最多的域名
flclash-traffic-monitor top --since 3d --exit proxy_all --by host

# 纯后台模式（无托盘图标，仅跑 HTTP/采集服务）
flclash-traffic-monitor --headless
```

---

## 数据存储与隐私

- 所有流量统计数据**仅保存在本机 SQLite 数据库**，不上传任何云端服务：
  - **macOS**：`~/Library/Application Support/flclash-traffic-monitor/traffic.db`
  - **Windows**：`%APPDATA%\flclash-traffic-monitor\traffic.db`
- 本地 Web 看板默认仅监听 `127.0.0.1:19090`，不对局域网暴露。

## License

MIT
