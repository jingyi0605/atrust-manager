// Generic TCP port forwarding view (SSH / RDP / MySQL / PostgreSQL / Redis / VNC / any TCP).
import {
  ListForwards, AddForward, UpdateForward, DeleteForward, StartForward, StopForward
} from '../wailsjs/go/backend/App'

const esc = (s) => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]))
const h = (html) => { const t = document.createElement('template'); t.innerHTML = html.trim(); return t.content.firstElementChild }

const PROTO_PRESETS = [
  { id: 'ssh', label: 'SSH (22)', port: 22 },
  { id: 'rdp', label: 'RDP (3389)', port: 3389 },
  { id: 'mysql', label: 'MySQL (3306)', port: 3306 },
  { id: 'postgres', label: 'PostgreSQL (5432)', port: 5432 },
  { id: 'redis', label: 'Redis (6379)', port: 6379 },
  { id: 'vnc', label: 'VNC (5900)', port: 5900 },
  { id: 'tcp', label: '通用 TCP', port: 0 }
]

const fwState = {
  items: [],
  busy: {}
}

export async function refreshForwards() {
  try {
    fwState.items = (await ListForwards()) || []
  } catch (e) {
    fwState.items = []
  }
  return fwState.items
}

function fmtBytes(n) {
  n = Number(n || 0)
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`
  return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`
}

function quickCommand(cfg, rt) {
  const addr = rt.listenAddr || `${cfg.listenHost || '127.0.0.1'}:${cfg.listenPort}`
  const idx = addr.lastIndexOf(':')
  const host = idx > 0 ? addr.slice(0, idx) : '127.0.0.1'
  const port = idx > 0 ? addr.slice(idx + 1) : String(cfg.listenPort || '')
  if (cfg.protocol === 'ssh') return { label: '复制 SSH 命令', text: `ssh -p ${port} ${host}` }
  if (cfg.protocol === 'rdp') return { label: '复制 RDP 地址', text: addr }
  return { label: '复制本地地址', text: addr }
}

export function paintForwards(root, { getServers, onChanged }) {
  if (!fwState.items.length) {
    root.innerHTML = `
      <div class="banner">
        <div style="font-size:24px">⇄</div>
        <div>
          <div class="t">通用 TCP 端口转发（支持 SSH / RDP / 数据库等任意 TCP 协议）</div>
          <div class="d">将内网目标 host:port 映射到本机 127.0.0.1:本地端口，经指定节点的零信任隧道透明转发，无需客户端原生支持 SOCKS5。</div>
        </div>
      </div>
      <div class="empty">
        <div class="big">⇄</div>
        <div>还没有配置 TCP 转发规则</div>
        <div style="font-size:12px;margin-top:8px">点击右上角「+ 添加转发」，或在「工作台」的非 Web 资源中一键创建</div>
      </div>`
    return
  }

  const wrap = h('<div></div>')
  wrap.appendChild(h(`
    <div class="banner">
      <div style="font-size:24px">⇄</div>
      <div>
        <div class="t">通用 TCP 端口转发（SSH / RDP / MySQL / 任意 TCP）</div>
        <div class="d">直接用 SSH、Remmina/mstsc（RDP）、DB 客户端连接对应的本地端口即可自动走零信任隧道。</div>
      </div>
    </div>`))

  const grid = h('<div class="grid"></div>')
  for (const item of fwState.items) {
    const { config: c, runtime: r } = item
    const busy = !!fwState.busy[c.id]
    const dot = r.running ? (r.serverPhase === 'running' ? 'ok' : 'warn') : 'off'
    const badgeCls = r.running ? (r.serverPhase === 'running' ? 'run' : 'warn') : 'off'
    const badgeText = r.running ? (r.serverPhase === 'running' ? '监听中' : '等待节点连接') : '已停止'
    const qcmd = quickCommand(c, r)
    const card = h(`
      <div class="card">
        <div class="card-head">
          <div>
            <div class="card-title">
              <span class="dot ${dot}"></span>
              ${esc(c.name)}
              <span class="wb-pill t-cidr">${esc((c.protocol || 'tcp').toUpperCase())}</span>
            </div>
            <div class="card-host">${esc(r.listenAddr)} → ${esc(c.target)}</div>
          </div>
          <span class="badge ${badgeCls}">${badgeText}</span>
        </div>
        <div class="meta">
          <div><div class="k">所属节点</div><div class="v">${esc(r.serverName || c.serverId)} <span style="color:${r.serverPhase === 'running' ? '#4ade80' : '#94a3b8'}">(${esc(r.serverPhase || 'unknown')})</span></div></div>
          <div><div class="k">连接数（活跃 / 累计）</div><div class="v">${r.activeConns || 0} / ${r.totalConns || 0}</div></div>
          <div><div class="k">上行 / 下行</div><div class="v">${fmtBytes(r.bytesOut)} / ${fmtBytes(r.bytesIn)}</div></div>
          <div><div class="k">启动时自动开启</div><div class="v">${c.autoStart ? '是' : '否'}</div></div>
        </div>
        ${r.lastError ? `<div class="hint" style="color:#f87171;margin-bottom:12px">${esc(r.lastError)}</div>` : ''}
        <div class="card-actions">
          ${r.running
            ? `<button class="btn danger sm" data-act="stop" ${busy ? 'disabled' : ''}>停止</button>`
            : `<button class="btn ok sm" data-act="start" ${busy ? 'disabled' : ''}>启动</button>`}
          <button class="btn ghost sm" data-act="copy">${esc(qcmd.label)}</button>
          <button class="btn ghost sm" data-act="edit">编辑</button>
          <button class="btn danger sm" data-act="delete">删除</button>
        </div>
      </div>`)

    card.querySelectorAll('[data-act]').forEach(btn => {
      btn.onclick = async () => {
        const act = btn.dataset.act
        if (act === 'copy') {
          if (navigator.clipboard) await navigator.clipboard.writeText(qcmd.text)
          const old = btn.textContent
          btn.textContent = '已复制 ✓'
          setTimeout(() => { btn.textContent = old }, 1400)
          return
        }
        if (act === 'edit') {
          openForwardModal(c, { getServers, onChanged })
          return
        }
        if (act === 'delete') {
          if (!confirm(`确定删除转发「${c.name}」？`)) return
          await DeleteForward(c.id)
          await refreshForwards()
          onChanged()
          return
        }
        fwState.busy[c.id] = true
        btn.disabled = true
        try {
          if (act === 'start') await StartForward(c.id)
          else await StopForward(c.id)
        } catch (e) {
          alert('操作失败: ' + (e?.message || e))
        } finally {
          fwState.busy[c.id] = false
          await refreshForwards()
          onChanged()
        }
      }
    })
    grid.appendChild(card)
  }
  wrap.appendChild(grid)
  root.innerHTML = ''
  root.appendChild(wrap)
}

export function openForwardModal(cfg, { getServers, onChanged }) {
  const servers = getServers() || []
  if (!servers.length) {
    alert('请先在「服务器」页面添加至少一个 aTrust 节点')
    return
  }
  const isNew = !cfg
  const runningSrv = servers.find(s => s.runtime && s.runtime.phase === 'running')
  const defaultSrvId = (cfg && cfg.serverId) || (runningSrv ? runningSrv.config.id : servers[0].config.id)
  const c = cfg ? { ...cfg } : {
    name: '',
    serverId: defaultSrvId,
    listenHost: '127.0.0.1',
    listenPort: 0,
    target: '',
    protocol: 'ssh',
    autoStart: true,
    enabled: true
  }

  const root = document.querySelector('#modal-root')
  const serverOpts = servers.map(s =>
    `<option value="${esc(s.config.id)}" ${s.config.id === c.serverId ? 'selected' : ''}>${esc(s.config.name)}${s.runtime && s.runtime.phase === 'running' ? '（已连接）' : '（未连接）'}</option>`
  ).join('')
  const protoOpts = PROTO_PRESETS.map(p =>
    `<option value="${p.id}" ${p.id === (c.protocol || 'tcp') ? 'selected' : ''}>${esc(p.label)}</option>`
  ).join('')

  root.innerHTML = `
  <div class="modal-bg">
    <div class="modal">
      <div class="modal-head"><h3>${isNew ? '添加 TCP 端口转发' : '编辑 TCP 端口转发'}</h3><button class="close">×</button></div>
      <div class="modal-body">
        <div class="row2">
          <div class="field"><label>所属 aTrust 节点</label><select id="fw-server">${serverOpts}</select></div>
          <div class="field"><label>协议类型</label><select id="fw-proto">${protoOpts}</select></div>
        </div>
        <div class="row2">
          <div class="field"><label>名称（可留空自动生成）</label><input id="fw-name" value="${esc(c.name)}" placeholder="如 生产堡垒机 SSH / 办公机 RDP"></div>
          <div class="field"><label>目标内网地址（host:port）</label><input id="fw-target" value="${esc(c.target)}" placeholder="10.10.1.10:22 或 10.0.0.5:3389"></div>
        </div>
        <div class="row2">
          <div class="field"><label>本地监听地址</label><input id="fw-lhost" value="${esc(c.listenHost || '127.0.0.1')}" placeholder="127.0.0.1"></div>
          <div class="field"><label>本地端口（0 = 自动分配）</label><input id="fw-lport" type="number" value="${c.listenPort || 0}"></div>
        </div>
        <div class="field" style="display:flex;align-items:center;gap:9px">
          <input id="fw-auto" type="checkbox" style="width:16px;height:16px" ${c.autoStart ? 'checked' : ''}>
          <label style="margin:0;font-size:13px;color:var(--text)">启动程序时自动开启此转发</label>
        </div>
      </div>
      <div class="modal-foot">
        <button class="btn ghost" id="fw-cancel">取消</button>
        <button class="btn primary" id="fw-save">${isNew ? '保存并启动' : '保存'}</button>
      </div>
    </div>
  </div>`

  const close = () => { root.innerHTML = '' }
  root.querySelector('.close').onclick = close
  root.querySelector('#fw-cancel').onclick = close
  root.querySelector('.modal-bg').onclick = e => { if (e.target.classList.contains('modal-bg')) close() }

  root.querySelector('#fw-save').onclick = async () => {
    const target = root.querySelector('#fw-target').value.trim()
    if (!target) { alert('请填写目标内网地址（host:port）'); return }
    const next = {
      ...c,
      serverId: root.querySelector('#fw-server').value,
      protocol: root.querySelector('#fw-proto').value,
      name: root.querySelector('#fw-name').value.trim(),
      target,
      listenHost: root.querySelector('#fw-lhost').value.trim() || '127.0.0.1',
      listenPort: +root.querySelector('#fw-lport').value || 0,
      autoStart: root.querySelector('#fw-auto').checked,
      enabled: true
    }
    try {
      if (isNew) {
        const added = await AddForward(next)
        await StartForward(added.id)
      } else {
        await UpdateForward(next)
      }
      close()
      await refreshForwards()
      onChanged()
    } catch (e) {
      alert('保存失败: ' + (e?.message || e))
    }
  }
}
