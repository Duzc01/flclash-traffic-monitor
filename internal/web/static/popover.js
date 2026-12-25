(() => {
  const state = {
    dim: 'process',
    preset: 'today',
    outboundType: 'all',
    ws: null,
    reconnectTimer: null,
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
    let i = 0;
    let v = n;
    while (v >= 1024 && i < units.length - 1) {
      v /= 1024;
      i++;
    }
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

  function renderSparkline(history) {
    const svg = document.getElementById('popSparkline');
    if (!svg) return;
    const pts = (history || []).slice(-36);
    if (pts.length < 2) {
      svg.innerHTML = `<line x1="0" y1="42" x2="136" y2="42" stroke="var(--border-strong)" stroke-width="1" stroke-dasharray="2 3"/>`;
      return;
    }
    const w = 136, h = 44;
    let maxVal = 1024;
    for (const p of pts) {
      if (p.down_bps > maxVal) maxVal = p.down_bps;
      if (p.up_bps > maxVal) maxVal = p.up_bps;
    }
    const step = w / (pts.length - 1);
    const downCoords = pts.map((p, i) => [i * step, h - (p.down_bps / maxVal) * (h - 6) - 2]);
    const upCoords = pts.map((p, i) => [i * step, h - (p.up_bps / maxVal) * (h - 6) - 2]);

    const toPath = (arr) => arr.map((c, i) => `${i === 0 ? 'M' : 'L'}${c[0].toFixed(1)},${c[1].toFixed(1)}`).join(' ');
    const downLine = toPath(downCoords);
    const downArea = `${downLine} L${w},${h} L0,${h} Z`;
    const upLine = toPath(upCoords);

    svg.innerHTML = `
      <defs>
        <linearGradient id="dlGrad" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stop-color="var(--blue)" stop-opacity="0.32" />
          <stop offset="100%" stop-color="var(--blue)" stop-opacity="0.02" />
        </linearGradient>
      </defs>
      <path d="${downArea}" fill="url(#dlGrad)" />
      <path d="${downLine}" fill="none" stroke="var(--blue)" stroke-width="1.6" stroke-linejoin="round" />
      <path d="${upLine}" fill="none" stroke="var(--green)" stroke-width="1.2" stroke-opacity="0.85" stroke-linejoin="round" />
    `;
  }

  function applyLive(live) {
    const pill = document.getElementById('popStatus');
    const txt = document.getElementById('popStatusText');
    const alertBox = document.getElementById('popAlert');

    if (live.connected) {
      pill.className = 'status-pill ok';
      txt.textContent = '已连接';
      alertBox.style.display = 'none';
    } else {
      pill.className = 'status-pill warn';
      txt.textContent = '未连接';
      alertBox.style.display = 'flex';
      document.getElementById('popAlertMsg').textContent =
        live.last_error || (live.discovery && live.discovery.message) ||
        '请在 FlClash「设置 → 通用」打开「外部控制器」开关。';
    }

    document.getElementById('popDownSpeed').textContent = '↓ ' + formatSpeed(live.down_bps);
    document.getElementById('popUpSpeed').textContent = '↑ ' + formatSpeed(live.up_bps);
    document.getElementById('popConnCount').textContent = `· ${live.active_conns || 0} 连接`;
    renderSparkline(live.speed_history);
  }

  async function refreshData() {
    try {
      const qs = `preset=${encodeURIComponent(state.preset)}&outbound_type=${encodeURIComponent(state.outboundType)}`;
      const [sumRes, rankRes] = await Promise.all([
        fetch(`/api/summary?preset=${encodeURIComponent(state.preset)}`).then((r) => r.json()),
        fetch(`/api/ranking?${qs}&group_by=${encodeURIComponent(state.dim)}&limit=8`).then((r) => r.json()),
      ]);

      document.getElementById('popAirportBytes').textContent = formatBytes(sumRes.airport_bytes);
      document.getElementById('popSelfBytes').textContent = formatBytes(sumRes.self_hosted_bytes);
      document.getElementById('popDirectBytes').textContent = formatBytes(sumRes.direct_bytes);
      document.getElementById('popTotalFooter').textContent =
        `总计 ${formatBytes(sumRes.total_bytes)} · 覆盖 ${Number(sumRes.coverage_pct || 100).toFixed(1)}%`;

      const tot = Math.max(1, sumRes.total_bytes || 0);
      document.getElementById('ratioProxy').style.width = ((sumRes.airport_bytes || 0) / tot * 100).toFixed(1) + '%';
      document.getElementById('ratioSelf').style.width = ((sumRes.self_hosted_bytes || 0) / tot * 100).toFixed(1) + '%';
      document.getElementById('ratioDirect').style.width = ((sumRes.direct_bytes || 0) / tot * 100).toFixed(1) + '%';

      const listEl = document.getElementById('popList');
      const items = rankRes.items || [];
      if (!items.length) {
        listEl.innerHTML = `<div class="empty-state">该时间段暂无流量记录</div>`;
        return;
      }

      const maxBytes = items[0].total_bytes || 1;
      listEl.innerHTML = items.map((it) => {
        const w = Math.max(4, (it.total_bytes / maxBytes) * 100).toFixed(1);
        const letter = (it.key || '?').replace(/[^a-zA-Z0-9\u4e00-\u9fa5]/g, '').slice(0, 2).toUpperCase() || '?';
        const color = hashColor(it.key);
        const sub = it.top_tags && it.top_tags.length ? it.top_tags.join(' · ') : (it.subtitle || '');
        return `
          <div class="pop-row" data-key="${escapeHtml(it.key)}">
            <div class="pop-row-fill" style="width:${w}%"></div>
            <div class="pop-row-left">
              <div class="avatar" style="background:${color}">${escapeHtml(letter)}</div>
              <div style="min-width:0;flex:1;">
                <div class="pop-row-name">${escapeHtml(it.key)}</div>
                ${sub ? `<div class="pop-row-sub">${escapeHtml(sub)}</div>` : ''}
              </div>
            </div>
            <div class="pop-row-val mono">
              <div class="pop-row-bytes">${formatBytes(it.total_bytes)}</div>
              <div class="pop-row-pct">${Number(it.share_pct || 0).toFixed(1)}%</div>
            </div>
          </div>
        `;
      }).join('');

      listEl.querySelectorAll('.pop-row').forEach((row) => {
        row.addEventListener('click', () => {
          const key = row.getAttribute('data-key');
          openDashboard(`/?preset=${encodeURIComponent(state.preset)}&group=${encodeURIComponent(state.dim)}&focus=${encodeURIComponent(key)}`);
        });
      });
    } catch (e) {
      console.error(e);
    }
  }

  function openDashboard(path) {
    fetch(`/api/open-dashboard?path=${encodeURIComponent(path || '/')}`, { method: 'POST' }).catch(() => {
      window.open(path || '/', '_blank');
    });
  }

  function connectWS() {
    if (state.ws) {
      try { state.ws.close(); } catch (_) {}
    }
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const ws = new WebSocket(`${proto}//${location.host}/ws/live`);
    state.ws = ws;
    ws.onmessage = (ev) => {
      try {
        applyLive(JSON.parse(ev.data));
      } catch (_) {}
    };
    ws.onclose = () => {
      clearTimeout(state.reconnectTimer);
      state.reconnectTimer = setTimeout(connectWS, 2000);
    };
  }

  // Bind controls
  document.getElementById('popDimTabs').addEventListener('click', (e) => {
    const btn = e.target.closest('button[data-dim]');
    if (!btn) return;
    document.querySelectorAll('#popDimTabs button').forEach((b) => b.classList.remove('active'));
    btn.classList.add('active');
    state.dim = btn.getAttribute('data-dim');
    refreshData();
  });

  document.getElementById('popPreset').addEventListener('change', (e) => {
    state.preset = e.target.value;
    refreshData();
  });

  document.getElementById('popExitFilter').addEventListener('change', (e) => {
    state.outboundType = e.target.value;
    refreshData();
  });

  document.getElementById('popRefreshBtn').addEventListener('click', () => refreshData());
  document.getElementById('popOpenDashBtn').addEventListener('click', () => openDashboard(`/?preset=${encodeURIComponent(state.preset)}`));
  document.getElementById('popOpenSetupBtn').addEventListener('click', () => openDashboard('/?settings=1'));
  document.getElementById('popRetryBtn').addEventListener('click', async () => {
    await fetch('/api/reconnect', { method: 'POST' });
    setTimeout(refreshData, 600);
  });

  connectWS();
  refreshData();
  setInterval(refreshData, 5000);
})();
