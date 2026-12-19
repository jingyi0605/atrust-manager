// 「网络测试」独立模块（与「运行日志」平级的左侧导航）。
// 支持 telnet / ping / curl，结果展示是否成功以及实际所走的节点。
import { TestNetwork } from '../wailsjs/go/backend/App'

const esc = (s) => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]))

const st = { nodeId: null, method: 'telnet', target: '', insecure: true, running: false, result: null }
let lastRoot = null
let focusWanted = false

const PLACEHOLDERS = {
  telnet: 'host:port，如 10.10.1.10:22',
  ping: 'host[:port]，如 10.10.1.10',
  curl: 'URL，如 https://10.10.1.10/'
}
const HINTS = {
  telnet: 'telnet：经节点对该地址做 TCP 连接测试（必须带端口）。',
  ping: 'ping：TCP 隧道（--tcp-tunnel-mode）不转发 ICMP，这里用 TCP 探测近似判断可达性（可带端口；缺省时依次试 443/80/22）。',
  curl: 'curl：经节点发起 HTTP(S) 请求并显示状态码；内网自签证书请勾选「忽略证书」。'
}

function pickNode(servers) {
  if (st.nodeId && servers.some(s => s.config.id === st.nodeId)) return st.nodeId
  const running = servers.find(s => s.runtime && s.runtime.phase === 'running')
  st.nodeId = (running || servers[0] || {}).config ? (running || servers[0]).config.id : null
  return st.nodeId
}

function currentRoot() { return document.getElementById('test-page') || lastRoot }

function nodeInfoHtml(v) {
  if (!v) return '<span class="test-chip">无节点</span>'
  const r = v.runtime || {}
  const ph = r.phase === 'running' ? '已连接' : (r.phase || '未连接')
  const chips = [
    ['状态', ph],
    ['网关', r.node || '—'],
    ['虚拟IP', r.virtualIP || '—'],
    ['SOCKS5', '127.0.0.1:' + v.config.socksPort],
    ['HTTP', '127.0.0.1:' + v.config.httpPort]
  ]
  return chips.map(([k, val]) => `<span class="test-chip"><b>${esc(k)}</b> ${esc(val)}</span>`).join('')
}

function updateNodeInfo() {
  const root = currentRoot(); if (!root) return
  const info = root.querySelector('#test-node-info'); if (!info) return
  const servers = st._servers || []
  const v = servers.find(s => s.config.id === st.nodeId)
  info.innerHTML = nodeInfoHtml(v)
}

function applyMethod() {
  const root = currentRoot(); if (!root) return
  const input = root.querySelector('#test-target')
  const hint = root.querySelector('#test-hint')
  if (input) input.placeholder = PLACEHOLDERS[st.method] || ''
  if (hint) hint.textContent = HINTS[st.method] || ''
}

function renderResult() {
  const root = currentRoot(); if (!root) return
  const box = root.querySelector('#test-result'); if (!box) return
  if (st.running) {
    box.innerHTML = '<div class="test-running"><span class="test-spin"></span>正在测试…</div>'
    return
  }
  const r = st.result
  if (!r) { box.innerHTML = '<div class="test-empty">选择节点与测试方式，填写目标后点击「运行」。</div>'; return }
  const badge = r.success ? '<span class="badge run">成功</span>' : '<span class="badge err">失败</span>'
  const nodeBits = ['节点 ' + (r.server || '—'), '网关 ' + (r.viaNode || '—'), r.viaHost ? ('经 ' + r.viaHost) : '直连']
  const steps = (r.steps || []).map(s => `<div class="test-step">› ${esc(s)}</div>`).join('')
  const raw = r.raw ? `<pre class="test-raw">${esc(r.raw)}</pre>` : ''
  box.innerHTML = `
    <div class="test-res-head">
      ${badge}
      <span class="test-res-detail">${esc(r.detail || '')}</span>
      <span class="test-res-time">${r.elapsedMs != null ? r.elapsedMs + 'ms' : ''}</span>
    </div>
    <div class="test-res-node">${esc(nodeBits.join(' · '))}</div>
    ${steps ? `<div class="test-steps">${steps}</div>` : ''}
    ${raw}`
}

async function run() {
  if (st.running) return
  const root = currentRoot(); if (!root) return
  const servers = st._servers || []
  const v = servers.find(s => s.config.id === st.nodeId)
  if (!v) { alert('请选择测试节点'); return }
  const target = (st.target || '').trim()
  if (!target) {
    alert('请填写测试目标')
    const inp = root.querySelector('#test-target'); if (inp) inp.focus()
    return
  }
  if (v.runtime && v.runtime.phase !== 'running') {
    if (!confirm('该节点当前未连接，测试很可能失败。仍要运行吗？')) return
  }
  st.running = true
  st.result = null
  renderResult()
  try {
    const r = await TestNetwork({ kind: st.method, target, serverId: st.nodeId, port: 0, timeout: 0, insecure: !!st.insecure })
    st.result = r
  } catch (e) {
    st.result = { success: false, detail: '调用失败：' + (e?.message || e), elapsedMs: 0, steps: [], raw: '', viaHost: '', viaNode: '', server: v.config.name, target }
  } finally {
    st.running = false
    renderResult()
  }
}

// 创建（或重建）「网络测试」整页；状态保存在模块内，重建不会丢失上次结果。
export function createTestPage(ctx) {
  const servers = (ctx && ctx.getServers && ctx.getServers()) || []
  const root = document.createElement('div')
  root.className = 'test-page'
  root.id = 'test-page'
  lastRoot = root
  st._servers = servers

  if (!servers.length) {
    root.innerHTML = '<div class="empty"><div class="big">⇄</div><div>还没有配置服务器</div><div style="font-size:12px;margin-top:8px">请先在「服务器」中添加并连接一个节点</div></div>'
    return root
  }

  const nodeId = pickNode(servers)
  const v = servers.find(s => s.config.id === nodeId) || servers[0]
  const opts = servers.map(s => `<option value="${esc(s.config.id)}" ${s.config.id === nodeId ? 'selected' : ''}>${esc(s.config.name)}${(s.runtime && s.runtime.phase === 'running') ? '' : '（未连接）'}</option>`).join('')

  root.innerHTML = `
    <div class="card test-card">
      <div class="test-head">
        <div class="test-title"><span class="test-ic">⇄</span> 网络测试</div>
        <div class="test-sub">选择节点与测试方式，经该节点的 SOCKS5 代理发出；结果显示「是否成功」与「实际所走节点」。</div>
      </div>
      <div class="test-node-bar">
        <div class="field test-node-field">
          <label>测试节点</label>
          <select id="test-node">${opts}</select>
        </div>
        <div class="test-node-chips" id="test-node-info">${nodeInfoHtml(v)}</div>
      </div>
      <div class="test-controls">
        <div class="seg" id="test-seg">
          <button type="button" data-m="telnet">telnet</button>
          <button type="button" data-m="ping">ping</button>
          <button type="button" data-m="curl">curl</button>
        </div>
        <input id="test-target" class="test-input" spellcheck="false" autocomplete="off" />
        <label class="test-chk" title="仅 curl 生效"><input type="checkbox" id="test-insecure" /> 忽略证书</label>
        <button type="button" class="btn primary" id="test-run">运行</button>
      </div>
      <div class="test-hint" id="test-hint"></div>
      <div class="test-result" id="test-result"></div>
    </div>`

  const seg = root.querySelector('#test-seg')
  const input = root.querySelector('#test-target')
  const insecure = root.querySelector('#test-insecure')
  const nodeSel = root.querySelector('#test-node')

  seg.querySelectorAll('button').forEach(b => b.classList.toggle('active', b.dataset.m === st.method))
  input.value = st.target || ''
  insecure.checked = !!st.insecure

  nodeSel.addEventListener('change', () => {
    st.nodeId = nodeSel.value
    st.result = null
    updateNodeInfo()
    renderResult()
  })
  seg.querySelectorAll('button').forEach(b => {
    b.addEventListener('click', () => {
      st.method = b.dataset.m
      seg.querySelectorAll('button').forEach(x => x.classList.toggle('active', x === b))
      applyMethod()
      st.result = null
      renderResult()
      input.focus()
    })
  })
  input.addEventListener('input', () => { st.target = input.value })
  input.addEventListener('focus', () => { focusWanted = true })
  input.addEventListener('blur', () => { focusWanted = false })
  input.addEventListener('keydown', e => { if (e.key === 'Enter') run() })
  insecure.addEventListener('change', () => { st.insecure = insecure.checked })
  root.querySelector('#test-run').addEventListener('click', () => run())

  applyMethod()
  renderResult()
  if (focusWanted) input.focus()
  return root
}
