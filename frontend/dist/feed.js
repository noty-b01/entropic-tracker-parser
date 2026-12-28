// Incremental RAM-only Live WebSocket Feed renderer for Entropic Parser

(function initFeedModule() {
  const MAX_LOG_ITEMS = 200;

  let feedPaused = false;
  let feedLogs = [];
  let wsStats = { totalTx: 0, totalRx: 0, bytesTx: 0, bytesRx: 0 };
  let tailerStats = { forwarded: 0, discarded: 0 };
  let els = null;

  function formatBytes(n) {
    if (!n || n < 1024) return `${n || 0} B`;
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
    return `${(n / (1024 * 1024)).toFixed(2)} MB`;
  }

  function formatTime(ms) {
    const d = new Date(ms);
    const pad = (v, len = 2) => String(v).padStart(len, '0');
    return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
  }

  function matchesFilters(entry) {
    if (els.chkHideRender.checked && entry.type === 'overlay_render') return false;
    if (els.chkTxOnly.checked && entry.dir !== 'TX') return false;
    return true;
  }

  function buildLogRow(entry) {
    const item = document.createElement('div');
    item.className = 'logItem';

    const head = document.createElement('div');
    head.className = 'logHead';

    const dir = document.createElement('span');
    dir.className = `dirBadge ${entry.dir === 'TX' ? 'tx' : 'rx'}`;
    dir.textContent = entry.dir;

    const peer = document.createElement('span');
    peer.textContent = entry.dir === 'TX' ? `\u2192 ${entry.peer}` : `\u2190 ${entry.peer}`;

    const type = document.createElement('span');
    type.className = 'logType';
    type.textContent = entry.type;

    const meta = document.createElement('span');
    meta.className = 'logMeta';
    meta.textContent = `${formatTime(entry.ts)} \u00b7 ${formatBytes(entry.bytes)}${entry.truncated ? ' (trunc)' : ''}`;

    const copyBtn = document.createElement('button');
    copyBtn.className = 'copyRowBtn';
    copyBtn.textContent = 'Copy';
    copyBtn.addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText(entry.payload || '');
        copyBtn.textContent = 'Copied';
        setTimeout(() => { copyBtn.textContent = 'Copy'; }, 900);
      } catch { /* ignore */ }
    });

    head.append(dir, peer, type, meta, copyBtn);

    const payload = document.createElement('div');
    payload.className = 'logPayload';
    payload.textContent = entry.payload || '';

    item.append(head, payload);
    return item;
  }

  function renderStats() {
    if (!els) return;
    els.statWsTx.textContent = `TX: ${wsStats.totalTx} (${formatBytes(wsStats.bytesTx)})`;
    els.statWsRx.textContent = `RX: ${wsStats.totalRx} (${formatBytes(wsStats.bytesRx)})`;
    els.statTailer.textContent = `chat.log: ${tailerStats.forwarded} [System] \u00b7 ${tailerStats.discarded} discarded`;
  }

  function renderList() {
    if (!els) return;
    const filtered = feedLogs.filter(matchesFilters);
    els.feedList.innerHTML = '';
    if (filtered.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'feedEmpty';
      empty.textContent = feedLogs.length === 0
        ? 'No local WebSocket frames yet.'
        : 'All buffered frames are hidden by active filters.';
      els.feedList.appendChild(empty);
      return;
    }
    const frag = document.createDocumentFragment();
    for (let i = filtered.length - 1; i >= 0; i--) {
      frag.appendChild(buildLogRow(filtered[i]));
    }
    els.feedList.appendChild(frag);
  }

  function prependEntry(entry) {
    if (!els || !matchesFilters(entry)) return;
    const empty = els.feedList.querySelector('.feedEmpty');
    if (empty) empty.remove();
    els.feedList.prepend(buildLogRow(entry));
    while (els.feedList.children.length > MAX_LOG_ITEMS) {
      els.feedList.removeChild(els.feedList.lastChild);
    }
  }

  window.ParserFeed = {
    bind(elements, getApp) {
      els = elements;
      els.chkHideRender.addEventListener('change', renderList);
      els.chkTxOnly.addEventListener('change', renderList);
      els.btnFeedPause.addEventListener('click', async () => {
        feedPaused = !feedPaused;
        els.btnFeedPause.textContent = feedPaused ? 'Resume' : 'Pause';
        els.btnFeedPause.classList.toggle('warn', feedPaused);
        if (!feedPaused) {
          feedLogs = (await getApp().GetWSLogs()) || [];
          renderList();
        }
      });
      els.btnFeedClear.addEventListener('click', async () => {
        await getApp().ClearWSLogs();
        feedLogs = [];
        renderList();
      });
    },
    seed(logs, stats, tStats) {
      feedLogs = Array.isArray(logs) ? logs : [];
      if (stats) wsStats = stats;
      if (tStats) tailerStats = tStats;
      renderStats();
    },
    setTailerStats(st) {
      if (!st) return;
      tailerStats = st;
      renderStats();
    },
    onEntry(entry, isVisible) {
      if (!entry) return;
      if (entry.dir === 'TX') {
        wsStats.totalTx++;
        wsStats.bytesTx += entry.bytes || 0;
      } else {
        wsStats.totalRx++;
        wsStats.bytesRx += entry.bytes || 0;
      }
      renderStats();
      if (feedPaused) return;
      feedLogs.push(entry);
      if (feedLogs.length > MAX_LOG_ITEMS) feedLogs.shift();
      if (isVisible) prependEntry(entry);
    },
    render() {
      renderStats();
      renderList();
    },
  };
})();
