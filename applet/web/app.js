'use strict'
const $ = id => document.getElementById(id)
const field = key => $('editor').elements.namedItem(key)
// The host can open the same editor for one MAC. The fragment stays local
// to the frame and never becomes part of a request URL or an access log.
const target = (new URLSearchParams(location.hash.slice(1)).get('mac') || '').toLowerCase()
const focused = /^(?:[0-9a-f]{2}:){5}[0-9a-f]{2}$/.test(target)
if (focused) document.documentElement.dataset.device = '1'
const node = (tag, text) => {
  const el = document.createElement(tag)
  el.textContent = text
  return el
}
async function api(path, body) {
  const res = await fetch('./api/' + path, body === undefined ? {} : {
    method: 'POST', headers: {'Content-Type':'application/json', ...(path === 'config' && revision ? {'If-Match':revision} : {})}, body: JSON.stringify(body)
  })
  if (!res.ok) throw Error(await res.text())
  return res.json()
}
let config, revision, peers = [], polling = false, dirty = false
const peerName = mac => mac && peers.find(p => p.MAC.toLowerCase() === mac.toLowerCase())?.Name
function showNames() {
  for (const row of $('devices').children) {
    const name = row.querySelector('[data-key=name]')
    if (name) name.placeholder = peerName(row.querySelector('[data-key=mac]').value.trim()) || '自定义名称'
  }
}
function effective() {
  const mode = field('mode').value
  const tcpOnly = mode === 'tcp_only'
  for (const key of ['upload_mbps','download_mbps','headroom_pct','ack_priority','dscp_priority','bulk_demote']) {
    field(key).disabled = tcpOnly
  }
  for (const el of $('devices').querySelectorAll('[data-key]')) {
    const key = el.dataset.key
    el.disabled = (key === 'down_limit_mbps' && mode !== 'both') || (tcpOnly && (key === 'priority' || key === 'up_limit_mbps'))
  }
  if (tcpOnly) {
    $('effective').textContent = '仅限制设备的 TCP 并发，不启用全屋带宽整形。'
    return
  }
  const reserve = field('headroom_pct').value
  const rate = key => +(field(key + '_mbps').value * (100 - reserve) / 100).toFixed(2)
  $('effective').textContent = '按实测带宽预留 ' + reserve + '%，整形上行 ' + rate('upload') +
    (field('mode').value === 'both' ? ' / 下行 ' + rate('download') : '') + ' Mbps。'
}
function device(d) {
  if ($('devices').childElementCount >= 32) return alert('最多 32 条规则')
  const row = node('div','')
  row.className = 'device'
  row.dataset.id = d.id
  const status = node('span','尚未应用')
  status.className = 'rule-state'
  const head = node('div','')
  head.className = 'line'
  const clear = node('button','清空上限')
  clear.type = 'button'
  clear.onclick = () => {
    for (const input of row.querySelectorAll('input[type=number]')) input.value = ''
    $('message').textContent = ''
    dirty = true
  }
  head.append(status,clear)
  row.append(head)
  for (const [key,title] of Object.entries({name:'名称',mac:'MAC 地址',ip:'私网 IPv4（可选）',priority:'优先级',down_limit_mbps:'下载上限 · Mbps',up_limit_mbps:'上传上限 · Mbps',tcp_limit:'TCP 并发上限',enabled:'启用'})) {
    const label = node('label',title)
    if (focused && !key.includes('limit')) continue
    if (focused && key === 'down_limit_mbps' && config.mode !== 'both') continue
    if (focused && key === 'up_limit_mbps' && config.mode === 'tcp_only') continue
    const input = document.createElement(key === 'priority' ? 'select' : 'input')
    input.dataset.key = key
    if (key === 'priority') for (const [v,t] of Object.entries({high:'高',normal:'中',low:'低'})) input.add(new Option(t,v))
    if (key.includes('limit')) Object.assign(input,{type:'number',min:0,max:key === 'tcp_limit' ? 65535 : 2500,step:1,placeholder:'不限'})
    if (key === 'ip') input.placeholder = '按 MAC 自动匹配'
    if (key === 'mac') input.placeholder = '留空仅按 IP 限速'
    if (key === 'enabled') Object.assign(input,{type:'checkbox',checked:d[key]})
    else input.value = d[key] || ''
    label.append(input)
    row.append(label)
  }
  $('devices').append(row)
  if (focused) {
    row.append(node('small', config.mode === 'tcp_only' ? '仅限连接数。' :
      (config.mode === 'both' ? '上下行模式。' : '仅限上传。') + '带宽上限 1–2500 Mbps，硬件加速可能绕过限速。'))
    return
  }
  const del = node('button','移除')
  del.type = 'button'
  del.onclick = () => { row.remove(); dirty = true }
  const last = node('div','')
  last.append(row.lastElementChild,del)
  last.className = 'device-actions'
  row.append(last)
  if ((parseInt((d.mac || '').slice(0,2),16) & 2) !== 0) row.append(node('small','此设备可能使用随机 MAC，更换地址后需重新设置。'))
}
function fill(s) {
  const c = s.config
  revision = s.limits.revision
  dirty = false
  config = c
  for (const [key,v] of Object.entries(c)) {
    if (key !== 'devices') field(key)[typeof v === 'boolean' ? 'checked' : 'value'] = v
  }
  $('devices').replaceChildren()
  if (focused) {
    const existing = c.devices?.find(d => d.mac.toLowerCase() === target)
    device(existing || {id: 'mac-' + target.replaceAll(':',''), mac:target})
    $('save').disabled = !c.enabled || existing?.enabled === false
  } else {
    for (const d of c.devices || []) device(d)
  }
  $('controls').disabled = false
  showNames()
  effective()
}
function value(el) {
  return el.type === 'checkbox' ? el.checked : el.type === 'number' ? (el.value === '' ? 0 : el.valueAsNumber) : el.value.trim()
}
function collect() {
  const rows = Array.from($('devices').children,row => {
    const d = {id:row.dataset.id}
    for (const el of row.querySelectorAll('[data-key]')) d[el.dataset.key] = value(el)
    return d
  })
  if (!focused) {
    const c = {devices:rows}
    for (const key in config) if (key !== 'devices') c[key] = value(field(key))
    return c
  }
  const devices = [...(config.devices || [])]
  const idx = devices.findIndex(d => d.mac.toLowerCase() === target)
  const rule = {mac:target,priority:'normal',enabled:true,...devices[idx],...rows[0]}
  if (!rule.enabled || !config.enabled) throw Error('请先在智能流控中启用此规则。')
  if (!rule.tcp_limit && !rule.up_limit_mbps && !rule.down_limit_mbps &&
      rule.id === 'mac-' + target.replaceAll(':','') && rule.priority === 'normal' && !rule.name && !rule.ip) {
    if (idx >= 0) devices.splice(idx,1)
  } else if (idx < 0) devices.push(rule)
  else devices[idx] = rule
  return {...config,devices}
}
async function online() {
  try {
    const selected = peers[$('online').value]?.MAC
    peers = await api('devices')
    $('online').replaceChildren(new Option('手动填写',''))
    peers.forEach((d,i) => {
      const label = [d.Name,d.IP,d.MAC].filter(Boolean).join(' · ')
      $('online').add(new Option(label, i, false, d.MAC === selected))
    })
    showNames()
  } catch(e) { $('message').textContent = e.message }
}
$('refresh').onclick = online
$('add').onclick = () => {
  const d = peers[$('online').value] || {}
  const existing = d.MAC && Array.from($('devices').querySelectorAll('[data-key=mac]')).find(el => el.value.toLowerCase() === d.MAC.toLowerCase())
  if (existing) {
    existing.focus()
    $('message').textContent = '此 MAC 已有规则，请直接编辑。'
    return
  }
  device({id:Date.now().toString(36),mac:d.MAC,priority:'normal',enabled:true})
  showNames()
  dirty = true
  effective()
  $('devices').lastElementChild?.querySelector('input')?.focus()
}
$('editor').oninput = e => {
  dirty = true
  $('message').textContent = ''
  if (e.target.dataset.key === 'mac') showNames()
  effective()
}
for (const b of document.querySelectorAll('[data-scene]')) b.onclick = () => {
  const scene = b.dataset.scene
  dirty = true
  field('mode').value = scene === 'game' ? 'upload_only' : 'both'
  field('headroom_pct').value = scene === 'game' ? 12 : 10
  field('ack_priority').checked = field('bulk_demote').checked = true
  field('dscp_priority').checked = scene !== 'bulk'
  $('message').textContent = scene === 'bulk' ? '请将下载机设为低优先级后保存' : '请核对带宽并保存'
  effective()
}
async function change(path, data) {
  $('save').disabled = true
  $('flush').disabled = true
  $('message').textContent = '处理中…'
  try {
    const receipt = await api(path,data)
    fill(await api('state'))
    $('message').textContent = path === 'flush' ? '本次运行已停用，永久关闭请再保存' :
      receipt === true ? '已保存' : '配置已保存，部分规则尚未生效，请检查运行状态。'
    if (focused) window.ZTEPlusSDK?.toast($('message').textContent,receipt === true ? 'ok' : 'warn')
    await poll()
  } catch(e) { $('message').textContent = e.message }
  finally {
    $('save').disabled = focused && !config?.enabled
    $('flush').disabled = false
  }
}
$('editor').onsubmit = e => {
  e.preventDefault()
  try {
    const next = collect()
    if (focused && !dirty) return
    change('config',next)
  } catch (err) { $('message').textContent = err.message }
}
$('reload').onclick = () => { dirty = false; config = null; $('message').textContent = ''; $('controls').disabled = true; poll() }
$('flush').onclick = () => change('flush',{})
$('test').onclick = async () => {
  $('test').disabled = true
  $('result').textContent = '测量中…'
  try {
    const r = await api('latency-test',{target:$('target').value})
    $('result').textContent = r.Count + '/6 成功 · ' + ['最低','平均','最高','抖动'].map((s,i) => s + ' ' + r[['Min','Avg','Max','Jitter'][i]].toFixed(1) + ' ms').join(' · ')
  } catch(e) { $('result').textContent = e.message }
  finally { $('test').disabled = false }
}
async function poll() {
  if (document.hidden || polling) return
  polling = true
  try {
    let s = focused && config ? {limits:await api('limits'),config} : await api('state')
    if (!config || (!dirty && revision !== s.limits.revision)) {
      if (!s.interfaces) s = await api('state')
      fill(s)
      if (!focused) online()
    }
    const stale = dirty && revision !== s.limits.revision
    $('reload').hidden = !stale
    $('error').textContent = s.error || s.limits.tcp_error || (stale ? '其他窗口已修改配置，请重新读取后编辑。' : '')
    for (const row of $('devices').children) {
      const applied = s.limits.devices.find(d => d.id === row.dataset.id)
      const el = row.querySelector('.rule-state')
      const state = applied?.tcp_limit_state
      const count = applied ? 'TCP ' + applied.tcp_active + ' / ' + applied.tcp_limit : ''
      const labels = {inactive:'未启用',waiting:'等待地址确认',unlimited:'TCP 不限',watching:count,limited:count+' · 暂缓新连接',unavailable:'TCP 限制待核对'}
      el.textContent = applied ? [applied.ip,labels[state]].filter(Boolean).join(' · ') :
        (s.config.devices || []).some(d => d.id === row.dataset.id) ? '按 IP 限速' : '尚未应用'
      el.dataset.warn = String(state === 'unavailable' || state === 'limited')
    }
    if (focused) return
    $('interfaces').replaceChildren(...(s.interfaces || []).map(v => new Option(v,v)))
    $('status').textContent = (s.paused ? '已暂停，永久关闭请保存' : s.active ? '运行中' : '未运行') + ' · WAN ' + (s.wan || '未识别') + ' / LAN ' + s.lan
    $('queue-section').hidden = s.config.mode === 'tcp_only'
    const degraded = []
    if (s.config.bulk_demote && !s.caps.Bulk) degraded.push('connbytes 不可用，已跳过')
    if (s.caps.NoLength) degraded.push('length 不可用，已降级')
    if (s.caps.NoDSCP) degraded.push('dscp 不可用，已跳过')
    if (s.caps.NoMAC) degraded.push('mac 不可用，已按 IP 限速')
    if (s.caps.NoMultiport) degraded.push('multiport 不可用，已降级')
    $('caps').textContent = 'FFE ' + s.ffe + (s.active && s.config.mode !== 'tcp_only' ? ' · fq_codel ' + s.caps.FQ + ' 个叶子 · fw ' + (s.caps.All ? 'all' : 'ip') + (degraded.length ? ' · ' + degraded.join(' · ') : '') : '')
    $('queues').replaceChildren()
    for (const q of s.queues) {
      const id = q.ID.split(':')[1]
      const devRule = s.config.devices[id - 100]
      const tag = {1:'总计',2:'总计',5:'内网旁路',10:'高优先',20:'普通',30:'后台'}[id] ||
        devRule?.name || peerName(devRule?.mac) || devRule?.ip || devRule?.mac || '设备'
      const card = node('div',(q.Dev === s.wan ? '↑ ' : '↓ ') + tag + ' · ' + q.ID)
      card.className = 'queue'
      card.append(node('strong',(q.Bps/1e6).toFixed(2) + ' Mbps'),node('small',(q.Bytes/1048576).toFixed(2) + ' MiB · 丢包 ' + q.Drops + ' · 超限 ' + q.Over))
      $('queues').append(card)
    }
    if (!s.queues.length) $('queues').textContent = '暂无队列数据'
  } catch(e) { $('error').textContent = e.message }
  finally { polling = false }
}
document.addEventListener('visibilitychange',poll)
poll()
setInterval(poll,focused ? 5000 : 2000)
