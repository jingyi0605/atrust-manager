# aTrust Manager

> 基于 [zju-connect](https://github.com/Mythologyli/zju-connect) 的多实例 aTrust 隧道管理器（桌面 GUI + CLI / 无头守护进程）。
>
> 在一个控制台内同时管理任意多个 aTrust 零信任连接：每个实例独立暴露 SOCKS5 / HTTP 代理端口，提供零信任资源工作台、通用 TCP 端口转发、路由冲突检测、内置连通性测试与 Clash 配置导出，同时开放本地控制 API 与 CLI 便于脚本和 AI Agent 自动化操作。

![aTrust Manager UI](build/app-window.png)

---

## 为什么做这个项目

官方 aTrust 客户端占用资源高（常驻内存约 770 MB）、绑定全局虚拟网卡与固定端口，无法同时连接多个企业的零信任节点。

**aTrust Manager** 采用 **原生二进制 + `zju-connect --tcp-tunnel-mode` + 每实例独立 SOCKS5/HTTP 端口** 架构：

| 对比项 | 官方 aTrust 客户端 | aTrust Manager (`zju-connect` TCP 隧道) |
|---|---|---|
| 多实例同时在线 | ❌ 固定虚拟网卡与端口，存在全局锁冲突 | ✅ 任意多实例完全隔离，独立会话与端口 |
| 资源占用 | ~770 MB 内存 / 数百 MB 磁盘 | ~23 MB 内存 / 单文件轻量运行 |
| 管理员 / root 权限 | 需要（创建 TUN 虚拟网卡） | ❌ 普通用户即可运行 |
| 自动化 / CLI 能力 | 无 | ✅ 内置 CLI、无头 Daemon 与本地 HTTP RPC/SSE |

> 说明：`--tcp-tunnel-mode` 仅代理 TCP 流量（HTTP/HTTPS/SSH/RDP/数据库等均可正常使用，ICMP/UDP 不经隧道转发）。

---

## 核心功能

- **多实例隧道管理**：为每个 aTrust 节点独立拉起 `zju-connect` 子进程并隔离会话目录；自动分配不冲突的 `SOCKS5`（默认从 `11080` 起步每次 `+100`）与 `HTTP`（`socksPort + 1`）代理端口，支持自动连接与断线自动重连。
- **完整认证流程**：
  - 自动探测服务端可用登录域（`FetchAuthInfo` / `server domains`）
  - 账号密码认证（`auth/psw`）、本地 TOTP 动态口令计算
  - 短信二次认证（支持勾选「跳过后续短信二次认证」）
  - 图形验证码展示与交互回写（CLI 支持 `--captcha-image` 导出图片并提交坐标/结果）
- **加密持久化**：服务器配置使用 **AES-256-GCM** 加密保存至 `~/.atrust-manager/servers.json`，避免明文密码落盘；各节点会话缓存独立存放在 `profiles/<server-id>/client_data.json`。
- **零信任工作台（Workbench）**：自动解析并汇总所有已拨号节点下发的域名与 IP 资源，支持按节点筛选与关键词搜索，点击 Web 资源即可直接通过对应节点的 HTTP 代理在浏览器中打开。
- **通用 TCP 端口转发（Forwards）**：基于节点 SOCKS5 隧道将内网 SSH、RDP、数据库或其他 TCP 服务映射到本地监听端口，支持随程序自动启动。
- **路由表与冲突检测（Routes）**：实时解析服务端下发的 CIDR / IP / IP 段 / 域名路由，并自动标注多节点之间的重叠冲突。
- **内置网络测试（Network Test）**：通过指定节点的 SOCKS5 代理直接执行 `telnet`（TCP 连通性）、`ping`（TCP 近似探测）与 `curl`（HTTP/HTTPS 状态码检测，支持忽略自签证书）。
- **Clash 配置导出**：一键生成标准 Clash / Clash.Meta `proxies`（及可选 `rules`）YAML 片段，便于按网段或域名精细分流。
- **GUI + CLI / Agent 双模式**：
  - Windows 原生 Wails v2（WebView2）桌面界面；Linux/macOS 支持 `-tags nowails` 以本地 HTTP 服务 + Chromium `--app` 模式或纯无头模式运行。
  - 启动 GUI 时同步暴露本地控制端口（默认 `127.0.0.1:18931`，可通过 `ATRUST_ADDR` 自定义）；CLI 可直接接管运行中的 GUI，或在后台自动拉起 `daemon`，并支持 `--json` 结构化输出。

---

## 快速上手

详细入门步骤请参见 [QUICKSTART.md](QUICKSTART.md)。

### 1. 准备 `zju-connect`

从 [zju-connect Releases](https://github.com/Mythologyli/zju-connect/releases) 下载对应平台的可执行文件（Windows 为 `zju-connect.exe`，Linux/macOS 为 `zju-connect`），放到 `atrust-manager` 同级目录或系统 `PATH` 中。

> 程序按 `可执行文件同目录` → `PATH` 的顺序自动查找 `zju-connect`。

### 2. 桌面端运行

双击运行 `atrust-manager`（Windows 为 `atrust-manager.exe`）：

1. 在「服务器」页点击「添加服务器」，填写服务器地址（如 `https://vpn.example.com:443`）、登录域（本地账号一般为 `local`）与凭据。
2. 点击「连接」，如需短信或图形验证码会在弹窗内完成验证。
3. 连接成功后，可在「工作台」直接打开内网 Web 应用，或在「端口转发」「网络测试」「路由表」「Clash 配置」中继续使用。

### 3. CLI / 自动化用法

```bash
# 查看版本与 zju-connect 路径
atrust-manager info

# 探测服务端登录域
atrust-manager server domains https://vpn.example.com:443

# 添加并连接服务器（阻塞等待结果，支持 --json 输出）
atrust-manager server add --name corp-a --url https://vpn.example.com:443 --domain local --user alice --pass '<password>'
atrust-manager connect corp-a --wait --timeout 30

# 如触发短信或图形验证码
atrust-manager auth corp-a --sms 123456
atrust-manager auth corp-a --captcha-image captcha.png

# 查看已连接节点汇总的资源与路由冲突
atrust-manager workbench
atrust-manager routes

# 为内网 SSH / RDP 创建本地 TCP 端口转发
atrust-manager forward add --server corp-a --target 10.10.1.10:22 --proto ssh --listen 127.0.0.1:2222

# 通过节点代理测试内网连通性
atrust-manager test curl --server corp-a --insecure https://10.10.1.10/

# 导出 Clash YAML 配置
atrust-manager clash --with-rules

# 独立运行无头控制守护进程
atrust-manager daemon --addr 127.0.0.1:18931
```

---

## 架构与目录结构

```
┌──────────────── 本机（普通用户权限） ────────────────────┐
│  atrust-manager (Wails GUI / Headless Daemon + CLI)      │
│   ├─ 控制面：127.0.0.1:18931 (HTTP RPC + SSE)            │
│   ├─ 子进程 zju-connect A → SOCKS5 :11080 / HTTP :11081  │
│   ├─ 子进程 zju-connect B → SOCKS5 :12080 / HTTP :12081  │
│   └─ 本地 TCP 转发器 / 资源工作台 / 路由解析 / 网络测试   │
│                          ↓                               │
│     浏览器 / SSH / RDP / Clash 按节点代理或端口分流       │
└──────────────────────────────────────────────────────────┘
```

```text
atrust-manager/
├── main.go                    # Wails v2 桌面入口（默认构建标签 !nowails）
├── main_nowails.go            # 无 Wails 入口（构建标签 nowails，本地 HTTP + Chromium）
├── control_server.go          # 本地 HTTP RPC / SSE 控制服务与静态前端托管
├── cli.go                     # CLI 子命令实现（面向脚本与 Agent 自动化）
├── wails.json                 # Wails 构建配置
├── backend/
│   ├── app.go                 # 核心应用服务与对外 API（节点 CRUD / 连接 / Clash）
│   ├── instance.go            # zju-connect 子进程生命周期、日志解析、TOTP、验证码状态机
│   ├── store.go               # AES-256-GCM 加密配置持久化
│   ├── workbench.go           # 工作台资源聚合与经代理拉起浏览器
│   ├── forward.go             # 通用 TCP 端口转发器
│   ├── routes.go              # 服务端路由解析与跨节点冲突检测
│   ├── nettest.go             # 经节点 SOCKS5 的 telnet / ping / curl 测试
│   ├── lifecycle.go           # 启停生命周期钩子（退出自动清理子进程）
│   └── proc_*.go / job_*.go   # 跨平台进程组与 Windows Job Object 管理
├── frontend/
│   ├── index.html             # 前端入口
│   ├── preview.html           # 工作台界面静态预览页（使用脱敏示例数据）
│   └── src/                   # 原生 JS + CSS 界面（app / workbench / forwards / testpanel）
└── build/                     # 应用图标与 Windows 清单资源
```

---

## 从源码构建

### 前置依赖

- **Go** 1.22+
- **Node.js** 18+（构建前端静态资源 `frontend/dist`）
- **Windows 桌面版**：[Wails CLI](https://wails.io/) v2.9+ 与 WebView2（Windows 10 1803+ / Windows 11 自带）
- **运行时依赖**：[zju-connect](https://github.com/Mythologyli/zju-connect/releases)

### Windows（Wails 桌面版）

```powershell
# 1. 安装 Wails CLI
go install github.com/wailsapp/wails/v2/cmd/wails@latest

# 2. 检查环境
wails doctor

# 3. 构建可执行文件（产物位于 build\bin\atrust-manager.exe）
wails build -clean

# 开发热重载
wails dev
```

### Linux / macOS（`nowails` 无头 / 浏览器窗口模式）

```bash
# 1. 构建前端产物（供 go:embed 打包）
cd frontend && npm install && npm run build && cd ..

# 2. 使用 nowails 标签编译单文件
go build -tags nowails -o atrust-manager .

# 3. 运行单元测试
go test ./backend/...
```

---

## 数据目录与注意事项

配置与会话默认保存在用户主目录的 `~/.atrust-manager/` 下：

```text
~/.atrust-manager/
├── servers.json                    # 节点与转发配置（密码经 AES-256-GCM 加密）
└── profiles/
    └── <server-id>/
        └── client_data.json        # zju-connect 会话缓存（删除即强制重新登录）
```

**常见问题提示：**

1. **登录域选择**：本地账号请填写 `local`；若误填 AD 域域名，部分服务端连续输错密码会触发域控账号锁定。
2. **保活 URL**：`--tcp-tunnel-mode` 仅放行服务端资源列表内的地址，因此程序默认禁用公网保活；如需启用保活，请填写**内网可达地址**（例如 `https://10.10.1.10/`）。
3. **退出清理**：关闭主窗口会自动断开所有 `zju-connect` 隧道与本地端口转发并清理子进程树。

---

## 致谢

- [Mythologyli/zju-connect](https://github.com/Mythologyli/zju-connect) — 轻量化 aTrust / EasyConnect 命令行核心
- [Wails](https://wails.io/) — Go + Web 轻量桌面应用框架
