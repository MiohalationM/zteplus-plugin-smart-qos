'use strict'
const $ = id => document.getElementById(id)
const field = key => $('editor').elements.namedItem(key)
const node = (tag, text) => {
  const el = document.createElement(tag)
  el.textContent = text
  return el
}
async function api(path, body) {
  const res = await fetch('./api/' + path, body === undefined ? {} : {
    method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify(body)
  })
  if (!res.ok) throw Error(await res.text())
  return res.json()
}
let config, peers = [], polling = false
function effective() {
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
  for (const [key,title] of Object.entries({name:'名称',ip:'私网 IPv4',mac:'MAC（可选）',priority:'优先级',up_limit_mbps:'上限 ↑ Mbps',down_limit_mbps:'上限 ↓ Mbps',enabled:'启用'})) {
    const label = node('label',title)
    const input = document.createElement(key === 'priority' ? 'select' : 'input')
    input.dataset.key = key
    if (key === 'priority') for (const [v,t] of Object.entries({high:'高',normal:'中',low:'低'})) input.add(new Option(t,v))
    if (key.includes('limit')) Object.assign(input,{type:'number',min:0,max:2500,required:true})
    if (key === 'ip') input.required = true
    if (key === 'enabled') Object.assign(input,{type:'checkbox',checked:d[key]})
    else input.value = d[key] || (key.includes('limit') ? 0 : '')
    label.append(input)
    row.append(label)
  }
  const del = node('button','移除')
  del.type = 'button'
  del.onclick = () => row.remove()
  row.append(del)
  $('devices').append(row)
}
function fill(c) {
  config = c
  for (const [key,v] of Object.entries(c)) {
    if (key !== 'devices') field(key)[typeof v === 'boolean' ? 'checked' : 'value'] = v
  }
  $('devices').replaceChildren()
  for (const d of c.devices || []) device(d)
  $('controls').disabled = false
  effective()
}
function value(el) {
  return el.type === 'checkbox' ? el.checked : el.type === 'number' ? el.valueAsNumber : el.value.trim()
}
function collect() {
  const c = {}
  for (const key in config) if (key !== 'devices') c[key] = value(field(key))
  c.devices = Array.from($('devices').children,row => {
    const d = {id:row.dataset.id}
    for (const el of row.querySelectorAll('[data-key]')) d[el.dataset.key] = value(el)
    return d
  })
  return c
}
async function online() {
  try {
    peers = await api('devices')
    $('online').replaceChildren(new Option('手动填写',''))
    peers.forEach((d,i) => $('online').add(new Option(d.IP + ' ' + (d.Name || d.MAC), i)))
  } catch(e) { $('message').textContent = e.message }
}
$('refresh').onclick = online
$('add').onclick = () => {
  const d = peers[$('online').value] || {}
  device({id:Date.now().toString(36),name:d.Name,ip:d.IP,mac:d.MAC,priority:'normal',enabled:true})
}
$('editor').oninput = effective
for (const b of document.querySelectorAll('[data-scene]')) b.onclick = () => {
  const scene = b.dataset.scene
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
    await api(path,data)
    fill((await api('state')).config)
    $('message').textContent = path === 'flush' ? '本次运行已停用，永久关闭请再保存' : '已保存'
    await poll()
  } catch(e) { $('message').textContent = e.message }
  finally {
    $('save').disabled = false
    $('flush').disabled = false
  }
}
$('editor').onsubmit = e => { e.preventDefault(); change('config',collect()) }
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
    const s = await api('state')
    if (!config) { fill(s.config); online() }
    $('interfaces').replaceChildren(...(s.interfaces || []).map(v => new Option(v,v)))
    $('status').textContent = (s.paused ? '已暂停，永久关闭请保存' : s.active ? '运行中' : '未运行') + ' · WAN ' + (s.wan || '未识别') + ' / LAN ' + s.lan
    $('error').textContent = s.error
    $('caps').textContent = 'FFE ' + s.ffe + (s.active ? ' · fq_codel ' + s.caps.FQ + ' 个叶子 · fw ' + (s.caps.All ? 'all' : 'ip') + (s.config.bulk_demote && !s.caps.Bulk ? ' · connbytes 不可用，已跳过' : '') : '')
    $('queues').replaceChildren()
    for (const q of s.queues) {
      const id = q.ID.split(':')[1]
      const devRule = s.config.devices[id - 100]
      const tag = {1:'总计',2:'总计',5:'内网旁路',10:'高优先',20:'普通',30:'后台'}[id] || devRule?.name || devRule?.ip || '设备'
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
setInterval(poll,2000)
