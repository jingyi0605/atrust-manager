// 「工作台」——模拟 aTrust 客户端工作台，汇集所有已拨号（running）零信任节点
// 下发的资源，点击资源卡片即可通过对应节点的 HTTP 代理在浏览器中打开。
import { Workbench, OpenResource, EnsureForward } from '../wailsjs/go/backend/App'

const esc = (s) => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]))

const st = {
  data: { nodes: [], resources: [], connectingCount: 0, configuredCount: 0 },
  search: '',
  nodeFilter: 'all',
  mode: 'proxy',   // proxy | direct
  root: null,
  loaded: false,
  busy: false
}

const KIND_LABEL = { domain: '域名', ip: 'IP', cidr: '网段', range: '地址段' }

const ICONS = {
  domain: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c2.6 2.7 2.6 15.3 0 18M12 3c-2.6 2.7-2.6 15.3 0 18"/></svg>',
  ip: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><rect x="3" y="4" width="18" height="7" rx="1.6"/><rect x="3" y="14" width="18" height="7" rx="1.6"/><path d="M7 7.5h.01M7 17.5h.01"/></svg>',
  cidr: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><circle cx="6" cy="6" r="2.4"/><circle cx="18" cy="6" r="2.4"/><circle cx="12" cy="18" r="2.4"/><path d="M8 7.6l2.6 8.2M16 7.6l-2.6 8.2M8.4 6h7.2"/></svg>',
  range: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><path d="M4 7h16M4 12h16M4 17h16"/><circle cx="8" cy="7" r="1.4"/><circle cx="15" cy="12" r="1.4"/><circle cx="10" cy="17" r="1.4"/></svg>'
}

export function setWorkbenchData(data) {
  st.data = normalizeData(data)
  st.loaded = true
}

function normalizeData(d) {
  d = d || {}
  return {
    nodes: Array.isArray(d.nodes) ? d.nodes : [],
    resources: Array.isArray(d.resources) ? d.resources : [],
    connectingCount: d.connectingCount || 0,
    configuredCount: d.configuredCount || 0,
    generatedAt: d.generatedAt || 0
  }
}

export async function refreshWorkbench() {
  try {
    st.data = normalizeData(await Workbench())
  } catch (e) {
    st.data = normalizeData({})
  }
  st.loaded = true
  return st.data
}

export function mountWorkbench(root) {
  st.root = root
  root.innerHTML = shellHtml()
  bindShell(root)
  paintWorkbenchList()
}

// 供预览页面使用：不依赖 Wails 运行时，直接注入数据并挂载
export function renderWorkbenchPreview(root, data) {
  setWorkbenchData(data)
  mountWorkbench(root)
}

export function repaintWorkbench() {
  if (!st.root) return
  paintWorkbenchList()
}

function shellHtml() {
  return `
  <div class="wb">
    <div class="wb-hero">
      <div class="wb-hero-main">
        <div class="wb-hero-title">工作台<span class="wb-hero-badge">零信任资源</span></div>
        <div class="wb-hero-desc">这里汇集所有已拨号节点下发的应用与资源，点击卡片即可通过节点代理在浏览器中打开。</div>
      </div>
      <div class="wb-stats" id="wb-stats"></div>
    </div>
    <div class="wb-toolbar">
      <div class="wb-filters" id="wb-filters"></div>
      <div class="wb-tools">
        <input id="wb-search" class="wb-search" type="text" spellcheck="false"
               placeholder="搜索资源 / 节点 / 地址 / 端口…" value="${esc(st.search)}" />
        <label class="wb-mode" title="开启后会用独立的 Edge/Chrome 实例，并指定该节点的 HTTP 代理，确保流量经过零信任隧道">
          <input type="checkbox" id="wb-mode-toggle" ${st.mode === 'proxy' ? 'checked' : ''} />
          <span>经节点代理打开</span>
        </label>
        <button type="button" class="btn ghost sm" id="wb-refresh" title="刷新资源">刷新</button>
      </div>
    </div>
    <div id="wb-list" class="wb-list"></div>
    <div class="wb-toast" id="wb-toast"></div>
  </div>`
}

function bindShell(root) {
  const search = root.querySelector('#wb-search')
  search.addEventListener('input', () => { st.search = search.value; paintWorkbenchList() })

  const mode = root.querySelector('#wb-mode-toggle')
  mode.addEventListener('change', () => {
    st.mode = mode.checked ? 'proxy' : 'direct'
    toast(st.mode === 'proxy' ? '已切换：经节点代理打开' : '已切换：使用系统默认浏览器直接打开', 'info')
  })

  const refresh = root.querySelector('#wb-refresh')
  refresh.addEventListener('click', async () => {
    refresh.disabled = true
    refresh.textContent = '刷新中…'
    await refreshWorkbench()
    paintWorkbenchList()
    refresh.disabled = false
    refresh.textContent = '刷新'
  })

  const filters = root.querySelector('#wb-filters')
  filters.addEventListener('click', e => {
    const b = e.target.closest('button[data-node]')
    if (!b) return
    st.nodeFilter = b.dataset.node
    paintWorkbenchList()
  })

  const list = root.querySelector('#wb-list')
  list.addEventListener('click', e => {
    const copyBtn = e.target.closest('[data-copy]')
    if (copyBtn) {
      e.stopPropagation()
      const url = copyBtn.dataset.copy
      if (navigator.clipboard) navigator.clipboard.writeText(url)
      toast('已复制链接', 'info')
      return
    }
    const fwdBtn = e.target.closest('[data-fwd]')
    if (fwdBtn) {
      e.stopPropagation()
      const item = st.data.resources.find(r => r.id === fwdBtn.dataset.fwd)
      if (item) createQuickForward(item)
      return
    }
    const card = e.target.closest('.wb-card')
    if (!card) return
    const item = st.data.resources.find(r => r.id === card.dataset.id)
    if (!item) return
    if (!item.openable) { toast(item.note || '该资源无法在浏览器中打开', 'warn'); return }
    openResource(item)
  })
}

async function createQuickForward(item) {
  if (st.busy) return
  st.busy = true
  try {
    const target = `${item.host}:${item.portMin}`
    const view = await EnsureForward(item.nodeId, target, '', '')
    const addr = view?.runtime?.listenAddr || ''
    if (addr && navigator.clipboard) {
      navigator.clipboard.writeText(addr).catch(() => {})
    }
    toast(`TCP 转发已就绪：${addr} → ${target}（已复制本地地址）`, 'ok')
  } catch (e) {
    toast('创建 TCP 转发失败：' + (e?.message || e), 'err')
  } finally {
    st.busy = false
  }
}

async function openResource(item) {
  if (st.busy) return
  st.busy = true
  try {
    await OpenResource(item.url, item.nodeId, st.mode === 'proxy')
    toast(`已通过「${item.nodeName}」打开 ${item.url}`, 'ok')
  } catch (e) {
    toast('打开失败：' + (e?.message || e), 'err')
  } finally {
    st.busy = false
  }
}

function toast(msg, type) {
  const root = st.root
  if (!root) return
  const el = root.querySelector('#wb-toast')
  if (!el) return
  el.textContent = msg
  el.className = 'wb-toast show ' + (type || 'info')
  clearTimeout(toast._t)
  toast._t = setTimeout(() => { el.className = 'wb-toast' }, 3200)
}

function matchSearch(item, node, q) {
  if (!q) return true
  const hay = [node.name, node.host, item.target, item.host, item.kind, item.protocol,
    item.portMin, item.portMax, item.url, item.note].join(' ').toLowerCase()
  return hay.indexOf(q) >= 0
}

function paintWorkbenchList() {
  const root = st.root
  if (!root) return
  paintStats(root)
  paintFilters(root)

  const list = root.querySelector('#wb-list')
  if (!list) return

  const nodes = st.data.nodes || []
  if (!nodes.length) {
    list.innerHTML = emptyHtml()
    return
  }

  const q = (st.search || '').trim().toLowerCase()
  const nodeOrder = new Map(nodes.map((n, i) => [n.id, i]))
  const resources = (st.data.resources || []).filter(r => st.nodeFilter === 'all' || r.nodeId === st.nodeFilter)

  // 按节点分组
  const groups = new Map()
  for (const r of resources) {
    const node = nodes.find(n => n.id === r.nodeId) || { id: r.nodeId, name: r.nodeName, host: '', phase: 'running' }
    if (!matchSearch(r, node, q)) continue
    if (!groups.has(r.nodeId)) groups.set(r.nodeId, [])
    groups.get(r.nodeId).push(r)
  }

  const visibleNodes = nodes.filter(n => st.nodeFilter === 'all' || n.id === st.nodeFilter)
    .sort((a, b) => (nodeOrder.get(a.id) || 0) - (nodeOrder.get(b.id) || 0))

  let html = ''
  let anyShown = false
  for (const node of visibleNodes) {
    const items = groups.get(node.id) || []
    if (!items.length && q) continue
    anyShown = true
    html += renderNodeSection(node, items)
  }

  if (!anyShown) {
    list.innerHTML = `<div class="wb-empty"><div class="wb-empty-ico">⌕</div><div>没有匹配的资源</div><div class="wb-empty-sub">试试其它关键字，或切换到「全部节点」</div></div>`
    return
  }
  list.innerHTML = html
}

function renderNodeSection(node, items) {
  const openable = items.filter(r => r.openable)
  const others = items.filter(r => !r.openable)
  const cards = openable.map(r => renderCard(r, node)).join('')
  const otherHtml = others.length ? renderOthers(others) : ''
  const emptyHint = items.length === 0
    ? `<div class="wb-node-empty">该节点暂未上报资源${node.phase !== 'running' ? '（当前状态：' + esc(node.phase) + '）' : '，稍候会自动同步'}</div>`
    : ''
  return `
  <section class="wb-node">
    <div class="wb-node-head">
      <div class="wb-node-name"><span class="dot ${node.phase === 'running' ? 'ok' : 'off'}"></span>${esc(node.name)}
        <span class="wb-node-host">${esc(node.host || '')}</span>
      </div>
      <div class="wb-node-count">${items.length} 项资源</div>
    </div>
    <div class="wb-grid">${cards || emptyHint}</div>
    ${otherHtml}
  </section>`
}

function renderCard(r, node) {
  const title = r.kind === 'domain' || r.kind === 'ip' ? r.host : r.target
  const subtitle = r.url || r.note || ''
  const port = r.portMin === r.portMax ? `${r.portMin}` : `${r.portMin}-${r.portMax}`
  const disabled = r.openable ? '' : ' wb-card-off'
  const noteAttr = r.openable ? `title="点击打开 ${esc(r.url)}"` : `title="${esc(r.note || '')}"`
  return `
  <div class="wb-card${disabled}" data-id="${esc(r.id)}" role="button" tabindex="0" ${noteAttr}>
    <div class="wb-card-top">
      <div class="wb-ico t-${esc(r.kind)}">${ICONS[r.kind] || ICONS.ip}</div>
      <div class="wb-card-titlewrap">
        <div class="wb-card-name">${esc(title)}</div>
        <div class="wb-card-url">${esc(subtitle)}</div>
      </div>
    </div>
    <div class="wb-card-meta">
      <span class="wb-pill t-${esc(r.kind)}">${esc(KIND_LABEL[r.kind] || r.kind)}</span>
      <span class="wb-pill">${esc((r.protocol || '').toUpperCase() || 'TCP')}</span>
      <span class="wb-pill">端口 ${esc(port)}</span>
      <span class="wb-card-spacer"></span>
      ${r.openable
        ? `<span class="wb-card-open">打开 ↗</span><button class="wb-copy" data-copy="${esc(r.url)}" title="复制链接">⧉</button>`
        : `<span class="wb-card-off-tag">不可直接打开</span>`}
    </div>
    <div class="wb-card-node"><span class="dot ok"></span>${esc(node.name)}</div>
  </div>`
}

function renderOthers(others) {
  const chips = others.map(r => {
    const port = r.portMin === r.portMax ? `${r.portMin}` : `${r.portMin}-${r.portMax}`
    const canFwd = (r.kind === 'ip' || r.kind === 'domain') && r.host && r.portMin > 0 && r.portMin === r.portMax && (r.protocol || 'tcp').toLowerCase() !== 'udp'
    const fwdBtn = canFwd
      ? ` <button type="button" class="wb-copy" style="width:auto;padding:0 6px;font-size:10.5px;color:#93c5fd" data-fwd="${esc(r.id)}" title="为 ${esc(r.host)}:${r.portMin} 创建本地 TCP 转发">+转发</button>`
      : ''
    return `<span class="wb-other" title="${esc(r.note || '')}"><span class="wb-other-dot"></span>${esc(r.target)}<span class="wb-other-meta">${esc((r.protocol || '').toUpperCase())}·${esc(port)}</span>${fwdBtn}</span>`
  }).join('')
  return `<details class="wb-more"><summary>另有 ${others.length} 项网段 / 非 Web 资源</summary><div class="wb-other-list">${chips}</div></details>`
}

function paintStats(root) {
  const box = root.querySelector('#wb-stats')
  if (!box) return
  const nodes = st.data.nodes || []
  const resources = st.data.resources || []
  const openable = resources.filter(r => r.openable).length
  const offline = Math.max(0, (st.data.configuredCount || 0) - nodes.length)
  const chip = (label, val, cls) => `<div class="wb-stat ${cls || ''}"><div class="wb-stat-val">${esc(val)}</div><div class="wb-stat-label">${esc(label)}</div></div>`
  box.innerHTML = [
    chip('已拨号节点', nodes.length, 'accent'),
    chip('资源总数', resources.length, ''),
    chip('可直接打开', openable, 'ok'),
    offline > 0 ? chip('未连接节点', offline, 'muted') : ''
  ].join('')
}

function paintFilters(root) {
  const box = root.querySelector('#wb-filters')
  if (!box) return
  const nodes = st.data.nodes || []
  const counts = new Map()
  for (const r of st.data.resources || []) counts.set(r.nodeId, (counts.get(r.nodeId) || 0) + 1)
  const total = (st.data.resources || []).length
  const btn = (id, label, n, active) => `<button type="button" class="wb-filter${active ? ' active' : ''}" data-node="${esc(id)}">${esc(label)}<span class="wb-filter-n">${n}</span></button>`
  let html = btn('all', '全部', total, st.nodeFilter === 'all')
  for (const n of nodes) html += btn(n.id, n.name, counts.get(n.id) || 0, st.nodeFilter === n.id)
  box.innerHTML = html
}

function emptyHtml() {
  const configured = st.data.configuredCount || 0
  const connecting = st.data.connectingCount || 0
  let sub = '请先在「服务器」页面连接一个零信任节点'
  if (configured === 0) sub = '还没有配置服务器，请先在「服务器」页面添加并连接节点'
  else if (connecting > 0) sub = `有 ${connecting} 个节点正在连接/验证，连接成功后资源会自动出现在这里`
  return `<div class="wb-empty">
    <div class="wb-empty-ico">☁</div>
    <div class="wb-empty-title">暂无已拨号的零信任节点</div>
    <div class="wb-empty-sub">${esc(sub)}</div>
  </div>`
}
