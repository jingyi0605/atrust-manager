import {
  ListServers, Connect, Disconnect, AddServer, UpdateServer, DeleteServer,
  AnswerCode, AnswerSMSCode, GetCaptchaImage, FetchAuthInfo, Logs, ClashConfig, Info, DisconnectAll, State, TestNetwork, RouteTable
} from '../wailsjs/go/backend/App'
import { EventsOn } from '../wailsjs/runtime/runtime'
import { createTestPage } from './testpanel.js'
import { mountWorkbench, refreshWorkbench, repaintWorkbench } from './workbench.js'
import { refreshForwards, paintForwards, openForwardModal } from './forwards.js'

const state = {
  tab: 'workbench',
  servers: [],
  info: { zjuConnectPath: '', version: '', portRangeStart: 11080 },
  logTarget: null,
  logLines: [],
  clash: '',
  clashMode: 'proxies',
  modal: null,
  busy: {},
  captcha: null,          // { id, seq, width, height, clicks:[{x,y}], submitting, pollTimer }
  captchaDismissed: {},   // id -> seq，用户取消后不再自动弹同一张图
  code: null,             // 短信/动态码弹窗 { id, kind, submitting, pollTimer }
  codeDismissed: {},      // id -> phase，取消后不再自动弹
  routes: [],             // 各节点路由表（NodeRoutes[]）
  routeSearch: '',        // 路由搜索关键字
  routeOnlyConflict: false // 仅显示冲突项
}

const PHASE = {
  running:      { cls: 'run',   dot: 'ok',   text: '已连接' },
  starting:     { cls: 'start', dot: 'warn', text: '连接中' },
  need_captcha: { cls: 'warn',  dot: 'warn', text: '需验证码' },
  need_sms:     { cls: 'warn',  dot: 'warn', text: '需短信码' },
  need_otp:     { cls: 'warn',  dot: 'warn', text: '需动态码' },
  reconnecting: { cls: 'warn',  dot: 'warn', text: '重连中' },
  failed:       { cls: 'err',   dot: 'err',  text: '失败' },
  stopped:      { cls: 'off',   dot: 'off',  text: '未连接' }
}

const $ = (sel, root = document) => root.querySelector(sel)
const h = (html) => { const t = document.createElement('template'); t.innerHTML = html.trim(); return t.content.firstElementChild }
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]))

// 解析服务器地址：支持
//   https://host:port / https://host / host:port / host
// 未写协议默认 https；未写端口按协议补默认端口（https=443, http=80）。
function parseServerUrl(s) {
  s = String(s || '').trim()
  if (!s) return null
  if (!/^[a-z]+:\/\//i.test(s)) s = 'https://' + s
  const m = /^(https?):\/\/([^\/:?#\s]+)(?::(\d+))?\/?(?:[?#].*)?$/i.exec(s)
  if (!m) return null
  const scheme = m[1].toLowerCase()
  const host = m[2]
  const port = m[3] ? parseInt(m[3], 10) : (scheme === 'http' ? 80 : 443)
  if (!host || !(port > 0 && port < 65536)) return null
  return { scheme, host, port }
}

export function render(root) {
  root.innerHTML = `
  <div class="app">
    <aside class="sidebar">
      <div class="brand">
        <div class="logo">aT</div>
        <div><h1>aTrust Manager</h1><p>多实例隧道控制台</p></div>
      </div>
      <nav class="nav" id="nav">
        <button data-tab="workbench" class="active">
          <svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="3" width="8" height="8" rx="2"/><rect x="13" y="3" width="8" height="5" rx="2"/><rect x="13" y="10" width="8" height="11" rx="2"/><rect x="3" y="13" width="8" height="8" rx="2"/></svg>
          工作台
        </button>
        <button data-tab="servers">
          <svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/></svg>
          服务器
        </button>
        <button data-tab="forwards">
          <svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M7 7h10l-3-3M17 17H7l3 3"/><path d="M17 7v4M7 17v-4"/></svg>
          TCP 转发
        </button>
        <button data-tab="logs">
          <svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M4 6h16M4 12h16M4 18h10"/></svg>
          运行日志
        </button>
        <button data-tab="test">
          <svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M3 12h4l2-7 4 14 2-7h6"/></svg>
          网络测试
        </button>
        <button data-tab="routes">
          <svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M3 6h18M3 12h18M3 18h18"/><circle cx="7" cy="6" r="1.6"/><circle cx="12" cy="12" r="1.6"/><circle cx="17" cy="18" r="1.6"/></svg>
          路由表
        </button>
        <button data-tab="clash">
          <svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 2v20M2 12h20" opacity=".3"/><circle cx="12" cy="12" r="9"/></svg>
          Clash 配置
        </button>
        <button data-tab="about">
          <svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="9"/><path d="M12 16v-5M12 8h.01"/></svg>
          关于
        </button>
      </nav>
      <div class="foot" id="foot">版本加载中…</div>
    </aside>
    <div class="main">
      <header class="topbar">
        <div><h2 id="title">服务器</h2><div class="sub" id="subtitle">管理 aTrust 服务器实例</div></div>
        <div id="actions"></div>
      </header>
      <div class="content" id="content"></div>
    </div>
  </div>
  <div id="modal-root"></div>`

  $('#nav').addEventListener('click', e => {
    const b = e.target.closest('button[data-tab]')
    if (!b) return
    state.tab = b.dataset.tab
    document.querySelectorAll('#nav button').forEach(x => x.classList.toggle('active', x === b))
    paint()
  })

  EventsOn('state', async (id) => {
    if (!id) return
    await refreshServers()
    // 工作台由定时器增量刷新：日志刷屏时若整页重建会导致搜索框失焦
    if (state.tab === 'workbench') return
    if (state.tab === 'logs' && state.logTarget === id) await refreshLogs()
    if (state.tab === 'forwards') await refreshForwards()
    paint()
    maybeOpenCaptcha()
    maybeOpenCode()
  })

  EventsOn('forward', async () => {
    if (state.tab === 'forwards') {
      await refreshForwards()
      paint()
    }
  })

  boot()
}

async function boot() {
  try {
    state.info = await Info()
    $('#foot').innerHTML = `v${esc(state.info.version)}<br>${state.info.zjuConnectPath ? 'zju-connect 已就绪' : '未找到 zju-connect'}`
  } catch (e) { /* ignore */ }
  await refreshServers()
  paint()
  setInterval(async () => {
    if (state.tab === 'workbench') { await refreshWorkbench(); repaintWorkbench() }
    if (state.tab === 'servers') { await refreshServers(); paint(); maybeOpenCaptcha(); maybeOpenCode() }
    if (state.tab === 'forwards') { await refreshForwards(); paint() }
    if (state.tab === 'logs') { await refreshLogs(); paintLogsOnly() }
    if (state.tab === 'routes') { await refreshRoutes(); paintRouteList() }
  }, 2500)
}

async function refreshServers() {
  try { state.servers = (await ListServers()) || [] } catch (e) { state.servers = [] }
}

async function refreshLogs() {
  if (!state.logTarget) return
  try { state.logLines = (await Logs(state.logTarget)) || [] } catch (e) { state.logLines = [] }
}

function paint() {
  const titles = {
    workbench: ['工作台', '已拨号零信任节点提供的资源，点击即可在浏览器中打开或建立 TCP 转发'],
    servers: ['服务器', '管理 aTrust 服务器实例'],
    forwards: ['TCP 转发', '通用 TCP 端口转发，支持 SSH / RDP / 数据库等任意 TCP 协议'],
    logs: ['运行日志', '实时查看选中实例的输出'],
    test: ['网络测试', '经指定节点的 SOCKS5 代理测试 telnet / ping / curl'],
    routes: ['路由表', '各节点下发的路由/资源，可搜索并筛选冲突项'],
    clash: ['Clash 配置', '生成可粘贴到 Clash 的代理配置'],
    about: ['关于', '运行环境与命令行说明']
  }
  const [t, s] = titles[state.tab]
  $('#title').textContent = t
  $('#subtitle').textContent = s
  const actions = $('#actions')
  actions.innerHTML = ''
  if (state.tab === 'servers') {
    const add = h('<button class="btn primary">+ 添加服务器</button>')
    add.onclick = () => openEditor(null)
    actions.appendChild(add)
    const all = h('<button class="btn ghost">全部断开</button>')
    all.style.marginRight = '10px'
    all.onclick = async () => { await DisconnectAll(); await refreshServers(); paint() }
    actions.prepend(all)
  }
  if (state.tab === 'forwards') {
    const add = h('<button class="btn primary">+ 添加转发</button>')
    add.onclick = () => openForwardModal(null, { getServers: () => state.servers, onChanged: () => paint() })
    actions.appendChild(add)
    const rf = h('<button class="btn ghost">刷新</button>')
    rf.style.marginRight = '10px'
    rf.onclick = async () => { await refreshForwards(); paint() }
    actions.prepend(rf)
  }
  if (state.tab === 'clash') {
    const copy = h('<button class="btn primary">复制到剪贴板</button>')
    copy.onclick = () => { navigator.clipboard.writeText(state.clash); copy.textContent = '已复制 ✓'; setTimeout(() => copy.textContent = '复制到剪贴板', 1500) }
    actions.appendChild(copy)
  }
  if (state.tab === 'routes') {
    const rf = h('<button class="btn ghost">刷新</button>')
    rf.onclick = async () => { await refreshRoutes(); paintRouteList() }
    actions.appendChild(rf)
  }
  const c = $('#content')
  if (state.tab === 'workbench') paintWorkbench(c)
  else if (state.tab === 'servers') paintServers(c)
  else if (state.tab === 'forwards') paintForwardsTab(c)
  else if (state.tab === 'logs') paintLogs(c)
  else if (state.tab === 'test') paintTest(c)
  else if (state.tab === 'routes') paintRoutes(c)
  else if (state.tab === 'clash') paintClash(c)
  else paintAbout(c)
}

function paintForwardsTab(root) {
  paintForwards(root, { getServers: () => state.servers, onChanged: () => paint() })
  refreshForwards().then(() => {
    if (state.tab === 'forwards') {
      paintForwards(root, { getServers: () => state.servers, onChanged: () => paint() })
    }
  })
}

function paintWorkbench(root) {
  mountWorkbench(root)
  refreshWorkbench().then(() => repaintWorkbench())
}

function paintServers(root) {
  if (!state.servers.length) {
    root.innerHTML = `<div class="empty"><div class="big">◇</div><div>还没有配置服务器</div><div style="font-size:12px;margin-top:8px">点击右上角「添加服务器」开始</div></div>`
    return
  }
  const grid = h('<div class="grid"></div>')
  for (const v of state.servers) {
    const { config: c, runtime: r } = v
    const p = PHASE[r.phase] || PHASE.stopped
    const busy = !!state.busy[c.id]
    const card = h(`
      <div class="card">
        <div class="card-head">
          <div>
            <div class="card-title"><span class="dot ${p.dot}"></span>${esc(c.name)}</div>
            <div class="card-host">${esc(c.host)}:${c.port} · ${esc(c.loginDomain)}</div>
          </div>
          <span class="badge ${p.cls}">${p.text}</span>
        </div>
        <div class="meta">
          <div><div class="k">SOCKS5</div><div class="v">127.0.0.1:${c.socksPort} ${r.socksOnline ? '<span style="color:#4ade80">●</span>' : '<span style="color:#475569">○</span>'}</div></div>
          <div><div class="k">HTTP</div><div class="v">127.0.0.1:${c.httpPort} ${r.httpOnline ? '<span style="color:#4ade80">●</span>' : '<span style="color:#475569">○</span>'}</div></div>
          <div><div class="k">虚拟 IP</div><div class="v">${esc(r.virtualIP || '—')}</div></div>
          <div><div class="k">在线时长</div><div class="v">${fmtDur(r.uptimeSec)}</div></div>
        </div>
        ${r.message ? `<div class="hint" style="margin-bottom:12px">${esc(r.message.slice(0, 90))}</div>` : ''}
        <div class="card-actions">
          ${r.phase === 'running' || r.phase === 'reconnecting'
            ? `<button class="btn danger sm" data-act="disconnect">${r.phase === 'reconnecting' ? '取消重连' : '断开'}</button>`
            : `<button class="btn ok sm" data-act="connect" ${busy ? 'disabled' : ''}>连接</button>`}
          <button class="btn ghost sm" data-act="logs">日志</button>
          <button class="btn ghost sm" data-act="edit">编辑</button>
          <button class="btn danger sm" data-act="delete">删除</button>
        </div>
      </div>`)
    card.querySelectorAll('[data-act]').forEach(btn => {
      btn.onclick = async () => {
        const act = btn.dataset.act
        if (act === 'edit') return openEditor(c)
        if (act === 'delete') {
          if (!confirm(`确定删除「${c.name}」？`)) return
          await DeleteServer(c.id); await refreshServers(); paint(); return
        }
        if (act === 'logs') { state.tab = 'logs'; state.logTarget = c.id; document.querySelectorAll('#nav button').forEach(x => x.classList.toggle('active', x.dataset.tab === 'logs')); await refreshLogs(); paint(); return }
        state.busy[c.id] = true; btn.disabled = true
        try {
          if (act === 'connect') await Connect(c.id)
          else await Disconnect(c.id)
        } catch (e) { alert('操作失败: ' + (e?.message || e)) }
        finally { state.busy[c.id] = false; await refreshServers(); paint() }
      }
    })
    grid.appendChild(card)
  }
  root.innerHTML = ''
  root.appendChild(grid)
}

function paintLogs(root) {
  if (!state.servers.length) { root.innerHTML = '<div class="empty">没有服务器</div>'; return }
  if (!state.logTarget) state.logTarget = state.servers[0].config.id
  const tabs = h('<div class="tabs"></div>')
  for (const v of state.servers) {
    const b = h(`<button class="${v.config.id === state.logTarget ? 'active' : ''}">${esc(v.config.name)}</button>`)
    b.onclick = async () => { state.logTarget = v.config.id; await refreshLogs(); paint() }
    tabs.appendChild(b)
  }
  const box = h('<div class="logs" id="logbox"></div>')
  root.innerHTML = ''
  root.appendChild(tabs)
  root.appendChild(box)
  paintLogsOnly()
}

function paintTest(root) {
  root.innerHTML = ''
  root.appendChild(createTestPage({ getServers: () => state.servers }))
}

function paintLogsOnly() {
  const box = $('#logbox')
  if (!box) return
  const nearBottom = box.scrollHeight - box.scrollTop - box.clientHeight < 80
  box.innerHTML = state.logLines.length
    ? state.logLines.map(l => {
        const cls = /error|failed|refused/i.test(l) ? 'err' : /started|listening|saved/i.test(l) ? 'ok' : ''
        return `<div class="${cls}">${esc(l)}</div>`
      }).join('')
    : '<div class="dim">暂无日志</div>'
  if (nearBottom) box.scrollTop = box.scrollHeight
}

function paintClash(root) {
  state.clash = state.clash || ''
  root.innerHTML = ''
  const tabs = h(`<div class="tabs">
    <button class="${state.clashMode === 'proxies' ? 'active' : ''}" data-m="proxies">仅代理节点</button>
    <button class="${state.clashMode === 'full' ? 'active' : ''}" data-m="full">代理 + 规则骨架</button>
  </div>`)
  tabs.querySelectorAll('button').forEach(b => b.onclick = async () => {
    state.clashMode = b.dataset.m
    state.clash = await ClashConfig(state.clashMode === 'full')
    paint()
  })
  root.appendChild(tabs)
  if (!state.clash) {
    ClashConfig(state.clashMode === 'full').then(c => { state.clash = c; paintClash($('#content')) }).catch(() => { state.clash = '# 生成失败' })
  }
  root.appendChild(h(`<div class="code">${esc(state.clash)}</div>`))
  root.appendChild(h(`<div class="hint" style="margin-top:12px">提示：把 proxies 段复制到你的 Clash 配置中，然后在 proxy-groups 里按需引用。IP-CIDR 分流规则建议在客户端自行维护。</div>`))
}

function paintAbout(root) {
  root.innerHTML = `
  <div class="banner">
    <div style="font-size:26px">◈</div>
    <div><div class="t">aTrust Manager v${esc(state.info.version)}</div>
    <div class="d">基于 zju-connect 的多实例 aTrust 隧道管理器</div></div>
  </div>
  <div class="card" style="max-width:720px">
    <div class="meta" style="grid-template-columns:1fr">
      <div><div class="k">zju-connect 路径</div><div class="v">${esc(state.info.zjuConnectPath || '未找到')}</div></div>
      <div><div class="k">Agent / 自动化 CLI</div><div class="v" style="color:#93c5fd">atrust-manager server list --json | connect | disconnect | forward add</div></div>
      <div><div class="k">建议把 zju-connect 放在本程序同目录</div><div class="v" style="color:#5d7796">程序启动时会自动查找同目录下的 zju-connect（Windows 为 zju-connect.exe）</div></div>
    </div>
  </div>`
}

function fmtDur(s) {
  if (!s) return '—'
  const hh = Math.floor(s / 3600), mm = Math.floor(s % 3600 / 60), ss = s % 60
  return hh ? `${hh}h ${mm}m` : mm ? `${mm}m ${ss}s` : `${ss}s`
}

function openEditor(cfg) {
  if (state.captcha) closeCaptcha(false)
  if (state.code) closeCode(false)
  const isNew = !cfg
  const c = cfg ? { ...cfg } : { name: '', host: '', port: 443, loginDomain: '', authType: 'auth/psw', loginMode: 'psw', username: '', password: '', totpSecret: '', phone: '', socksPort: 0, httpPort: 0, autoConnect: false, autoReconnect: false, reconnectDelaySec: 10, maxReconnectAttempts: 10, keepAliveUrl: '', enabled: true }
  const initialMode = c.loginMode || (c.authType === 'auth/smsCheckCode' ? 'psw_sms' : (c.totpSecret ? 'psw_totp' : 'psw'))
  const root = $('#modal-root')
  root.innerHTML = `
  <div class="modal-bg">
    <div class="modal">
      <div class="modal-head"><h3>${isNew ? '添加服务器' : '编辑服务器'}</h3><button class="close">×</button></div>
      <div class="modal-body">
        <div class="row2">
          <div class="field"><label>名称</label><input id="m-name" value="${esc(c.name)}" placeholder="如 公司VPN"></div>
          <div class="field"><label>服务器地址（端口可省略）</label><input id="m-url" value="${c.host ? esc('https://' + c.host + ':' + c.port) : ''}" placeholder="https://vpn.example.com:443"></div>
        </div>
        <div class="row2">
          <div class="field"><label>登录域（实时从服务器获取）</label>
            <div style="display:flex;gap:6px">
              <select id="m-domain" style="flex:1">${c.loginDomain ? `<option value="${esc(c.loginDomain)}">${esc(c.loginDomain)}</option>` : `<option value="">（点击「获取」拉取）</option>`}</select>
              <button type="button" class="btn ghost sm" id="m-domain-fetch" style="flex-shrink:0">获取</button>
            </div>
            <div class="hint" id="m-domain-hint">填好地址后点「获取」（端口可省略，默认 443），修改地址会自动重新拉取</div>
          </div>
          <div class="field"><label>登录方式</label>
            <select id="m-login-mode">
              <option value="psw" ${initialMode === 'psw' ? 'selected' : ''}>密码</option>
              <option value="psw_totp" ${initialMode === 'psw_totp' ? 'selected' : ''}>密码+OTP</option>
              <option value="psw_sms" ${initialMode === 'psw_sms' ? 'selected' : ''}>密码+短信</option>
            </select>
          </div>
        </div>
        <div class="row2">
          <div class="field"><label>用户名</label><input id="m-user" value="${esc(c.username)}"></div>
          <div class="field"><label>密码 ${cfg ? '（留空则不修改）' : ''}</label><input id="m-pass" type="password" value=""></div>
        </div>
        <div class="row2">
          <div class="field" id="m-totp-field" style="${initialMode === 'psw_totp' ? '' : 'display:none'}"><label>OTP 密钥（可选）</label><input id="m-totp" value="" placeholder="base32"></div>
          <div class="field"><label>保活 URL（可选）</label><input id="m-keep" value="${esc(c.keepAliveUrl)}" placeholder="https://10.0.0.1/"></div>
        </div>
        <div class="row2">
          <div class="field"><label>SOCKS 端口（0=自动）</label><input id="m-socks" type="number" value="${c.socksPort}"></div>
          <div class="field"><label>HTTP 端口（0=自动）</label><input id="m-http" type="number" value="${c.httpPort}"></div>
        </div>
        <div class="field" style="display:flex;align-items:center;gap:9px">
          <input id="m-auto" type="checkbox" style="width:16px;height:16px" ${c.autoConnect ? 'checked' : ''}>
          <label style="margin:0;font-size:13px;color:var(--text)">启动时自动连接</label>
        </div>
        <div class="field" style="display:flex;align-items:center;gap:9px">
          <input id="m-reconnect" type="checkbox" style="width:16px;height:16px" ${c.autoReconnect ? 'checked' : ''}>
          <label style="margin:0;font-size:13px;color:var(--text)">断线自动重连</label>
        </div>
        <div class="row2">
          <div class="field"><label>重连延迟（秒，默认 10）</label><input id="m-reconnect-delay" type="number" value="${c.reconnectDelaySec || 10}"></div>
          <div class="field"><label>最大重连次数（默认 10）</label><input id="m-reconnect-max" type="number" value="${c.maxReconnectAttempts || 10}"></div>
        </div>
      </div>
      <div class="modal-foot">
        <button class="btn ghost" id="m-cancel">取消</button>
        <button class="btn primary" id="m-save">保存</button>
      </div>
    </div>
  </div>`
  const close = () => { root.innerHTML = '' }
  root.querySelector('.close').onclick = close
  $('#m-cancel').onclick = close
  root.querySelector('.modal-bg').onclick = e => { if (e.target.classList.contains('modal-bg')) close() }

  // —— 登录域：实时从服务器获取（zju-connect --auth-info） ——
  const setDomains = (domains, current) => {
    const sel = $('#m-domain'); if (!sel) return
    sel.innerHTML = ''
    if (!domains || !domains.length) {
      sel.innerHTML = '<option value="">（未获取到登录域）</option>'
      return
    }
    for (const d of domains) {
      const o = document.createElement('option')
      o.value = d; o.textContent = d
      sel.appendChild(o)
    }
    const pick = current && domains.indexOf(current) >= 0 ? current
      : (domains.indexOf('local') >= 0 ? 'local' : domains[0])
    sel.value = pick
  }
  let fetching = false
  const fetchDomains = async () => {
    if (fetching) return
    const parsed = parseServerUrl($('#m-url').value)
    const hint = $('#m-domain-hint'), btn = $('#m-domain-fetch')
    if (!parsed) { if (hint) hint.textContent = '请先填写服务器地址，例如 https://vpn.example.com:443'; return }
    if (btn) btn.disabled = true
    if (hint) hint.textContent = '正在从服务器获取登录域…'
    fetching = true
    try {
      const res = await FetchAuthInfo(parsed.host, parsed.port)
      const domains = (res && res.domains) ? res.domains : []
      if (!domains.length) {
        if (hint) hint.textContent = '未获取到登录域，请检查地址/端口'
      } else {
        setDomains(domains, $('#m-domain').value || c.loginDomain)
        if (hint) hint.textContent = `已获取 ${domains.length} 个登录域`
      }
    } catch (e) {
      if (hint) hint.textContent = '获取失败：' + (e?.message || e)
    } finally {
      fetching = false
      if (btn) btn.disabled = false
    }
  }
  let domTimer = null
  const scheduleFetch = () => { if (domTimer) clearTimeout(domTimer); domTimer = setTimeout(fetchDomains, 1000) }
  $('#m-domain-fetch').onclick = fetchDomains
  $('#m-url').addEventListener('change', fetchDomains)
  $('#m-url').addEventListener('input', scheduleFetch)
  if (c.host) fetchDomains()

  // 登录方式：仅「密码+OTP」时显示 OTP 密钥
  const toggleTotp = () => {
    const f = $('#m-totp-field')
    if (f) f.style.display = $('#m-login-mode').value === 'psw_totp' ? '' : 'none'
  }
  $('#m-login-mode').addEventListener('change', toggleTotp)
  toggleTotp()

  $('#m-save').onclick = async () => {
    const parsed = parseServerUrl($('#m-url').value)
    if (!parsed) return alert('请填写完整服务器地址，例如 https://vpn.example.com:443')
    const body = {
      ...c,
      name: $('#m-name').value.trim(),
      host: parsed.host,
      port: parsed.port,
      loginDomain: $('#m-domain').value,
      loginMode: $('#m-login-mode').value,
      authType: 'auth/psw',
      username: $('#m-user').value.trim(),
      password: $('#m-pass').value,
      totpSecret: $('#m-login-mode').value === 'psw_totp' ? ($('#m-totp').value.trim() || (cfg ? '' : c.totpSecret)) : '',
      keepAliveUrl: $('#m-keep').value.trim(),
      socksPort: +$('#m-socks').value || 0,
      httpPort: +$('#m-http').value || 0,
      autoConnect: $('#m-auto').checked,
      autoReconnect: $('#m-reconnect').checked,
      reconnectDelaySec: +$('#m-reconnect-delay').value || 10,
      maxReconnectAttempts: +$('#m-reconnect-max').value || 10
    }
    if (!body.name) return alert('名称必填')
    try {
      if (isNew) await AddServer(body)
      else await UpdateServer(body)
      close(); await refreshServers(); paint()
    } catch (e) { alert('保存失败: ' + (e?.message || e)) }
  }
}

// ==================== 图形验证码点选 ====================

function maybeOpenCaptcha() {
  if (state.captcha) return
  const cand = state.servers.find(v => v.runtime && v.runtime.phase === 'need_captcha')
  if (!cand) return
  const id = cand.config.id
  const seq = cand.runtime.captchaSeq || 0
  if (state.captchaDismissed[id] === seq) return
  const root = $('#modal-root')
  if (!root || root.innerHTML.trim() !== '') return
  openCaptchaModal(id)
}

function openCaptchaModal(id) {
  const root = $('#modal-root')
  if (!root) return
  const srv = state.servers.find(s => s.config.id === id)
  const name = srv ? srv.config.name : id
  state.captcha = { id, seq: 0, width: 0, height: 0, clicks: [], submitting: false, pollTimer: null }
  root.innerHTML = `
  <div class="modal-bg">
    <div class="modal">
      <div class="modal-head"><h3>图形验证码 · ${esc(name)}</h3><button class="close">×</button></div>
      <div class="modal-body">
        <div class="hint" style="margin-bottom:12px">请按顺序点击图片中提示的字符；点错了可撤销。</div>
        <div class="captcha-wrap" id="cap-wrap">
          <img class="captcha-img" id="cap-img" draggable="false" alt="验证码" />
          <div class="captcha-layer" id="cap-layer"></div>
        </div>
        <div class="captcha-toolbar">
          <button class="btn ghost sm" id="cap-undo">撤销上一个</button>
          <button class="btn ghost sm" id="cap-clear">全部清除</button>
          <span class="captcha-count" id="cap-count">已选 0 个点</span>
        </div>
        <div class="hint" id="cap-err" style="color:#f87171;min-height:16px"></div>
      </div>
      <div class="modal-foot">
        <button class="btn ghost" id="cap-cancel">取消</button>
        <button class="btn primary" id="cap-submit" disabled>提交</button>
      </div>
    </div>
  </div>`
  root.querySelector('.close').onclick = () => dismissCaptcha()
  $('#cap-cancel').onclick = () => dismissCaptcha()
  root.querySelector('.modal-bg').onclick = e => { if (e.target.classList.contains('modal-bg')) dismissCaptcha() }
  $('#cap-img').addEventListener('click', onCaptchaClick)
  $('#cap-undo').onclick = () => {
    const c = state.captcha; if (!c || c.submitting) return
    c.clicks.pop(); renderCaptchaMarkers(); updateCaptchaStatus()
  }
  $('#cap-clear').onclick = () => {
    const c = state.captcha; if (!c || c.submitting) return
    c.clicks = []; renderCaptchaMarkers(); updateCaptchaStatus()
  }
  $('#cap-submit').onclick = () => submitCaptcha()
  loadCaptcha()
}

async function loadCaptcha() {
  const c = state.captcha; if (!c) return
  try {
    const img = await GetCaptchaImage(c.id)
    if (!state.captcha || state.captcha.id !== c.id) return
    state.captcha.seq = img.seq || 0
    state.captcha.width = img.width || 0
    state.captcha.height = img.height || 0
    state.captcha.clicks = []
    const el = $('#cap-img')
    if (!el) return
    el.onload = () => { renderCaptchaMarkers(); updateCaptchaStatus() }
    el.src = `data:${img.mime || 'image/png'};base64,${img.base64}`
    renderCaptchaMarkers(); updateCaptchaStatus()
  } catch (e) {
    const errEl = $('#cap-err'); if (errEl) errEl.textContent = '加载验证码失败：' + (e?.message || e)
  }
}

function captchaNatSize() {
  const c = state.captcha, img = $('#cap-img')
  const nw = (c && c.width) || (img && img.naturalWidth) || 0
  const nh = (c && c.height) || (img && img.naturalHeight) || 0
  return [nw, nh]
}

function onCaptchaClick(e) {
  const c = state.captcha; if (!c || c.submitting) return
  const img = $('#cap-img'); if (!img) return
  const [nw, nh] = captchaNatSize()
  const rect = img.getBoundingClientRect()
  const dw = rect.width || nw, dh = rect.height || nh
  if (!nw || !nh || !dw || !dh) return
  const x = Math.max(0, Math.min(nw - 1, Math.round((e.clientX - rect.left) * nw / dw)))
  const y = Math.max(0, Math.min(nh - 1, Math.round((e.clientY - rect.top) * nh / dh)))
  c.clicks.push({ x, y })
  renderCaptchaMarkers(); updateCaptchaStatus()
}

function renderCaptchaMarkers() {
  const c = state.captcha, layer = $('#cap-layer'), img = $('#cap-img'), wrap = $('#cap-wrap')
  if (!c || !layer || !img || !wrap) return
  layer.innerHTML = ''
  const [nw, nh] = captchaNatSize()
  const ir = img.getBoundingClientRect(), wr = wrap.getBoundingClientRect()
  if (!nw || !nh) return
  const dw = ir.width, dh = ir.height
  if (!dw || !dh) return
  const ox = ir.left - wr.left, oy = ir.top - wr.top
  c.clicks.forEach((p, i) => {
    const m = document.createElement('div')
    m.className = 'captcha-marker'
    m.textContent = i + 1
    m.style.left = (ox + p.x * dw / nw) + 'px'
    m.style.top = (oy + p.y * dh / nh) + 'px'
    layer.appendChild(m)
  })
}

function updateCaptchaStatus() {
  const c = state.captcha; if (!c) return
  const cnt = $('#cap-count'); if (cnt) cnt.textContent = `已选 ${c.clicks.length} 个点`
  const btn = $('#cap-submit'); if (btn) { btn.disabled = c.clicks.length === 0 || c.submitting; btn.textContent = c.submitting ? '提交中…' : '提交' }
  const undo = $('#cap-undo'); if (undo) undo.disabled = c.clicks.length === 0 || c.submitting
  const clear = $('#cap-clear'); if (clear) clear.disabled = c.clicks.length === 0 || c.submitting
}

async function submitCaptcha() {
  const c = state.captcha; if (!c || c.submitting || c.clicks.length === 0) return
  const [nw, nh] = captchaNatSize()
  if (!nw || !nh) { const errEl = $('#cap-err'); if (errEl) errEl.textContent = '图片尺寸未知，请稍候重试'; return }
  const baseSeq = c.seq
  const payload = JSON.stringify({ coordinates: c.clicks.map(p => [p.x, p.y]), width: nw, height: nh })
  c.submitting = true; updateCaptchaStatus()
  const errEl = $('#cap-err'); if (errEl) errEl.textContent = ''
  try {
    await AnswerCode(c.id, payload)
  } catch (e) {
    c.submitting = false; updateCaptchaStatus()
    if (errEl) errEl.textContent = '提交失败：' + (e?.message || e)
    return
  }
  startCaptchaPoll(c.id, baseSeq)
}

function startCaptchaPoll(id, baseSeq) {
  stopCaptchaPoll()
  const started = Date.now()
  if (!state.captcha) return
  state.captcha.baseSeq = baseSeq
  state.captcha.pollTimer = setInterval(async () => {
    const c = state.captcha
    if (!c || c.id !== id) { stopCaptchaPoll(); return }
    if (Date.now() - started > 90000) {
      c.submitting = false; updateCaptchaStatus()
      const errEl = $('#cap-err'); if (errEl) errEl.textContent = '等待结果超时，请重试'
      stopCaptchaPoll(); return
    }
    let st = null
    try { st = await State(id) } catch (_) { return }
    if (!st) return
    if (st.phase === 'running') { closeCaptcha(true); return }
    if (st.phase === 'failed') { closeCaptcha(false); alert('验证失败，连接已中断'); return }
    if (st.phase === 'need_captcha') {
      try {
        const img = await GetCaptchaImage(id)
        // 只有真正出现「新的」验证码（序号前进）才刷新；刷新后继续轮询，
        // 以便登录最终成功进入 running 时仍能自动关闭弹窗。
        if (state.captcha && state.captcha.id === id && img.seq > (c.baseSeq || 0)) {
          c.baseSeq = img.seq
          await loadCaptcha()
          if (state.captcha) { state.captcha.submitting = false; state.captcha.baseSeq = img.seq }
          updateCaptchaStatus()
          const errEl = $('#cap-err'); if (errEl) errEl.textContent = '验证未通过，已刷新验证码，请重新点选。'
        }
      } catch (_) { /* 图片可能尚未写完，下次轮询再试 */ }
      return
    }
    // starting 等中间态：继续轮询等待 running
  }, 700)
}

function stopCaptchaPoll() {
  if (state.captcha && state.captcha.pollTimer) { clearInterval(state.captcha.pollTimer); state.captcha.pollTimer = null }
}

function dismissCaptcha() {
  const c = state.captcha
  if (c) state.captchaDismissed[c.id] = c.seq
  closeCaptcha(false)
}

function closeCaptcha(success) {
  stopCaptchaPoll()
  const c = state.captcha
  state.captcha = null
  const root = $('#modal-root')
  if (root) root.innerHTML = ''
  if (success && c) delete state.captchaDismissed[c.id]
  if (success) { refreshServers().then(() => paint()) }
}

// ==================== 短信 / 动态验证码 ====================

function maybeOpenCode() {
  if (state.captcha || state.code) return
  const cand = state.servers.find(v => v.runtime && (v.runtime.phase === 'need_sms' || v.runtime.phase === 'need_otp'))
  if (!cand) return
  const id = cand.config.id
  const kind = cand.runtime.phase
  if (state.codeDismissed[id] === kind) return
  const root = $('#modal-root')
  if (!root || root.innerHTML.trim() !== '') return
  openCodeModal(id, kind)
}

function openCodeModal(id, kind) {
  const root = $('#modal-root'); if (!root) return
  const srv = state.servers.find(s => s.config.id === id)
  const name = srv ? srv.config.name : id
  const isSms = kind === 'need_sms'
  // 「最近一段时间不再短信认证」选项仅在短信二次认证、且服务端允许跳过时可用。
  const skipAvail = isSms && !!(srv && srv.runtime && srv.runtime.smsSkipAvailable)
  state.code = { id, kind, submitting: false, pollTimer: null, skipAvail, skipSecondaryAuth: false }
  const skipField = skipAvail
    ? `<div class="field" style="display:flex;align-items:center;gap:9px;margin-top:4px">
         <input id="code-skip" type="checkbox" style="width:16px;height:16px">
         <label style="margin:0;font-size:13px;color:var(--text)">最近一段时间不再短信认证（跳过二次认证）</label>
       </div>
       <div class="hint" style="margin-top:2px">勾选后本次登录将跳过短信二次认证；免验证有效期由服务端策略决定。</div>`
    : ''
  root.innerHTML = `
  <div class="modal-bg">
    <div class="modal" style="max-width:440px">
      <div class="modal-head"><h3>${isSms ? '短信验证码' : '动态验证码'} · ${esc(name)}</h3><button class="close">×</button></div>
      <div class="modal-body">
        <div class="hint" style="margin-bottom:12px">${isSms ? '验证码已发送到零信任绑定的手机，请输入收到的短信验证码。' : '请输入当前动态验证码（OTP）。'}</div>
        <div class="field"><label>验证码</label><input id="code-input" autocomplete="one-time-code" inputmode="numeric" placeholder="请输入验证码"></div>
        ${skipField}
        <div class="hint" id="code-err" style="color:#f87171;min-height:16px"></div>
      </div>
      <div class="modal-foot">
        <button class="btn ghost" id="code-cancel">取消</button>
        <button class="btn primary" id="code-submit">提交</button>
      </div>
    </div>
  </div>`
  root.querySelector('.close').onclick = () => dismissCode()
  $('#code-cancel').onclick = () => dismissCode()
  root.querySelector('.modal-bg').onclick = e => { if (e.target.classList.contains('modal-bg')) dismissCode() }
  const input = $('#code-input')
  if (input) {
    input.focus()
    input.addEventListener('keydown', e => { if (e.key === 'Enter') submitCode() })
  }
  $('#code-submit').onclick = () => submitCode()
}

async function submitCode() {
  const c = state.code; if (!c || c.submitting) return
  const input = $('#code-input'); const val = input ? input.value.trim() : ''
  const errEl = $('#code-err')
  if (!val) { if (errEl) errEl.textContent = '请输入验证码'; return }
  c.submitting = true
  const skipEl = $('#code-skip')
  const skip = !!(c.skipAvail && skipEl && skipEl.checked)
  c.skipSecondaryAuth = skip
  const btn = $('#code-submit'); if (btn) { btn.disabled = true; btn.textContent = '提交中…' }
  try {
    // 短信验证码支持「最近一段时间不再短信认证」（跳过二次认证）；动态码走普通提交。
    if (c.kind === 'need_sms') await AnswerSMSCode(c.id, val, skip)
    else await AnswerCode(c.id, val)
  } catch (e) {
    c.submitting = false
    if (btn) { btn.disabled = false; btn.textContent = '提交' }
    if (errEl) errEl.textContent = '提交失败：' + (e?.message || e)
    return
  }
  startCodePoll(c.id, c.kind)
}

function startCodePoll(id, kind) {
  stopCodePoll()
  const started = Date.now()
  if (state.code) state.code.pollTimer = setInterval(async () => {
    const c = state.code
    if (!c || c.id !== id) { stopCodePoll(); return }
    if (Date.now() - started > 60000) {
      const errEl = $('#code-err'); if (errEl) errEl.textContent = '等待结果超时'
      stopCodePoll(); return
    }
    let st = null
    try { st = await State(id) } catch (_) { return }
    if (!st) return
    if (st.phase === 'running') { closeCode(true); return }
    if (st.phase === 'need_sms' || st.phase === 'need_otp') {
      if (c.submitting) {
        c.submitting = false
        const btn = $('#code-submit'); if (btn) { btn.disabled = false; btn.textContent = '提交' }
        const errEl = $('#code-err'); if (errEl) errEl.textContent = '验证码无效，请重试'
        const inp = $('#code-input'); if (inp) { inp.value = ''; inp.focus() }
      }
      return
    }
    if (st.phase === 'failed') {
      closeCode(false)
      alert('验证失败，连接已中断')
    }
  }, 700)
}

function stopCodePoll() {
  if (state.code && state.code.pollTimer) { clearInterval(state.code.pollTimer); state.code.pollTimer = null }
}

function dismissCode() {
  const c = state.code
  if (c) state.codeDismissed[c.id] = c.kind
  closeCode(false)
}

function closeCode(success) {
  stopCodePoll()
  const c = state.code
  state.code = null
  const root = $('#modal-root')
  if (root) root.innerHTML = ''
  if (success && c) delete state.codeDismissed[c.id]
  if (success) { refreshServers().then(() => paint()) }
}

// ==================== 路由表 ====================

async function refreshRoutes() {
  try { state.routes = (await RouteTable()) || [] } catch (e) { state.routes = [] }
}

function phaseDot(phase) {
  const p = PHASE[phase] || PHASE.stopped
  return p.dot
}

function paintRoutes(root) {
  if (!root.querySelector('#route-list')) {
    root.innerHTML = `
      <div class="route-toolbar">
        <input id="route-search" class="route-search" type="text" placeholder="搜索目标 / 节点 / 协议 / 端口…" value="${esc(state.routeSearch)}" />
        <label class="route-toggle"><input id="route-only-conflict" type="checkbox" ${state.routeOnlyConflict ? 'checked' : ''}/> 只看冲突项</label>
        <span class="route-summary" id="route-summary"></span>
      </div>
      <div id="route-list"></div>`
    const si = root.querySelector('#route-search')
    si.oninput = () => { state.routeSearch = si.value; paintRouteList() }
    const cb = root.querySelector('#route-only-conflict')
    cb.onchange = () => { state.routeOnlyConflict = cb.checked; paintRouteList() }
  }
  refreshRoutes().then(paintRouteList)
}

function paintRouteList() {
  const list = $('#route-list')
  if (!list) return
  const q = (state.routeSearch || '').trim().toLowerCase()
  const onlyC = state.routeOnlyConflict
  let total = 0, conflicts = 0, shown = 0
  let rows = ''
  for (const node of state.routes) {
    for (const r of node.routes) {
      total++
      if (r.conflict) conflicts++
      if (onlyC && !r.conflict) continue
      const hay = `${node.name} ${node.host} ${r.target} ${r.type} ${r.protocol} ${r.portMin}-${r.portMax}`.toLowerCase()
      if (q && hay.indexOf(q) < 0) continue
      shown++
      const port = r.portMin === r.portMax ? `${r.portMin}` : `${r.portMin}-${r.portMax}`
      const proto = (r.protocol || '').toUpperCase()
      const conflictCell = r.conflict
        ? `<span class="route-conflict">冲突</span>${(r.conflictWith && r.conflictWith.length) ? `<span class="route-conflict-with">与 ${esc(r.conflictWith.join('、'))} 冲突</span>` : ''}`
        : ''
      rows += `<tr class="${r.conflict ? 'conflict' : ''}">
        <td><span class="route-type t-${esc(r.type)}">${esc(r.type)}</span></td>
        <td class="route-target">${esc(r.target)}</td>
        <td>${esc(proto)}</td>
        <td class="route-port">${esc(port)}</td>
        <td class="route-hop" title="${esc(node.name + ' · ' + node.host)}"><span class="dot ${phaseDot(node.phase)}"></span>${esc(node.name)}</td>
        <td>${conflictCell}</td>
      </tr>`
    }
  }
  const sum = $('#route-summary')
  if (sum) sum.textContent = `共 ${total} 条 · 冲突 ${conflicts} 条 · 显示 ${shown} 条`

  if (!rows) {
    const msg = total === 0 ? '暂无路由数据（连接节点后自动同步）' : '无匹配项'
    list.innerHTML = `<div class="card route-card"><div class="route-empty">${msg}</div></div>`
    return
  }
  list.innerHTML = `<div class="card route-card">
    <table class="route-table">
      <thead><tr><th>类型</th><th>目标</th><th>协议</th><th>端口</th><th>下一跳</th><th>冲突</th></tr></thead>
      <tbody>${rows}</tbody>
    </table>
  </div>`
}
