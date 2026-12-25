(() => {
  const params = new URLSearchParams(location.search);
  const state = {
    preset: params.get('preset') || 'today',
    outboundType: 'all',
    outbound: '',
    search: '',
    group: params.get('group') || 'process',
    selectedKey: params.get('focus') || '',
    drillSubDim: 'host',
    ws: null,
  };

  const COLORS = ['#3b82f6', '#8b5cf6', '#10b981', '#f59e0b', '#ec4899', '#06b6d4', '#6366f1', '#14b8a6'];

  function hashColor(str) {
    let h = 0;
    for (let i = 0; i < str.length; i++) h = (h * 31 + str.charCodeAt(i)) | 0;
    return COLORS[Math.abs(h) % COLORS.length];
  }

  function formatBytes(n) {
    if (!n || n <= 0) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0, v = n;
    while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
    return (v >= 100 || i === 0 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2)) + ' ' + units[i];
  }

  function formatSpeed(bps) {
    return formatBytes(bps) + '/s';
  }

  function escapeHtml(s) {
    return String(s || '').replace(/[&<>"']/g, (c) => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
    }[c]));
  }

  function typeTag(t) {
    const labels = { proxy: '机场', self_hosted: '自建', direct: '直连', reject: '拒绝' };
    const cls = labels[t] ? t : 'proxy';
    return `<span class="tag tag-${cls}">${labels[cls] || t}</span>`;
  }

  function buildQS(extra = {}) {
    const q = new URLSearchParams();
    q.set('preset', state.preset);
    if (state.outboundType && state.outboundType !== 'all') q.set('outbound_type', state.outboundType);
    if (state.outbound) q.set('outbound', state.outbound);
    if (state.search) q.set('search', state.search);
    for (const [k, v] of Object.entries(extra)) {
      if (v !== undefined && v !== '') q.set(k, v);
    }
    return q.toString();
  }

  function applyLive(live) {
    const pill = document.getElementById('liveStatusPill');
    const txt = document.getElementById('liveStatusText');
    const banner = document.getElementById('setupBanner');

    if (live.connected) {
      pill.className = 'status-pill ok';
      txt.textContent = `已连接 (${live.controller_addr || '127.0.0.1:9090'})`;
      banner.classList.remove('visible');
    } else {
      pill.className = 'status-pill warn';
      txt.textContent = '未连接 FlClash';
      banner.classList.add('visible');
      document.getElementById('setupBannerMsg').textContent =
        live.last_error || (live.discovery && live.discovery.message) ||
        '请在 FlClash「设置 → 通用」打开「外部控制器」开关。';
    }

    document.getElementById('topDownSpeed').textContent = '↓ ' + formatSpeed(live.down_bps);
    document.getElementById('topUpSpeed').textContent = '↑ ' + formatSpeed(live.up_bps);
    document.getElementById('topConnCnt').textContent = `${live.active_conns || 0} 连接`;
  }

  function renderChart(points) {
    const svg = document.getElementById('trendChart');
    const tip = document.getElementById('chartTooltip');
    const container = document.getElementById('chartContainer');
    const width = Math.max(320, container.clientWidth || 800);
    const height = 190;
    const pad = { top: 14, right: 12, bottom: 26, left: 56 };
    svg.setAttribute('viewBox', `0 0 ${width} ${height}`);

    if (!points || !points.length) {
      svg.innerHTML = `<text x="${width / 2}" y="${height / 2}" text-anchor="middle" fill="var(--text-muted)" font-size="12">该时间范围暂无流量趋势数据</text>`;
      return;
    }

    const plotW = width - pad.left - pad.right;
    const plotH = height - pad.top - pad.bottom;
    let maxVal = 1024;
    for (const p of points) {
      if (p.total_bytes > maxVal) maxVal = p.total_bytes;
    }

    const gridLines = [0, 0.25, 0.5, 0.75, 1].map((r) => {
      const y = pad.top + plotH * (1 - r);
      const val = formatBytes(maxVal * r);
      return `
        <line x1="${pad.left}" y1="${y}" x2="${width - pad.right}" y2="${y}" stroke="var(--border)" stroke-width="1" />
        <text x="${pad.left - 8}" y="${y + 4}" text-anchor="end" fill="var(--text-muted)" font-size="10.5">${val}</text>
      `;
    }).join('');

    const barSlot = plotW / points.length;
    const barW = Math.max(4, Math.min(28, barSlot * 0.68));
    const labelStep = Math.max(1, Math.ceil(points.length / 8));

    const bars = points.map((p, idx) => {
      const x = pad.left + idx * barSlot + (barSlot - barW) / 2;
      const proxyH = (p.proxy_bytes / maxVal) * plotH;
      const directH = (p.direct_bytes / maxVal) * plotH;
      const yDirect = pad.top + plotH - directH;
      const yProxy = yDirect - proxyH;

      const dt = new Date(p.bucket_unix * 1000);
      const lbl = (state.preset === '7d' || state.preset === '30d')
        ? `${dt.getMonth() + 1}/${dt.getDate()}`
        : `${String(dt.getHours()).padStart(2, '0')}:${String(dt.getMinutes()).padStart(2, '0')}`;

      const xLbl = idx % labelStep === 0
        ? `<text x="${x + barW / 2}" y="${height - 6}" text-anchor="middle" fill="var(--text-muted)" font-size="10.5">${lbl}</text>`
        : '';

      return `
        <g class="chart-bar-g" data-idx="${idx}" style="cursor:pointer;">
          <rect x="${pad.left + idx * barSlot}" y="${pad.top}" width="${barSlot}" height="${plotH}" fill="transparent" />
          ${directH > 0 ? `<rect x="${x}" y="${yDirect}" width="${barW}" height="${directH}" rx="2" fill="var(--slate)" fill-opacity="0.45" />` : ''}
          ${proxyH > 0 ? `<rect x="${x}" y="${yProxy}" width="${barW}" height="${proxyH}" rx="2" fill="var(--blue)" />` : ''}
          ${xLbl}
        </g>
      `;
    }).join('');

    svg.innerHTML = gridLines + bars;

    svg.querySelectorAll('.chart-bar-g').forEach((g) => {
      g.addEventListener('mouseenter', (ev) => {
        const p = points[Number(g.getAttribute('data-idx'))];
        const dt = new Date(p.bucket_unix * 1000);
        const ts = `${dt.getMonth() + 1}-${String(dt.getDate()).padStart(2, '0')} ${String(dt.getHours()).padStart(2, '0')}:${String(dt.getMinutes()).padStart(2, '0')}`;
        tip.innerHTML = `
          <div style="font-weight:600;margin-bottom:4px;">${ts}</div>
          <div>总计：<strong>${formatBytes(p.total_bytes)}</strong></div>
          <div style="color:var(--blue)">代理：${formatBytes(p.proxy_bytes)}</div>
          <div style="color:var(--text-secondary)">直连：${formatBytes(p.direct_bytes)}</div>
          <div style="color:var(--text-muted);margin-top:2px;">↓ ${formatBytes(p.download_bytes)} · ↑ ${formatBytes(p.upload_bytes)}</div>
        `;
        tip.style.display = 'block';
      });
      g.addEventListener('mousemove', (ev) => {
        const rect = container.getBoundingClientRect();
        let left = ev.clientX - rect.left + 12;
        if (left + 175 > rect.width) left = ev.clientX - rect.left - 180;
        tip.style.left = Math.max(4, left) + 'px';
        tip.style.top = Math.max(4, ev.clientY - rect.top - 24) + 'px';
      });
      g.addEventListener('mouseleave', () => { tip.style.display = 'none'; });
    });
  }

  async function refreshAll() {
    try {
      const [sum, tl, outbounds] = await Promise.all([
        fetch('/api/summary?' + buildQS()).then((r) => r.json()),
        fetch('/api/timeline?' + buildQS()).then((r) => r.json()),
        fetch('/api/outbounds?preset=' + encodeURIComponent(state.preset)).then((r) => r.json()),
      ]);

      // KPIs
      const tot = Math.max(1, sum.total_bytes || 0);
      document.getElementById('kpiTotal').textContent = formatBytes(sum.total_bytes);
      document.getElementById('kpiUpDown').textContent = `↓ ${formatBytes(sum.download_bytes)} · ↑ ${formatBytes(sum.upload_bytes)}`;
      document.getElementById('kpiConns').textContent = `${sum.conn_count || 0} 连接`;

      document.getElementById('kpiAirport').textContent = formatBytes(sum.airport_bytes);
      document.getElementById('kpiAirportShare').textContent = `占比 ${((sum.airport_bytes || 0) / tot * 100).toFixed(1)}%`;

      document.getElementById('kpiSelf').textContent = formatBytes(sum.self_hosted_bytes);
      document.getElementById('kpiSelfShare').textContent = `占比 ${((sum.self_hosted_bytes || 0) / tot * 100).toFixed(1)}%`;

      document.getElementById('kpiDirect').textContent = formatBytes(sum.direct_bytes);
      document.getElementById('kpiDirectShare').textContent = `占比 ${((sum.direct_bytes || 0) / tot * 100).toFixed(1)}%`;

      document.getElementById('kpiCoverage').textContent = `${Number(sum.coverage_pct || 100).toFixed(1)}%`;
      document.getElementById('kpiScope').textContent = `${sum.process_count || 0} 应用 · ${sum.host_count || 0} 域名`;
      document.getElementById('kpiUnattr').textContent = `短连接残差 ${formatBytes((sum.unattributed_up || 0) + (sum.unattributed_down || 0))}`;

      // Outbound dropdown
      const sel = document.getElementById('outboundSelect');
      const curVal = state.outbound;
      sel.innerHTML = `<option value="">所有具体节点</option>` + (outbounds || []).map((o) =>
        `<option value="${escapeHtml(o.name)}" ${o.name === curVal ? 'selected' : ''}>${escapeHtml(o.name)} (${formatBytes(o.total_bytes)})</option>`
      ).join('');

      renderChart(tl.points || []);
      await refreshTable();
    } catch (e) {
      console.error(e);
    }
  }

  async function refreshTable() {
    const thead = document.getElementById('tableHead');
    const tbody = document.getElementById('tableBody');

    if (state.group === 'live') {
      const data = await fetch('/api/live-connections?limit=120').then((r) => r.json());
      const conns = data.connections || [];
      document.getElementById('tableSummary').textContent = `当前活跃 ${conns.length} 条连接`;
      thead.innerHTML = `<tr><th>进程</th><th>目标域名 / IP</th><th>出口节点</th><th class="num">实时速度</th><th class="num">累计流量</th></tr>`;
      if (!conns.length) {
        tbody.innerHTML = `<tr><td colspan="5" class="empty-state">暂无活跃连接</td></tr>`;
        return;
      }
      tbody.innerHTML = conns.map((c) => `
        <tr>
          <td><div class="cell-title">${escapeHtml(c.process)}</div><div class="cell-sub">${escapeHtml(c.network)}</div></td>
          <td><div class="cell-title">${escapeHtml(c.host)}</div><div class="cell-sub">${escapeHtml(c.rule)}</div></td>
          <td>${typeTag(c.outbound_type)} <span style="margin-left:4px;">${escapeHtml(c.outbound)}</span></td>
          <td class="num mono"><span style="color:var(--blue)">↓ ${formatSpeed(c.down_bps)}</span><div class="cell-sub" style="text-align:right">↑ ${formatSpeed(c.up_bps)}</div></td>
          <td class="num mono"><strong>${formatBytes(c.upload + c.download)}</strong></td>
        </tr>
      `).join('');
      return;
    }

    const data = await fetch('/api/ranking?' + buildQS({ group_by: state.group, limit: 80 })).then((r) => r.json());
    const items = data.items || [];
    const labelMap = { process: '应用 (进程)', host: '目标域名', outbound: '出口节点' };
    document.getElementById('tableSummary').textContent = `共 ${items.length} 项 · 点击任意行查看下钻明细`;

    thead.innerHTML = `
      <tr>
        <th style="width:36px;">#</th>
        <th>${labelMap[state.group] || '项目'}</th>
        <th style="width:150px;">占比</th>
        <th class="num">下载</th>
        <th class="num">上传</th>
        <th class="num">合计</th>
      </tr>
    `;

    if (!items.length) {
      tbody.innerHTML = `<tr><td colspan="6" class="empty-state">该筛选条件下暂无流量数据</td></tr>`;
      return;
    }

    const maxBytes = items[0].total_bytes || 1;
    tbody.innerHTML = items.map((it, idx) => {
      const letter = (it.key || '?').replace(/[^a-zA-Z0-9\u4e00-\u9fa5]/g, '').slice(0, 2).toUpperCase() || '?';
      const color = hashColor(it.key);
      const sub = it.top_tags && it.top_tags.length ? it.top_tags.join(' · ') : (it.subtitle || '');
      const barW = Math.max(3, (it.total_bytes / maxBytes) * 100).toFixed(1);
      const selCls = it.key === state.selectedKey ? 'selected' : '';
      return `
        <tr class="${selCls}" data-key="${escapeHtml(it.key)}">
          <td class="mono" style="color:var(--text-muted)">${idx + 1}</td>
          <td>
            <div class="cell-main">
              <div class="avatar" style="background:${color}">${escapeHtml(letter)}</div>
              <div style="min-width:0;">
                <div class="cell-title">${escapeHtml(it.key)} ${state.group === 'outbound' ? typeTag(it.outbound_type) : ''}</div>
                ${sub ? `<div class="cell-sub">${escapeHtml(sub)}</div>` : ''}
              </div>
            </div>
          </td>
          <td>
            <div class="bar-cell">
              <div class="progress-track"><div class="progress-fill" style="width:${barW}%"></div></div>
              <span class="mono hint" style="width:42px;text-align:right;">${Number(it.share_pct || 0).toFixed(1)}%</span>
            </div>
          </td>
          <td class="num mono">${formatBytes(it.download_bytes)}</td>
          <td class="num mono" style="color:var(--text-secondary)">${formatBytes(it.upload_bytes)}</td>
          <td class="num mono"><strong>${formatBytes(it.total_bytes)}</strong></td>
        </tr>
      `;
    }).join('');

    tbody.querySelectorAll('tr[data-key]').forEach((tr) => {
      tr.addEventListener('click', () => {
        state.selectedKey = tr.getAttribute('data-key');
        tbody.querySelectorAll('tr').forEach((r) => r.classList.remove('selected'));
        tr.classList.add('selected');
        refreshDrilldown();
      });
    });

    if (state.selectedKey) {
      refreshDrilldown();
    }
  }

  async function refreshDrilldown() {
    if (!state.selectedKey || state.group === 'live') return;
    const tabs = document.getElementById('drillSubTabs');
    tabs.style.display = 'inline-flex';

    // Choose sensible sub-dimensions based on active main dimension
    const subOptions = state.group === 'process'
      ? [{ k: 'host', l: '域名' }, { k: 'outbound', l: '出口' }]
      : state.group === 'host'
        ? [{ k: 'process', l: '应用' }, { k: 'outbound', l: '出口' }]
        : [{ k: 'process', l: '应用' }, { k: 'host', l: '域名' }];

    if (!subOptions.some((o) => o.k === state.drillSubDim)) {
      state.drillSubDim = subOptions[0].k;
    }
    tabs.innerHTML = subOptions.map((o) =>
      `<button class="${o.k === state.drillSubDim ? 'active' : ''}" data-sub="${o.k}">${o.l}</button>`
    ).join('');

    document.getElementById('drillTitle').textContent = state.selectedKey;
    document.getElementById('drillSubtitle').textContent = `按${subOptions.find((o) => o.k === state.drillSubDim).l}拆解流量`;

    const res = await fetch('/api/drilldown?' + buildQS({
      dim: state.group,
      value: state.selectedKey,
      sub_dim: state.drillSubDim,
      limit: 30,
    })).then((r) => r.json());

    const items = res.items || [];
    const box = document.getElementById('drillContent');
    if (!items.length) {
      box.className = 'drill-empty';
      box.textContent = '该条目在当前时间段无明细数据';
      return;
    }
    box.className = 'drill-list';
    const maxB = items[0].total_bytes || 1;
    box.innerHTML = items.map((it) => {
      const w = Math.max(4, (it.total_bytes / maxB) * 100).toFixed(1);
      return `
        <div class="pop-row" style="cursor:default;">
          <div class="pop-row-fill" style="width:${w}%"></div>
          <div class="pop-row-left">
            <div style="min-width:0;flex:1;">
              <div class="pop-row-name">${escapeHtml(it.key)} ${state.drillSubDim === 'outbound' ? typeTag(it.outbound_type) : ''}</div>
              <div class="pop-row-sub mono">↓ ${formatBytes(it.download_bytes)} · ↑ ${formatBytes(it.upload_bytes)}</div>
            </div>
          </div>
          <div class="pop-row-val mono">
            <div class="pop-row-bytes">${formatBytes(it.total_bytes)}</div>
            <div class="pop-row-pct">${Number(it.share_pct || 0).toFixed(1)}%</div>
          </div>
        </div>
      `;
    }).join('');
  }

  // Settings Modal
  async function openSettings() {
    document.getElementById('settingsModal').classList.add('open');
    const data = await fetch('/api/settings').then((r) => r.json());
    const cfg = data.config || {};
    const disc = data.discovery || {};
    document.getElementById('discoveryInfoText').textContent =
      `${disc.message || ''} ${disc.config_path ? '(' + disc.config_path + ')' : ''}`;
    document.getElementById('setAutostart').checked = !!data.autostart;
    document.getElementById('setAutoDiscover').checked = !!cfg.auto_discover;
    document.getElementById('setShowSpeed').checked = !!cfg.show_speed_in_tray;
    document.getElementById('setCtrlAddr').value = cfg.controller_addr || '127.0.0.1:9090';
    document.getElementById('setCtrlSecret').value = cfg.controller_secret || '';
    document.getElementById('setPollMs').value = String(cfg.poll_interval_ms || 500);
    document.getElementById('setRetention').value = String(cfg.retention_days || 365);
    document.getElementById('setSelfHints').value = (cfg.self_hosted_hints || []).join(',');
  }

  async function saveSettings() {
    const hints = document.getElementById('setSelfHints').value
      .split(',').map((s) => s.trim()).filter(Boolean);
    await fetch('/api/settings', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        auto_discover: document.getElementById('setAutoDiscover').checked,
        show_speed_in_tray: document.getElementById('setShowSpeed').checked,
        controller_addr: document.getElementById('setCtrlAddr').value.trim(),
        controller_secret: document.getElementById('setCtrlSecret').value.trim(),
        poll_interval_ms: Number(document.getElementById('setPollMs').value),
        retention_days: Number(document.getElementById('setRetention').value),
        self_hosted_hints: hints,
      }),
    });
    await fetch('/api/autostart', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ enabled: document.getElementById('setAutostart').checked }),
    });
    document.getElementById('settingsModal').classList.remove('open');
    setTimeout(refreshAll, 500);
  }

  // Theme
  const savedTheme = localStorage.getItem('ftm_theme');
  if (savedTheme) document.documentElement.setAttribute('data-theme', savedTheme);
  document.getElementById('themeBtn').addEventListener('click', () => {
    const cur = document.documentElement.getAttribute('data-theme');
    const isDark = cur === 'dark' || (!cur && matchMedia('(prefers-color-scheme: dark)').matches);
    const next = isDark ? 'light' : 'dark';
    document.documentElement.setAttribute('data-theme', next);
    localStorage.setItem('ftm_theme', next);
  });

  // Bind UI events
  document.getElementById('presetPills').addEventListener('click', (e) => {
    const b = e.target.closest('button[data-preset]');
    if (!b) return;
    document.querySelectorAll('#presetPills .pill').forEach((p) => p.classList.remove('active'));
    b.classList.add('active');
    state.preset = b.getAttribute('data-preset');
    refreshAll();
  });

  document.getElementById('exitTypePills').addEventListener('click', (e) => {
    const b = e.target.closest('button[data-exit]');
    if (!b) return;
    document.querySelectorAll('#exitTypePills .pill').forEach((p) => p.classList.remove('active'));
    b.classList.add('active');
    state.outboundType = b.getAttribute('data-exit');
    refreshAll();
  });

  document.getElementById('mainGroupTabs').addEventListener('click', (e) => {
    const b = e.target.closest('button[data-group]');
    if (!b) return;
    document.querySelectorAll('#mainGroupTabs button').forEach((p) => p.classList.remove('active'));
    b.classList.add('active');
    state.group = b.getAttribute('data-group');
    state.selectedKey = '';
    document.getElementById('drillSubTabs').style.display = 'none';
    document.getElementById('drillTitle').textContent = '下钻明细';
    document.getElementById('drillSubtitle').textContent = '点击左侧任意应用、域名或节点';
    document.getElementById('drillContent').className = 'drill-empty';
    document.getElementById('drillContent').textContent = '选择左侧条目后，这里会展示它的具体域名、进程或出口分布。';
    refreshTable();
  });

  document.getElementById('drillSubTabs').addEventListener('click', (e) => {
    const b = e.target.closest('button[data-sub]');
    if (!b) return;
    state.drillSubDim = b.getAttribute('data-sub');
    refreshDrilldown();
  });

  document.getElementById('outboundSelect').addEventListener('change', (e) => {
    state.outbound = e.target.value;
    refreshAll();
  });

  let searchTimer;
  document.getElementById('searchInput').addEventListener('input', (e) => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      state.search = e.target.value.trim();
      refreshAll();
    }, 250);
  });

  document.getElementById('refreshBtn').addEventListener('click', () => refreshAll());
  document.getElementById('exportBtn').addEventListener('click', () => {
    const grp = state.group === 'live' ? 'process' : state.group;
    location.href = '/api/export.csv?' + buildQS({ group_by: grp });
  });
  document.getElementById('settingsBtn').addEventListener('click', openSettings);
  document.getElementById('bannerSettingsBtn').addEventListener('click', openSettings);
  document.getElementById('closeSettingsBtn').addEventListener('click', () => document.getElementById('settingsModal').classList.remove('open'));
  document.getElementById('cancelSettingsBtn').addEventListener('click', () => document.getElementById('settingsModal').classList.remove('open'));
  document.getElementById('saveSettingsBtn').addEventListener('click', saveSettings);
  document.getElementById('bannerRetryBtn').addEventListener('click', async () => {
    await fetch('/api/reconnect', { method: 'POST' });
    setTimeout(refreshAll, 600);
  });

  // Sync URL query params to initial UI tabs
  document.querySelectorAll('#presetPills .pill').forEach((p) => {
    p.classList.toggle('active', p.getAttribute('data-preset') === state.preset);
  });
  document.querySelectorAll('#mainGroupTabs button').forEach((p) => {
    p.classList.toggle('active', p.getAttribute('data-group') === state.group);
  });
  if (params.get('settings') === '1') {
    openSettings();
  }

  function connectWS() {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const ws = new WebSocket(`${proto}//${location.host}/ws/live`);
    state.ws = ws;
    ws.onmessage = (ev) => {
      try { applyLive(JSON.parse(ev.data)); } catch (_) {}
    };
    ws.onclose = () => setTimeout(connectWS, 2000);
  }

  connectWS();
  refreshAll();
  setInterval(() => {
    if (state.group === 'live') refreshTable();
  }, 2000);
  setInterval(refreshAll, 15000);
})();
