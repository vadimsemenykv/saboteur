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
  return r.json();
}

// ===== Dashboard =====
let sseSource = null;
const recentFeed = [];
const MAX_FEED = 20;

async function startSSE() {
  if (sseSource) return;

  // Seed counters and feed from historical data before SSE starts.
  const history = await api('GET', '/api/traffic?limit=200') || [];
  totalReqs = history.length;
  totalFaults = history.filter(e => e.fault_applied).length;
  document.getElementById('sum-requests').textContent = totalReqs;
  document.getElementById('sum-faults').textContent = totalFaults;

  // Populate feed with the most recent entries.
  const recent = history.slice(0, MAX_FEED);
  recentFeed.length = 0;
  recentFeed.push(...recent);
  renderFeed();

  sseSource = new EventSource('/api/traffic/stream');
  sseSource.onmessage = (e) => {
    const entry = JSON.parse(e.data);
    recentFeed.unshift(entry);
    if (recentFeed.length > MAX_FEED) recentFeed.pop();
    renderFeed();
    updateSummaryCounters(entry);
  };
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
  tbody.innerHTML = recentFeed.map(e => `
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
}

function renderRules() {
  const tbody = document.getElementById('rules-tbody');
  if (!allRules.length) {
    tbody.innerHTML = '<tr><td colspan="6" class="empty">No rules defined.</td></tr>';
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
      <td>${r.percentage}%</td>
      <td>
        <button class="btn btn-outline" style="padding:4px 8px" onclick="openEditModal('${r.id}')">Edit</button>
        <button class="btn btn-danger" style="padding:4px 8px" onclick="deleteRule('${r.id}')">Del</button>
      </td>
    </tr>`).join('');
}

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
  document.getElementById('rule-modal').style.display = 'flex';
  updateYAMLPreview();
}

function closeModal() {
  document.getElementById('rule-modal').style.display = 'none';
}

async function saveRule() {
  const f = document.getElementById('rule-form');
  const rule = {
    id: f['rule-id'].value,
    enabled: f['rule-enabled'].checked,
    priority: parseInt(f['rule-priority'].value) || 10,
    percentage: parseInt(f['rule-percentage'].value) || 100,
    match: {},
    fault: { type: f['rule-fault-type'].value },
  };
  if (f['rule-path-prefix'].value) rule.match.path_prefix = f['rule-path-prefix'].value;
  const methods = f['rule-methods'].value.split(',').map(s => s.trim()).filter(Boolean);
  if (methods.length) rule.match.methods = methods;
  if (f['rule-status-code'].value) rule.fault.status_code = parseInt(f['rule-status-code'].value);
  if (f['rule-fault-body'].value) rule.fault.body = f['rule-fault-body'].value;
  if (f['rule-fixed-ms'].value) rule.fault.fixed_ms = parseInt(f['rule-fixed-ms'].value);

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
  const rules = await api('GET', '/api/rules') || [];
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
  document.getElementById('yaml-preview').textContent = yaml;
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
  tbody.innerHTML = trafficData.map((e, i) => `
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
});
