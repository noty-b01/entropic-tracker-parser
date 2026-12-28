// Entropic Parser - Embedded Wails overlay controller

(function initParserUI() {
  const App = () => window.go.main.App;
  const VALID_CORNERS = new Set(['tl', 'tr', 'bl', 'br']);
  const MASKED_TOKEN = '\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022';

  let hudSlot = 1;
  let currentCfg = null;
  let appInfo = { version: '0.1.3', lockShortcut: 'ctrl+shift+f12', lockLabel: 'CTRL + SHIFT + F12' };
  let tokenVisible = false;
  let activeTab = 'cfg';
  let lastW = 0, lastH = 0;
  let ignoreResizeUntil = 0;
  let userResizeTimer = null;
  let baseRenderedW = 0, baseRenderedH = 0, currentHudScale = 1;
  let activeCorner = 'tr';
  const copyTimers = new WeakMap();

  const $ = (id) => document.getElementById(id);
  const el = {
    topStrip: $('topStrip'), lockHint: $('lockHint'), satSlotBadge: $('satSlotBadge'),
    standby: $('standby'), stTitle: $('stTitle'), portErrBanner: $('portErrBanner'),
    settingsPanel: $('settingsPanel'), hudRoot: $('hudRoot'), hudStyle: $('hud-style'),
    ledB: $('ledB'), ledT: $('ledT'), stBridge: $('stBridge'), stTracker: $('stTracker'),
    stPort: $('stPort'), stKeys: $('stKeys'), stLockLbl: $('stLockLbl'),
    tokenBox: $('tokenBox'), btnStandbyReveal: $('btnStandbyReveal'), btnStandbyCopy: $('btnStandbyCopy'),
    inpWsToken: $('inpWsToken'), btnRevealToken: $('btnRevealToken'), btnCopyToken: $('btnCopyToken'),
    btnRegenToken: $('btnRegenToken'), inpChatLog: $('inpChatLog'), chatLogStatus: $('chatLogStatus'),
    inpBackupDir: $('inpBackupDir'), selLockShortcut: $('selLockShortcut'),
    btnCfg: $('btnCfg'), btnFeed: $('btnFeed'), tabBtnCfg: $('tabBtnCfg'), tabBtnFeed: $('tabBtnFeed'),
    paneCfg: $('paneCfg'), paneFeed: $('paneFeed'), cfgKeysBox: $('cfgKeysBox'),
    feedAddr: $('feedAddr'), statWsTx: $('statWsTx'), statWsRx: $('statWsRx'), statTailer: $('statTailer'),
    chkHideRender: $('chkHideRender'), chkTxOnly: $('chkTxOnly'),
    btnFeedPause: $('btnFeedPause'), btnFeedClear: $('btnFeedClear'), feedList: $('feedList'),
  };

  function applyCornerClass(node, corner) {
    if (!node || !VALID_CORNERS.has(corner)) return;
    node.classList.remove('pos-tl', 'pos-tr', 'pos-bl', 'pos-br');
    node.classList.add(`pos-${corner}`);
  }

  function applyLockLabel(label) {
    if (!label) return;
    appInfo.lockLabel = label;
    el.lockHint.textContent = `\uD83D\uDD12 Press ${label} to unlock`;
    el.stLockLbl.textContent = label;
    $('btnLock').title = `Toggle click-through mode for all HUDs (unlock with ${label})`;
  }

  function renderTokenDisplay() {
    const tok = currentCfg?.ws_token || '';
    el.tokenBox.textContent = tokenVisible ? (tok || '-') : MASKED_TOKEN;
    el.inpWsToken.value = tok;
    el.inpWsToken.type = tokenVisible ? 'text' : 'password';
    el.btnRevealToken.textContent = tokenVisible ? '\uD83D\uDE48' : '\uD83D\uDC41';
    el.btnStandbyReveal.textContent = tokenVisible ? '\uD83D\uDE48' : '\uD83D\uDC41';
  }

  async function refreshChatLogStatus(path) {
    if (typeof App().CheckChatLog !== 'function') return;
    const st = await App().CheckChatLog(path || '');
    if (!st || !st.path) {
      el.chatLogStatus.textContent = 'Not set';
      el.chatLogStatus.className = 'statusPill';
    } else if (st.exists) {
      el.chatLogStatus.textContent = '\u2713 Found';
      el.chatLogStatus.className = 'statusPill ok';
    } else {
      el.chatLogStatus.textContent = '\u2715 Not found';
      el.chatLogStatus.className = 'statusPill err';
    }
  }

  function syncWindowSize() {
    const isSat = hudSlot > 1;
    const panelOpen = !isSat && el.settingsPanel.classList.contains('open');
    const target = el.hudRoot.firstElementChild || (!isSat ? el.standby : null);
    if (!target) return;

    const rect = target.getBoundingClientRect();
    const chromeW = Math.min(32, Math.max(0, window.outerWidth - window.innerWidth));
    const chromeH = Math.min(48, Math.max(0, window.outerHeight - window.innerHeight));
    let w = Math.ceil(rect.width) + chromeW + 4;
    let h = Math.ceil(rect.bottom) + chromeH + 4;
    if (panelOpen) {
      const pRect = el.settingsPanel.getBoundingClientRect();
      w = Math.max(w, Math.ceil(pRect.width) + chromeW + 12);
      h = Math.max(h, Math.ceil(pRect.bottom) + chromeH + 12);
    }
    w = Math.max(isSat ? 180 : (el.hudRoot.firstElementChild ? 180 : 320), w);
    h = Math.max(isSat ? 80 : (el.hudRoot.firstElementChild ? 80 : 180), h);
    if (Math.abs(w - lastW) > 1 || Math.abs(h - lastH) > 1) {
      lastW = w; lastH = h;
      ignoreResizeUntil = Date.now() + 260;
      App().ResizeOverlay(w, h);
    }
  }

  function updateStatusUI(st) {
    const b = Boolean(st && st.bridgeConnected);
    const t = Boolean(st && st.trackerConnected);
    el.ledB.className = `led${b ? ' ok' : ''}`;
    el.ledT.className = `led${t ? ' ok' : ''}`;
    el.stBridge.textContent = b ? 'connected' : 'disconnected';
    el.stBridge.style.color = b ? '#4ade80' : '#f87171';
    el.stTracker.textContent = t ? 'connected' : 'disconnected';
    el.stTracker.style.color = t ? '#4ade80' : '#f87171';
    if (st && st.port) {
      el.stPort.textContent = `127.0.0.1:${st.port}`;
      el.feedAddr.textContent = `ws://127.0.0.1:${st.port}/ws`;
    }
  }

  function updateWatchKeysUI(keys) {
    const list = Array.isArray(keys) ? keys : [];
    if (list.length === 0) {
      el.stKeys.textContent = '0 (idle)';
      el.stKeys.style.color = '#94a3b8';
      el.cfgKeysBox.textContent = 'None - waiting for Tracker';
      return;
    }
    el.stKeys.textContent = `${list.length} active (${list.join(', ')})`;
    el.stKeys.style.color = '#c4b5fd';
    el.cfgKeysBox.innerHTML = '';
    for (const k of list) {
      const span = document.createElement('span');
      span.className = 'keyPill';
      span.textContent = k;
      el.cfgKeysBox.appendChild(span);
    }
  }

  function setTab(tab) {
    activeTab = tab;
    el.tabBtnCfg.classList.toggle('active', tab === 'cfg');
    el.tabBtnFeed.classList.toggle('active', tab === 'feed');
    el.paneCfg.classList.toggle('active', tab === 'cfg');
    el.paneFeed.classList.toggle('active', tab === 'feed');
    el.settingsPanel.classList.toggle('wide', tab === 'feed');
    const open = el.settingsPanel.classList.contains('open');
    el.btnCfg.classList.toggle('active', open && tab === 'cfg');
    el.btnFeed.classList.toggle('active', open && tab === 'feed');
    if (tab === 'feed') window.ParserFeed.render();
    requestAnimationFrame(syncWindowSize);
  }

  function closePanel() {
    el.settingsPanel.classList.remove('open');
    el.btnCfg.classList.remove('active');
    el.btnFeed.classList.remove('active');
    requestAnimationFrame(syncWindowSize);
  }

  function togglePanel(targetTab) {
    if (el.settingsPanel.classList.contains('open') && activeTab === targetTab) {
      closePanel();
      return;
    }
    activeCorner = 'tr';
    applyCornerClass(el.topStrip, 'tr');
    el.settingsPanel.classList.add('open');
    setTab(targetTab);
    if (targetTab === 'cfg' && currentCfg) void refreshChatLogStatus(el.inpChatLog.value);
  }

  async function copyWsToken(btnEl) {
    if (!currentCfg || !currentCfg.ws_token) return;
    try { await navigator.clipboard.writeText(currentCfg.ws_token); } catch { return; }
    if (!btnEl) return;
    if (!btnEl.dataset.origLabel) btnEl.dataset.origLabel = btnEl.textContent;
    clearTimeout(copyTimers.get(btnEl));
    btnEl.textContent = 'Copied!';
    copyTimers.set(btnEl, setTimeout(() => { btnEl.textContent = btnEl.dataset.origLabel; }, 1100));
  }

  async function init() {
    hudSlot = (typeof App().GetSlot === 'function') ? Number(await App().GetSlot()) || 1 : 1;

    window.runtime.EventsOn('parser:lock', (p) => {
      const locked = (p && typeof p === 'object') ? Boolean(p.locked) : Boolean(p);
      if (p && typeof p === 'object' && VALID_CORNERS.has(p.corner)) applyCornerClass(el.lockHint, p.corner);
      document.body.classList.toggle('locked', locked);
      if (!locked) document.body.classList.remove('lockedHover');
    });
    window.runtime.EventsOn('parser:locked_hover', (h) => {
      document.body.classList.toggle('lockedHover', Boolean(h) && document.body.classList.contains('locked'));
    });
    window.runtime.EventsOn('parser:lock_shortcut', (p) => {
      if (p?.label) applyLockLabel(p.label);
    });
    window.runtime.EventsOn('overlay:render', (p) => {
      if (!p) return;
      if (hudSlot === 1) el.standby.style.display = 'none';
      el.topStrip.classList.remove('pinned');
      el.hudStyle.textContent = p.css || '';
      el.hudRoot.innerHTML = p.html || '';
      el.hudRoot.style.transform = '';
      el.hudRoot.style.transformOrigin = 'top left';
      const mScale = el.hudRoot.querySelector('.etRoot')?.getAttribute('style')?.match(/--hud-scale:\s*([\d.]+)/);
      currentHudScale = mScale ? (parseFloat(mScale[1]) || 1) : 1;
      requestAnimationFrame(() => {
        const box = el.hudRoot.firstElementChild?.getBoundingClientRect();
        if (box && box.width > 0 && box.height > 0) { baseRenderedW = box.width; baseRenderedH = box.height; }
        syncWindowSize();
      });
    });

    if (typeof App().GetAppInfo === 'function') {
      appInfo = (await App().GetAppInfo()) || appInfo;
      el.stTitle.textContent = `\uD83D\uDD3A ENTROPIC PARSER v${appInfo.version || '0.1.3'}`;
      applyLockLabel(appInfo.lockLabel || 'CTRL + SHIFT + F12');
      if (appInfo.hubError) {
        el.portErrBanner.textContent = `\u26A0 ${appInfo.hubError}`;
        el.portErrBanner.style.display = 'block';
      }
    }

    if (hudSlot > 1) {
      document.body.classList.add('satellite');
      el.satSlotBadge.textContent = `HUD #${hudSlot}`;
      el.topStrip.classList.remove('pinned');
      return;
    }

    window.ParserFeed.bind(el, App);
    currentCfg = await App().GetConfig();
    el.inpChatLog.value = currentCfg.chat_log_path || '';
    el.inpBackupDir.value = currentCfg.saved_sessions_dir || '';
    el.selLockShortcut.value = currentCfg.lock_shortcut || 'ctrl+shift+f12';
    renderTokenDisplay();
    void refreshChatLogStatus(el.inpChatLog.value);
    updateStatusUI(await App().GetStatus());
    updateWatchKeysUI(await App().GetActiveWatchKeys());
    window.ParserFeed.seed(await App().GetWSLogs(), await App().GetWSLogStats(), await App().GetTailerStats());
    requestAnimationFrame(syncWindowSize);

    window.runtime.EventsOn('parser:status', updateStatusUI);
    window.runtime.EventsOn('parser:watch_keys', updateWatchKeysUI);
    window.runtime.EventsOn('tailer:stats', (st) => window.ParserFeed.setTailerStats(st));
    window.runtime.EventsOn('ws:log', (entry) => {
      const vis = el.settingsPanel.classList.contains('open') && activeTab === 'feed';
      window.ParserFeed.onEntry(entry, vis);
    });
  }

  document.addEventListener('mousemove', (e) => {
    if (document.body.classList.contains('locked') || el.settingsPanel.classList.contains('open')) return;
    if (!el.hudRoot.firstElementChild || el.topStrip.matches(':hover')) return;
    const midX = window.innerWidth / 2, midY = window.innerHeight / 2, dz = 14;
    let v = activeCorner[0], h = activeCorner[1];
    if (e.clientY < midY - dz) v = 't'; else if (e.clientY > midY + dz) v = 'b';
    if (e.clientX < midX - dz) h = 'l'; else if (e.clientX > midX + dz) h = 'r';
    const next = `${v}${h}`;
    if (next !== activeCorner) { activeCorner = next; applyCornerClass(el.topStrip, next); }
  });

  el.hudRoot.addEventListener('click', (e) => {
    const t = e.target.closest('[data-click]');
    if (t) App().SendOverlayClick(t.getAttribute('data-click'));
  });
  const toggleReveal = () => { tokenVisible = !tokenVisible; renderTokenDisplay(); };
  el.btnRevealToken.addEventListener('click', toggleReveal);
  el.btnStandbyReveal.addEventListener('click', toggleReveal);
  el.tokenBox.addEventListener('click', () => copyWsToken(el.btnStandbyCopy));
  el.btnStandbyCopy.addEventListener('click', () => copyWsToken(el.btnStandbyCopy));
  el.btnCopyToken.addEventListener('click', () => copyWsToken(el.btnCopyToken));
  el.btnRegenToken.addEventListener('click', async () => {
    if (!window.confirm('Generate a new local WS token?\nYou will need to re-pair the Webapp (Open Webapp) and paste the new token into Entropic Bridge.')) return;
    currentCfg = await App().RegenerateWSToken();
    tokenVisible = true;
    renderTokenDisplay();
  });

  const openWebapp = () => { void App().OpenWebapp(); };
  $('btnOpenWebappStandby').addEventListener('click', openWebapp);
  $('btnOpenWebappCfg').addEventListener('click', openWebapp);
  $('btnGatherStandby').addEventListener('click', () => void App().GatherHUDs());
  $('btnGatherHuds').addEventListener('click', () => void App().GatherHUDs());
  document.querySelectorAll('.snapRow button[data-snap]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const slot = Number(btn.closest('.snapRow')?.dataset.slot) || 1;
      void App().SnapHUD(slot, btn.dataset.snap);
    });
  });

  $('btnLock').addEventListener('click', () => App().ToggleClickThroughAt(activeCorner));
  $('btnQuit').addEventListener('click', () => App().QuitApp());
  el.btnCfg.addEventListener('click', () => togglePanel('cfg'));
  el.btnFeed.addEventListener('click', () => togglePanel('feed'));
  el.tabBtnCfg.addEventListener('click', () => setTab('cfg'));
  el.tabBtnFeed.addEventListener('click', () => setTab('feed'));
  $('btnClosePanel').addEventListener('click', closePanel);
  el.inpChatLog.addEventListener('change', () => void refreshChatLogStatus(el.inpChatLog.value));
  $('btnPickLog').addEventListener('click', async () => { const p = await App().PickChatLog(); if (p) { el.inpChatLog.value = p; void refreshChatLogStatus(p); } });
  $('btnPickDir').addEventListener('click', async () => { const d = await App().PickBackupDir(); if (d) el.inpBackupDir.value = d; });
  $('btnOpenDir').addEventListener('click', () => void App().OpenBackupDir(el.inpBackupDir.value.trim()));
  $('btnSaveCfg').addEventListener('click', async () => {
    if (!currentCfg) return;
    currentCfg = await App().SaveConfig({
      ...currentCfg,
      chat_log_path: el.inpChatLog.value.trim(),
      saved_sessions_dir: el.inpBackupDir.value.trim(),
      lock_shortcut: el.selLockShortcut.value,
    });
    void refreshChatLogStatus(currentCfg.chat_log_path);
    closePanel();
  });

  window.addEventListener('resize', () => {
    if (Date.now() < ignoreResizeUntil || !el.hudRoot.firstElementChild || baseRenderedW <= 0 || baseRenderedH <= 0 || el.settingsPanel.classList.contains('open')) return;
    const ratio = Math.min(Math.max(160, window.innerWidth - 4) / baseRenderedW, Math.max(60, window.innerHeight - 4) / baseRenderedH);
    const targetScale = Math.max(0.5, Math.min(1.4, currentHudScale * ratio));
    el.hudRoot.style.transformOrigin = 'top left';
    el.hudRoot.style.transform = `scale(${(targetScale / currentHudScale).toFixed(4)})`;
    clearTimeout(userResizeTimer);
    userResizeTimer = setTimeout(() => {
      const snapped = Math.round(targetScale * 20) / 20;
      if (Math.abs(snapped - currentHudScale) >= 0.01) App().SendOverlayClick(`setScale:${snapped.toFixed(2)}`);
      else { el.hudRoot.style.transform = ''; syncWindowSize(); }
    }, 180);
  });

  window.addEventListener('DOMContentLoaded', init);
})();
