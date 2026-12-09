'use strict';

// ===== Theme =====
const theme = { current: localStorage.getItem('theme') || 'light' };
function applyTheme(t) {
  document.documentElement.setAttribute('data-theme', t);
  document.getElementById('theme-btn').textContent = t === 'dark' ? '☀ Light' : '☾ Dark';
  localStorage.setItem('theme', t);
  theme.current = t;
}

// ===== Navigation =====
function navigate(page) {
  document.querySelectorAll('.page').forEach(p => p.classList.remove('active'));
  document.querySelectorAll('nav a').forEach(a => a.classList.remove('active'));
  document.getElementById('page-' + page).classList.add('active');
  document.querySelector(`nav a[data-page="${page}"]`).classList.add('active');
  if (page === 'dashboard') startSSE();
  if (page === 'rules') loadRules();
  if (page === 'traffic') loadTraffic();
}

// ===== API helpers =====
const apiKey = () => document.getElementById('api-key-input')?.value || '';
async function api(method, path, body) {
  const opts = { method, headers: { 'Content-Type': 'application/json' } };
  if (apiKey()) opts.headers['X-API-Key'] = apiKey();
  if (body !== undefined) opts.body = JSON.stringify(body);
  const r = await fetch(path, opts);
  if (r.status === 204) return null;
  if (!r.ok) return null;
  return r.json();
}

// ===== Dashboard =====
let sseSource = null;
const recentFeed = [];
const MAX_FEED = 20;

async function startSSE() {
  if (sseSource) return;

  // Seed counters and feed from historical data before SSE starts.
  const historyRaw = await api('GET', '/api/traffic?limit=200');
  if (!historyRaw) return; // no key yet — allow retry on next dashboard visit
  const history = Array.isArray(historyRaw) ? historyRaw : [];
  const requests = history.filter(e => !e.event);
  totalReqs = requests.length;
  totalFaults = requests.filter(e => e.fault_applied).length;
  document.getElementById('sum-requests').textContent = totalReqs;
  document.getElementById('sum-faults').textContent = totalFaults;

  // Populate feed with the most recent entries.
  const recent = history.slice(0, MAX_FEED);
  recentFeed.length = 0;
  recentFeed.push(...recent);
  renderFeed();

  loadDashboardCounts();
  sseSource = new EventSource('/api/traffic/stream');
  sseSource.onmessage = (e) => {
    const entry = JSON.parse(e.data);
    recentFeed.unshift(entry);
    if (recentFeed.length > MAX_FEED) recentFeed.pop();
    renderFeed();
    if (entry.event) {
      onTrafficEvent(entry);
    } else {
      updateSummaryCounters(entry);
    }
  };
}

// Non-request entries (e.g. rule_expired) refresh rule state instead of counters.
function onTrafficEvent(entry) {
  if (entry.event !== 'rule_expired') return;
  loadDashboardCounts();
  if (document.getElementById('page-rules').classList.contains('active')) loadRules();
}

function eventText(e) {
  if (e.event === 'rule_expired') return `rule <b>${e.rule_id}</b> expired (${e.reason})`;
  return e.event;
}

let totalReqs = 0, totalFaults = 0;
function updateSummaryCounters(entry) {
  totalReqs++;
  if (entry.fault_applied) totalFaults++;
  document.getElementById('sum-requests').textContent = totalReqs;
  document.getElementById('sum-faults').textContent = totalFaults;
}

function renderFeed() {
  const tbody = document.getElementById('feed-tbody');
  tbody.innerHTML = recentFeed.map(e => e.event ? `
    <tr class="event-row">
      <td>${fmtTime(e.timestamp)}</td>
      <td colspan="5">${eventText(e)}</td>
    </tr>` : `
    <tr>
      <td>${fmtTime(e.timestamp)}</td>
      <td><span class="badge badge-blue">${e.method}</span></td>
      <td>${e.path}</td>
      <td>${statusBadge(e.response_status)}</td>
      <td>${e.fault_applied ? `<span class="badge badge-red">${e.fault_applied.type}</span>` : '—'}</td>
      <td>${e.total_latency_ms}ms</td>
    </tr>`).join('');
}

async function loadDashboardCounts() {
  const rules = await api('GET', '/api/rules');
  if (rules) document.getElementById('sum-rules').textContent = rules.filter(r => r.enabled).length;
  // Check upstream health via health endpoint.
  try {
    await fetch('/health');
    document.getElementById('sum-health').textContent = 'Up';
    document.getElementById('sum-health').className = 'value';
  } catch {
    document.getElementById('sum-health').textContent = 'Down';
  }
}

// ===== Rules page =====
let allRules = [];

async function loadRules() {
  allRules = await api('GET', '/api/rules') || [];
  renderRules();
  await loadScenarios();
}

// ===== Scenarios =====
let allScenarios = [];

async function loadScenarios() {
  const list = await api('GET', '/api/scenarios');
  allScenarios = Array.isArray(list) ? list : [];
  renderScenarios();
  renderActiveScenarios();
}

function renderActiveScenarios() {
  const el = document.getElementById('active-scenarios');
  const active = allScenarios.filter(s => s.active);
  el.innerHTML = active.map(s => `<span class="badge badge-red" title="${s.description || ''}">▶ ${s.id}</span>`).join('');
}

function renderScenarios() {
  const tbody = document.getElementById('scenarios-tbody');
  if (!tbody) return;
  if (!allScenarios.length) {
    tbody.innerHTML = '<tr><td colspan="5" class="empty">No scenarios.</td></tr>';
    return;
  }
  tbody.innerHTML = allScenarios.map(s => `
    <tr>
      <td>${s.id}</td>
      <td>${s.active ? '<span class="badge badge-green">active</span>' : '<span class="badge badge-gray">inactive</span>'}</td>
      <td>${s.rules.join(', ')}${s.missing_rules?.length ? ` <span class="badge badge-red">missing: ${s.missing_rules.join(', ')}</span>` : ''}</td>
      <td>${s.description || ''}</td>
      <td style="white-space:nowrap">
        <button class="btn btn-outline" style="padding:4px 8px" onclick="scenarioAction('${s.id}', 'activate')">Activate</button>
        <button class="btn btn-outline" style="padding:4px 8px" onclick="scenarioAction('${s.id}', 'activate', true)">Exclusive</button>
        <button class="btn btn-outline" style="padding:4px 8px" onclick="scenarioAction('${s.id}', 'deactivate')">Deactivate</button>
      </td>
    </tr>`).join('');
}

async function scenarioAction(id, action, exclusive) {
  const q = exclusive ? '?exclusive=true' : '';
  await api('POST', `/api/scenarios/${encodeURIComponent(id)}/${action}${q}`);
  await loadRules();
  loadDashboardCounts();
}

function renderRules() {
  const tbody = document.getElementById('rules-tbody');
  if (!allRules.length) {
    tbody.innerHTML = '<tr><td colspan="7" class="empty">No rules defined.</td></tr>';
    return;
  }
  tbody.innerHTML = allRules.map(r => `
    <tr>
      <td>${r.id}</td>
      <td>
        <label class="toggle">
          <input type="checkbox" ${r.enabled ? 'checked' : ''} onchange="toggleRule('${r.id}', this.checked)">
          <span class="toggle-slider"></span>
        </label>
      </td>
      <td>${matchSummary(r.match)}</td>
      <td><span class="badge badge-blue">${r.fault.type}</span></td>
      <td>${pctCell(r)}</td>
      <td>${expiryCell(r)}</td>
      <td>
        <button class="btn btn-outline" style="padding:4px 8px" onclick="openEditModal('${r.id}')">Edit</button>
        <button class="btn btn-danger" style="padding:4px 8px" onclick="deleteRule('${r.id}')">Del</button>
      </td>
    </tr>`).join('');
}

// % column: the effective percentage, plus activation details when set.
function pctCell(r) {
  const a = r.activation;
  if (!a) return `${r.percentage}%`;
  const eff = Math.round((r.effective_percentage ?? r.percentage) * 10) / 10;
  const lines = [`<b>${eff}%</b>`];
  if (a.ramp) lines.push(`<span class="muted">ramp ${a.ramp.from_percentage}→${a.ramp.to_percentage}% over ${fmtDuration(a.ramp.over_ms)}</span>`);
  if (a.after_matches) lines.push(`<span class="muted">after ${a.after_matches} matches</span>`);
  return `<div class="expiry">${lines.join('<br>')}</div>`;
}

// Expiry column: remaining time (live countdown) and applied faults.
function expiryCell(r) {
  const faults = r.faults_applied || 0;
  const limit = r.expiry?.after_faults;
  const faultsText = limit ? `${faults} / ${limit} faults` : `${faults} fault${faults === 1 ? '' : 's'}`;
  const lines = [];
  if (r.expires_at && r.enabled) {
    lines.push(`<span data-expires-at="${r.expires_at}">${fmtRemaining(new Date(r.expires_at) - Date.now())}</span>`);
  } else if (r.expiry?.after_ms) {
    lines.push(`<span class="muted">${fmtDuration(r.expiry.after_ms)} after enable</span>`);
  }
  lines.push(`<span class="${r.expiry ? '' : 'muted'}">${faultsText}</span>`);
  if (r.expiry) lines.push(`<span class="muted">then ${r.expiry.action || 'disable'}</span>`);
  return `<div class="expiry">${lines.join('<br>')}</div>`;
}

function fmtDuration(ms) {
  const s = Math.max(0, Math.ceil(ms / 1000));
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = s % 60;
  if (h) return `${h}h ${m}m ${sec}s`;
  if (m) return `${m}m ${sec}s`;
  return `${sec}s`;
}

function fmtRemaining(ms) {
  return ms > 0 ? `${fmtDuration(ms)} left` : 'expiring…';
}

// Tick countdowns every second; reload rules once a countdown runs out.
let expiryReloadPending = false;
let rampTick = 0;
setInterval(() => {
  let due = false;
  document.querySelectorAll('[data-expires-at]').forEach(el => {
    const left = new Date(el.dataset.expiresAt) - Date.now();
    el.textContent = fmtRemaining(left);
    if (left <= 0) due = true;
  });
  // Ramping rules change their effective percentage over time: refresh every 2 s.
  rampTick = (rampTick + 1) % 2;
  const rulesPage = document.getElementById('page-rules').classList.contains('active');
  if (rulesPage && rampTick === 0 && allRules.some(r => r.enabled && r.activation)) loadRules();
  if (due && !expiryReloadPending) {
    expiryReloadPending = true;
    setTimeout(async () => { await loadRules(); expiryReloadPending = false; }, 1200);
  }
}, 1000);

async function toggleRule(id, enabled) {
  await api('PATCH', `/api/rules/${id}`, { enabled });
  await loadRules();
}

async function deleteRule(id) {
  if (!confirm(`Delete rule "${id}"?`)) return;
  await api('DELETE', `/api/rules/${id}`);
  await loadRules();
}

async function resetRules() {
  if (!confirm('Delete all runtime rules?')) return;
  await api('POST', '/api/rules/reset');
  await loadRules();
}

function matchSummary(m) {
  if (!m) return '(all)';
  const parts = [];
  if (m.path) parts.push(`path=${m.path}`);
  if (m.path_prefix) parts.push(`prefix=${m.path_prefix}`);
  if (m.path_regex) parts.push(`regex=${m.path_regex}`);
  if (m.methods?.length) parts.push(m.methods.join('|'));
  if (m.body) {
    const b = [];
    if (m.body.contains) b.push(`contains "${m.body.contains}"`);
    if (m.body.regex) b.push(`~/${m.body.regex}/`);
    if (m.body.json) b.push(`${m.body.json.path} = ${m.body.json.equals}`);
    parts.push(`body ${b.join(' & ') || '(any)'}`);
  }
  return parts.length ? parts.join(', ') : '(all)';
}

// Rule editor modal.
let editingID = null;

function openAddModal() {
  editingID = null;
  document.getElementById('modal-title').textContent = 'Add Rule';
  document.getElementById('rule-form').reset();
  document.getElementById('rule-modal').style.display = 'flex';
  updateYAMLPreview();
}

function openEditModal(id) {
  const rule = allRules.find(r => r.id === id);
  if (!rule) return;
  editingID = id;
  document.getElementById('modal-title').textContent = 'Edit Rule';
  const f = document.getElementById('rule-form');
  f['rule-id'].value = rule.id;
  f['rule-enabled'].checked = rule.enabled;
  f['rule-priority'].value = rule.priority;
  f['rule-percentage'].value = rule.percentage;
  f['rule-path-prefix'].value = rule.match?.path_prefix || '';
  f['rule-methods'].value = (rule.match?.methods || []).join(',');
  f['rule-fault-type'].value = rule.fault.type;
  f['rule-status-code'].value = rule.fault.status_code || '';
  f['rule-fault-body'].value = rule.fault.body || '';
  f['rule-fixed-ms'].value = rule.fault.fixed_ms || '';
  f['rule-expiry-after-ms'].value = rule.expiry?.after_ms || '';
  f['rule-expiry-after-faults'].value = rule.expiry?.after_faults || '';
  f['rule-expiry-action'].value = rule.expiry?.action || 'disable';
  document.getElementById('rule-modal').style.display = 'flex';
  updateYAMLPreview();
}

function closeModal() {
  document.getElementById('rule-modal').style.display = 'none';
}

// setOrDelete sets obj[key] to value, or removes the key when value is empty.
function setOrDelete(obj, key, value) {
  if (value === '' || value === undefined || value === null || Number.isNaN(value)) delete obj[key];
  else obj[key] = value;
}

async function saveRule() {
  const f = document.getElementById('rule-form');
  // Start from the stored rule so fields the form does not show (headers, regex,
  // other fault settings) survive an edit. Read-only fields are dropped.
  const existing = editingID ? allRules.find(r => r.id === editingID) : null;
  const rule = existing ? JSON.parse(JSON.stringify(existing)) : {};
  delete rule.source; delete rule.faults_applied; delete rule.expires_at;
  rule.id = f['rule-id'].value;
  rule.enabled = f['rule-enabled'].checked;
  rule.priority = parseInt(f['rule-priority'].value) || 10;
  rule.percentage = parseInt(f['rule-percentage'].value) || 100;
  rule.match = rule.match || {};
  const faultType = f['rule-fault-type'].value;
  rule.fault = rule.fault?.type === faultType ? rule.fault : { type: faultType };
  setOrDelete(rule.match, 'path_prefix', f['rule-path-prefix'].value);
  const methods = f['rule-methods'].value.split(',').map(s => s.trim()).filter(Boolean);
  setOrDelete(rule.match, 'methods', methods.length ? methods : '');
  setOrDelete(rule.fault, 'status_code', parseInt(f['rule-status-code'].value));
  setOrDelete(rule.fault, 'body', f['rule-fault-body'].value);
  setOrDelete(rule.fault, 'fixed_ms', parseInt(f['rule-fixed-ms'].value));

  const afterMs = parseInt(f['rule-expiry-after-ms'].value);
  const afterFaults = parseInt(f['rule-expiry-after-faults'].value);
  if (afterMs > 0 || afterFaults > 0) {
    rule.expiry = { action: f['rule-expiry-action'].value };
    if (afterMs > 0) rule.expiry.after_ms = afterMs;
    if (afterFaults > 0) rule.expiry.after_faults = afterFaults;
  } else {
    delete rule.expiry;
  }

  if (editingID) {
    await api('PUT', `/api/rules/${editingID}`, rule);
  } else {
    await api('POST', '/api/rules', rule);
  }
  closeModal();
  await loadRules();
}

async function testMatch() {
  const f = document.getElementById('rule-form');
  const testPath = prompt('Test path (e.g. /api/pay):');
  if (!testPath) return;
  const rule = { match: {} };
  if (f['rule-path-prefix'].value) rule.match.path_prefix = f['rule-path-prefix'].value;
  const rulesRaw = await api('GET', '/api/rules');
  const rules = Array.isArray(rulesRaw) ? rulesRaw : [];
  const matched = rules.find(r => testPath.startsWith(r.match?.path_prefix || ''));
  alert(matched ? `Would match rule: ${matched.id}` : 'No match');
}

function updateYAMLPreview() {
  const f = document.getElementById('rule-form');
  const yaml = `id: "${f['rule-id'].value || 'new-rule'}"
enabled: ${f['rule-enabled']?.checked ?? true}
priority: ${f['rule-priority']?.value || 10}
percentage: ${f['rule-percentage']?.value || 100}
match:
  path_prefix: "${f['rule-path-prefix']?.value || ''}"
fault:
  type: ${f['rule-fault-type']?.value || 'error'}
  status_code: ${f['rule-status-code']?.value || 503}`;
  const afterMs = f['rule-expiry-after-ms']?.value, afterFaults = f['rule-expiry-after-faults']?.value;
  let expiry = '';
  if (afterMs > 0 || afterFaults > 0) {
    expiry = '\nexpiry:';
    if (afterMs > 0) expiry += `\n  after_ms: ${afterMs}`;
    if (afterFaults > 0) expiry += `\n  after_faults: ${afterFaults}`;
    expiry += `\n  action: ${f['rule-expiry-action'].value}`;
  }
  document.getElementById('yaml-preview').textContent = yaml + expiry;
}

// ===== Traffic page =====
let trafficData = [];

async function loadTraffic() {
  const pathFilter = document.getElementById('traffic-path-filter')?.value || '';
  const faultOnly = document.getElementById('traffic-fault-only')?.checked ? 'true' : 'false';
  const params = new URLSearchParams({ limit: 200, fault_only: faultOnly });
  if (pathFilter) params.set('path_filter', pathFilter);
  trafficData = await api('GET', `/api/traffic?${params}`) || [];
  renderTraffic();
}

function renderTraffic() {
  const tbody = document.getElementById('traffic-tbody');
  if (!trafficData.length) {
    tbody.innerHTML = '<tr><td colspan="7" class="empty">No traffic recorded.</td></tr>';
    return;
  }
  tbody.innerHTML = trafficData.map((e, i) => e.event ? `
    <tr class="event-row" onclick="expandRow(${i}, this)" style="cursor:pointer">
      <td>${fmtTime(e.timestamp)}</td>
      <td colspan="6">${eventText(e)}</td>
    </tr>` : `
    <tr onclick="expandRow(${i}, this)" style="cursor:pointer">
      <td>${fmtTime(e.timestamp)}</td>
      <td><span class="badge badge-blue">${e.method}</span></td>
      <td>${e.path}${e.query ? '?' + e.query : ''}</td>
      <td>${statusBadge(e.response_status)}</td>
      <td>${e.fault_applied ? `<span class="badge badge-red">${e.fault_applied.type}</span>` : '—'}</td>
      <td>${e.total_latency_ms}ms</td>
      <td>${e.bytes_sent}</td>
    </tr>`).join('');
}

function expandRow(i, tr) {
  const existing = tr.nextElementSibling;
  if (existing?.classList.contains('expand-row')) {
    existing.remove(); return;
  }
  const e = trafficData[i];
  const row = document.createElement('tr');
  row.className = 'expand-row';
  row.innerHTML = `<td colspan="7"><pre>${JSON.stringify(e, null, 2)}</pre></td>`;
  tr.after(row);
}

function exportJSON() {
  const blob = new Blob([JSON.stringify(trafficData, null, 2)], { type: 'application/json' });
  download(blob, 'traffic.json');
}

function exportCSV() {
  const cols = ['id','timestamp','method','path','response_status','fault_type','total_latency_ms','bytes_sent'];
  const rows = trafficData.map(e => cols.map(c => {
    if (c === 'fault_type') return e.fault_applied?.type || '';
    return JSON.stringify(e[c] ?? '');
  }).join(','));
  const blob = new Blob([[cols.join(','), ...rows].join('\n')], { type: 'text/csv' });
  download(blob, 'traffic.csv');
}

function download(blob, name) {
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = name;
  a.click();
}

// ===== Utils =====
function fmtTime(ts) {
  if (!ts) return '—';
  return new Date(ts).toLocaleTimeString();
}

function statusBadge(code) {
  if (!code) return '<span class="badge badge-gray">—</span>';
  const cls = code < 300 ? 'badge-green' : code < 500 ? 'badge-blue' : 'badge-red';
  return `<span class="badge ${cls}">${code}</span>`;
}

// ===== Init =====
document.addEventListener('DOMContentLoaded', () => {
  applyTheme(theme.current);
  document.getElementById('theme-btn').addEventListener('click', () => {
    applyTheme(theme.current === 'dark' ? 'light' : 'dark');
  });
  document.querySelectorAll('nav a[data-page]').forEach(a => {
    a.addEventListener('click', e => { e.preventDefault(); navigate(a.dataset.page); });
  });
  navigate('dashboard');
  loadDashboardCounts();
  loadScenarios();
  setInterval(loadScenarios, 5000); // keep the header in sync with API/CLI changes
});
