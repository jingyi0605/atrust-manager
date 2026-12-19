# 5 分钟上手

## 准备条件

1. Windows 10 1803+ / Windows 11（或 Linux / macOS 下使用 `-tags nowails` 构建的版本）
2. 从 [zju-connect Releases](https://github.com/Mythologyli/zju-connect/releases) 下载对应平台的 `zju-connect` 可执行文件（Windows 选 `zju-connect-windows-amd64.zip`）

## 步骤

### 1. 放置文件

将 `atrust-manager` 与 `zju-connect` 放在同一目录（或将 `zju-connect` 加入系统 `PATH`）：

```text
atrust-manager/
├── atrust-manager.exe
└── zju-connect.exe      ← 放在同目录即可自动识别
```

### 2. 启动程序

双击 `atrust-manager.exe`。

### 3. 添加服务器

在「服务器」页面点击「+ 添加服务器」，按实际环境填写：

| 字段 | 示例 | 说明 |
|---|---|---|
| 名称 | `corp-a` | 节点唯一标识 |
| 服务器地址 | `https://vpn.example.com:443` | 可省略默认端口，支持点击探测登录域 |
| 登录域 | `local` | ⚠️ 本地账号一般选 `local`，请勿误填 AD 域 |
| 认证类型 | 密码 | 支持密码、TOTP、短信二次认证与图形验证码 |
| 用户名 | `alice` | 登录账号 |
| 密码 | `******` | 使用 AES-256-GCM 加密本地保存 |
| SOCKS 端口 | `0` | `0` 表示从 `11080` 起自动分配（HTTP 端口为 `+1`） |

点击保存。

### 4. 连接并使用

1. 在节点卡片上点击「连接」，状态灯变绿表示隧道就绪。
2. 切换到左侧「工作台」，即可查看该节点下发的内网 Web 资源，点击直接经节点代理在浏览器中打开。
3. 如需访问 SSH / RDP / 数据库等非 Web 端口，可在「端口转发」中创建本地 TCP 转发规则。

### 5. 配置 Clash 分流（可选）

在左侧「Clash 配置」页复制生成的 YAML 片段，粘贴到 Clash / Clash.Meta 配置的 `proxies:` 段：

```yaml
proxies:
  - name: "corp-a"
    type: socks5
    server: 127.0.0.1
    port: 11080
    udp: true
```

在 `rules:` 中按需添加内网网段规则：

```yaml
rules:
  - IP-CIDR,10.10.1.0/24,corp-a,no-resolve
  - IP-CIDR,10.10.2.0/24,corp-a,no-resolve
```

### 6. CLI 快捷操作（可选）

```bash
# 查看所有节点状态
atrust-manager status

# 连接并等待结果
atrust-manager connect corp-a --wait

# 通过节点代理测试内网 HTTP 服务
atrust-manager test curl --server corp-a --insecure https://10.10.1.10/
```

---

## 常见问题

**Q: 提示 "password authentication failed"**
A: 请先检查登录域（本地账号一般为 `local`，可用「探测登录域」或 `atrust-manager server domains <url>` 确认）。部分服务端连续输错密码会触发临时锁定。

**Q: 连接成功但 `ping` 不通内网**
A: `--tcp-tunnel-mode` 仅代理服务端资源列表内的 TCP 流量，不转发 ICMP/UDP。请使用内置「网络测试」页面或 `curl` 测试 TCP/HTTP 连通性：
```powershell
curl.exe -x socks5h://127.0.0.1:11080 -k https://10.10.1.10/ -o NUL -w "%{http_code}"
```

**Q: 日志提示 `www.baidu.com ... is not resource`**
A: 属于正常现象。TCP 隧道模式下公网域名不在内网资源列表中，程序默认已关闭保活；如需启用保活，请在「保活 URL」填写内网可达地址（如 `https://10.10.1.10/`）。

**Q: 同时连接多个服务器会冲突吗？**
A: 不会。每个实例使用独立的 `zju-connect` 子进程、独立会话目录和独立 SOCKS5/HTTP 端口；若多个节点的路由存在重叠，可在「路由表」页面直观查看冲突提示。

**Q: 关闭程序后隧道还在吗？**
A: 不在。程序退出时会自动停止所有子进程与本地端口转发。
