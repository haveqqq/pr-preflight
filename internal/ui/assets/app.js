(() => {
  'use strict';

  const HISTORY_KEY = 'pr-preflight:history:v1';
  const LANG_KEY = 'pr-preflight:lang:v1';
  const HISTORY_MAX = 10;
  const REPO_RE = /^[A-Za-z0-9._-]+\/[A-Za-z0-9._-]+$/;
  const LANGS = ['zh', 'en'];

  const $ = (id) => document.getElementById(id);
  const el = {
    form: $('check-form'),
    repo: $('repo'),
    issue: $('issue'),
    base: $('base'),
    repoError: $('repo-error'),
    submit: $('submit'),
    progress: $('progress'),
    progressText: $('progress-text'),
    errorBox: $('error-box'),
    errorMessage: $('error-message'),
    errorHint: $('error-hint'),
    results: $('results'),
    verdict: $('verdict'),
    verdictLevel: $('verdict-level'),
    verdictRepo: $('verdict-repo'),
    verdictCounts: $('verdict-counts'),
    cards: $('cards'),
    nextSteps: $('next-steps-list'),
    exportJson: $('export-json'),
    copyCli: $('copy-cli'),
    openRepo: $('open-repo'),
    actionNote: $('action-note'),
    historyToggle: $('history-toggle'),
    historyCount: $('history-count'),
    history: $('history'),
    historyList: $('history-list'),
    historyEmpty: $('history-empty'),
    historyClear: $('history-clear'),
    historyClose: $('history-close'),
    warnBanner: $('warn-banner'),
    warnDetail: $('warn-detail'),
    langToggle: $('lang-toggle'),
  };

  let current = null;
  let busy = false;
  let tickTimer = null;
  let tickStart = 0;
  let progressRepo = '';
  let lastError = '';
  let noteRender = null;
  let exposedHost = '';
  let dict = null;
  let lang = 'zh';

  /* ---------- i18n ---------- */

  // lookup returns the copy for the active language, or null when the table
  // has not loaded (markup keeps its Chinese text in that case).
  function lookup(key) {
    if (!dict || !dict[lang]) return null;
    return Object.prototype.hasOwnProperty.call(dict[lang], key) ? dict[lang][key] : null;
  }

  function t(key) {
    const s = lookup(key);
    return s == null ? key : s;
  }

  // fill replaces {name} placeholders with vars.
  function fill(template, vars) {
    return String(template).replace(/\{(\w+)\}/g, (m, name) => (
      vars && Object.prototype.hasOwnProperty.call(vars, name) ? String(vars[name]) : m
    ));
  }

  function tr(key, vars) {
    return fill(t(key), vars);
  }

  // detectLang: the saved choice wins, otherwise Chinese browsers get Chinese
  // and everything else English.
  function detectLang() {
    try {
      const saved = localStorage.getItem(LANG_KEY);
      if (LANGS.includes(saved)) return saved;
    } catch {
      // storage blocked: fall back to the browser language
    }
    const list = navigator.languages && navigator.languages.length
      ? navigator.languages
      : [navigator.language || ''];
    return /^zh/i.test(String(list[0] || '')) ? 'zh' : 'en';
  }

  function setLang(next) {
    lang = next;
    try {
      localStorage.setItem(LANG_KEY, next);
    } catch {
      // private mode: the choice just will not survive a reload
    }
    paint();
  }

  // paint re-applies the copy table to markup and to everything already on
  // screen, so switching language never needs a reload or a re-check.
  function paint() {
    document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en';

    for (const node of document.querySelectorAll('[data-i18n]')) {
      const text = lookup(node.dataset.i18n);
      if (text != null) node.textContent = text;
    }
    for (const attr of ['title', 'placeholder', 'aria-label']) {
      const selector = `[data-i18n-${attr}]`;
      for (const node of document.querySelectorAll(selector)) {
        const text = lookup(node.getAttribute(`data-i18n-${attr}`));
        if (text != null) node.setAttribute(attr, text);
      }
    }

    if (current) paintReport(current);
    if (lastError) {
      el.errorMessage.textContent = lastError;
      el.errorHint.textContent = hintFor(lastError);
    }
    if (progressRepo) tick();
    if (exposedHost) el.warnDetail.textContent = tr('warn.detail', { host: exposedHost });
    el.actionNote.textContent = noteRender ? noteRender() : '';
    renderHistory();
  }

  async function loadStrings() {
    try {
      const res = await fetch('/i18n.json');
      if (!res.ok) return;
      const data = await res.json();
      if (data && typeof data === 'object') dict = data;
    } catch {
      // keep the Chinese markup as the fallback
    }
  }

  /* ---------- form ---------- */

  function setFieldError(message, target) {
    el.repoError.textContent = message;
    el.repoError.hidden = false;
    el.repo.setAttribute('aria-invalid', 'true');
    (target || el.repo).focus();
  }

  function clearFieldError() {
    el.repoError.textContent = '';
    el.repoError.hidden = true;
    el.repo.removeAttribute('aria-invalid');
  }

  // readForm returns the normalized request, or null after surfacing a field error.
  function readForm() {
    clearFieldError();
    const repo = el.repo.value.trim();
    if (!repo) {
      setFieldError(t('form.repoRequired'));
      return null;
    }
    if (!REPO_RE.test(repo) || repo.split('/').some((seg) => seg === '.' || seg === '..')) {
      setFieldError(t('form.repoInvalid'));
      return null;
    }
    let issue = 0;
    const rawIssue = el.issue.value.trim();
    if (rawIssue) {
      issue = Number(rawIssue);
      if (!Number.isInteger(issue) || issue < 1) {
        setFieldError(t('form.issueInvalid'), el.issue);
        return null;
      }
    }
    return { repo, issue, base: el.base.value.trim() };
  }

  async function onSubmit(event) {
    event.preventDefault();
    if (busy) return;
    const req = readForm();
    if (!req) return;

    hideError();
    busy = true;
    el.submit.disabled = true;
    startProgress(req.repo);
    try {
      const body = { repo: req.repo };
      if (req.issue) body.issue = req.issue;
      if (req.base) body.base = req.base;

      const res = await fetch('/api/check', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
      const text = await res.text();
      let data = null;
      try {
        data = JSON.parse(text);
      } catch {
        data = null;
      }
      if (!res.ok) {
        const msg = (data && data.error) || `HTTP ${res.status} ${text.slice(0, 300)}`;
        showError(msg);
        return;
      }
      if (!data || typeof data !== 'object' || !Array.isArray(data.results)) {
        showError(tr('progress.parseError', { body: text.slice(0, 300) }));
        return;
      }
      renderReport(data);
      saveHistory(data);
    } catch (err) {
      showError(err && err.message ? err.message : String(err));
    } finally {
      stopProgress();
      busy = false;
      el.submit.disabled = false;
    }
  }

  /* ---------- progress ---------- */

  function startProgress(repo) {
    progressRepo = repo;
    tickStart = Date.now();
    el.progress.hidden = false;
    tick();
    tickTimer = setInterval(tick, 1000);
  }

  function tick() {
    const secs = Math.round((Date.now() - tickStart) / 1000);
    const label = tr('progress.running', { repo: progressRepo });
    el.progressText.textContent = secs >= 3 ? tr('progress.line', { label, secs }) : label;
  }

  function stopProgress() {
    if (tickTimer) clearInterval(tickTimer);
    tickTimer = null;
    progressRepo = '';
    el.progress.hidden = true;
  }

  /* ---------- errors ---------- */

  function hintFor(message) {
    if (/未找到 gh CLI/i.test(message)) return t('hint.noGh');
    if (/not logged in|gh auth login|authentication|bad credentials|HTTP 401/i.test(message)) {
      return t('hint.notLoggedIn');
    }
    if (/HTTP 40[34]|not found|404/i.test(message)) return t('hint.notFound');
    if (/已有检查在运行|429/i.test(message)) return t('hint.busy');
    if (/failed to fetch|networkerror|network error/i.test(message)) return t('hint.network');
    return t('hint.generic');
  }

  function showError(message) {
    lastError = message;
    el.errorMessage.textContent = message;
    el.errorHint.textContent = hintFor(message);
    el.errorBox.hidden = false;
    el.results.hidden = true;
    el.errorBox.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  }

  function hideError() {
    lastError = '';
    el.errorBox.hidden = true;
    el.errorMessage.textContent = '';
    el.errorHint.textContent = '';
  }

  /* ---------- report ---------- */

  function levelLabel(raw) {
    switch (String(raw || '').toUpperCase()) {
      case 'PASS': return t('level.pass');
      case 'WARN': return t('level.warn');
      case 'BLOCK': return t('level.block');
      default: return raw || '—';
    }
  }

  function renderReport(report, scroll = true) {
    current = report;
    paintReport(report);
    el.results.hidden = false;
    if (scroll) el.results.scrollIntoView({ behavior: 'smooth', block: 'start' });
  }

  // paintReport fills an already visible result area from state; it never
  // toggles visibility so a language switch does not move the page.
  function paintReport(report) {
    const level = String(report.verdict || 'PASS').toLowerCase();
    el.verdict.className = 'verdict verdict-' + level;
    el.verdictLevel.className = 'badge ' + level;
    el.verdictLevel.textContent = report.verdict ? levelLabel(report.verdict) : '—';

    const bits = [report.repo];
    if (report.issue) bits.push('issue #' + report.issue);
    bits.push('base ' + report.base);
    if (report.default_branch && report.default_branch !== report.base) {
      bits.push(tr('verdict.defaultBranch', { branch: report.default_branch }));
    }
    el.verdictRepo.textContent = bits.join('  ·  ');

    const counts = report.counts || { block: 0, warn: 0, pass: 0 };
    el.verdictCounts.textContent = tr('verdict.counts', counts);

    el.cards.replaceChildren(...(report.results || []).map(cardFor));
    el.nextSteps.replaceChildren(...(report.suggestions || []).map((step) => {
      const li = document.createElement('li');
      li.textContent = step;
      return li;
    }));

    el.openRepo.href = 'https://github.com/' + report.repo;
    el.openRepo.textContent = tr('verdict.openRepo', { repo: report.repo });
  }

  function cardFor(res) {
    const level = String(res.level || 'WARN').toLowerCase();
    const card = document.createElement('article');
    card.className = 'card result level-' + level;

    const head = document.createElement('header');
    head.className = 'result-head';
    const badge = document.createElement('span');
    badge.className = 'badge ' + level;
    badge.textContent = levelLabel(res.level);
    const title = document.createElement('h3');
    title.textContent = res.name || res.id;
    const id = document.createElement('span');
    id.className = 'result-id';
    id.textContent = res.id || '';
    head.append(badge, title, id);
    card.append(head);

    const message = document.createElement('p');
    message.className = 'message';
    message.textContent = res.message || '';
    card.append(message);

    if (Array.isArray(res.evidence) && res.evidence.length) {
      const list = document.createElement('ul');
      list.className = 'evidence';
      for (const ev of res.evidence) {
        const li = document.createElement('li');
        const loc = document.createElement('span');
        loc.className = 'evidence-loc';
        loc.textContent = ev.line ? `${ev.file}:${ev.line}` : ev.file;
        li.append(loc);
        if (ev.snippet) {
          const quote = document.createElement('q');
          quote.textContent = ev.snippet;
          li.append(quote);
        }
        list.append(li);
      }
      card.append(list);
    }

    if (Array.isArray(res.skipped) && res.skipped.length) {
      const p = document.createElement('p');
      p.className = 'skipped';
      p.textContent = t('card.skipped');
      for (const name of res.skipped) {
        const code = document.createElement('code');
        code.textContent = name;
        p.append(code);
      }
      card.append(p);
    }

    if (res.suggestion) {
      const p = document.createElement('p');
      p.className = 'suggestion';
      p.textContent = tr('card.suggestion', { text: res.suggestion });
      card.append(p);
    }

    return card;
  }

  /* ---------- actions ---------- */

  function cliCommand(report) {
    let cmd = 'pr-preflight check ' + report.repo;
    if (report.issue) cmd += ' --issue ' + report.issue;
    if (report.base) cmd += ' --base ' + report.base;
    return cmd;
  }

  async function copyText(text) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      const area = document.createElement('textarea');
      area.value = text;
      area.setAttribute('readonly', '');
      area.style.position = 'fixed';
      area.style.opacity = '0';
      document.body.append(area);
      area.select();
      let ok = false;
      try {
        ok = document.execCommand('copy');
      } catch {
        ok = false;
      }
      area.remove();
      return ok;
    }
  }

  // setNote records how to render the action note, so a language switch can
  // rebuild it instead of leaving stale copy on screen.
  function setNote(render) {
    noteRender = render;
    el.actionNote.textContent = render ? render() : '';
  }

  function exportJSON() {
    if (!current) return;
    const name = 'pr-preflight-' + current.repo.replace('/', '-') + '.json';
    const blob = new Blob([JSON.stringify(current, null, 2) + '\n'], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = name;
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    setNote(() => tr('note.exported', { name }));
  }

  async function copyCommand() {
    if (!current) return;
    const cmd = cliCommand(current);
    const ok = await copyText(cmd);
    setNote(() => (ok ? tr('note.copied', { cmd }) : tr('note.copyFailed', { cmd })));
  }

  /* ---------- history ---------- */

  function loadHistory() {
    try {
      const raw = localStorage.getItem(HISTORY_KEY);
      const list = raw ? JSON.parse(raw) : [];
      if (!Array.isArray(list)) return [];
      return list.filter((item) => item && item.report && item.report.repo);
    } catch {
      return [];
    }
  }

  function saveHistory(report) {
    const item = {
      at: Date.now(),
      repo: report.repo,
      issue: report.issue || 0,
      base: report.base || '',
      verdict: report.verdict,
      counts: report.counts,
      report,
    };
    let list = loadHistory().filter(
      (old) => !(old.repo === item.repo && (old.issue || 0) === item.issue && (old.base || '') === item.base),
    );
    list.unshift(item);
    list = list.slice(0, HISTORY_MAX);
    try {
      localStorage.setItem(HISTORY_KEY, JSON.stringify(list));
    } catch {
      // quota or privacy mode: history is a convenience, not a requirement
    }
    renderHistory(list);
  }

  function renderHistory(list) {
    const items = list || loadHistory();
    el.historyCount.textContent = String(items.length);
    el.historyEmpty.hidden = items.length > 0;
    el.historyList.replaceChildren(...items.map(historyItem));
  }

  function historyItem(item) {
    const li = document.createElement('li');
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'history-item';

    const repo = document.createElement('span');
    repo.className = 'history-repo';
    repo.textContent = item.repo + (item.issue ? ' #' + item.issue : '') + (item.base ? ' → ' + item.base : '');

    const badge = document.createElement('span');
    const level = String(item.verdict || '').toLowerCase();
    badge.className = 'badge ' + level;
    badge.textContent = levelLabel(item.verdict);

    const meta = document.createElement('span');
    meta.className = 'history-meta';
    const counts = item.counts || { block: 0, warn: 0, pass: 0 };
    meta.textContent = `${counts.block}/${counts.warn}/${counts.pass} · ${formatAgo(item.at)}`;

    button.append(repo, badge, meta);
    button.addEventListener('click', () => restoreHistory(item));
    li.append(button);
    return li;
  }

  function restoreHistory(item) {
    el.repo.value = item.repo;
    el.issue.value = item.issue ? String(item.issue) : '';
    el.base.value = item.base || '';
    clearFieldError();
    hideError();
    setNote(null);
    renderReport(item.report);
  }

  function formatAgo(ts) {
    if (!ts) return '';
    const diff = Date.now() - ts;
    if (diff < 60e3) return t('time.justNow');
    if (diff < 3600e3) return tr('time.minutesAgo', { n: Math.floor(diff / 60e3) });
    if (diff < 86400e3) return tr('time.hoursAgo', { n: Math.floor(diff / 3600e3) });
    const d = new Date(ts);
    const pad = (n) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  }

  function toggleHistory(force) {
    const open = typeof force === 'boolean' ? force : el.history.hidden;
    el.history.hidden = !open;
    el.historyToggle.setAttribute('aria-expanded', String(open));
  }

  function clearHistory() {
    try {
      localStorage.removeItem(HISTORY_KEY);
    } catch {
      // ignore: nothing to clear when storage is unavailable
    }
    renderHistory([]);
  }

  /* ---------- health ---------- */

  async function checkHealth() {
    try {
      const res = await fetch('/api/health');
      if (!res.ok) return;
      const data = await res.json();
      if (data && data.exposed) {
        exposedHost = location.host;
        el.warnDetail.textContent = tr('warn.detail', { host: exposedHost });
        el.warnBanner.hidden = false;
      }
    } catch {
      // advisory only; a real check failure is reported in the page
    }
  }

  /* ---------- boot ---------- */

  el.form.addEventListener('submit', onSubmit);
  el.exportJson.addEventListener('click', exportJSON);
  el.copyCli.addEventListener('click', copyCommand);
  el.historyToggle.addEventListener('click', () => toggleHistory());
  el.historyClose.addEventListener('click', () => toggleHistory(false));
  el.historyClear.addEventListener('click', clearHistory);
  el.langToggle.addEventListener('click', () => setLang(lang === 'zh' ? 'en' : 'zh'));

  for (const chip of document.querySelectorAll('.chip[data-repo]')) {
    chip.addEventListener('click', () => {
      el.repo.value = chip.dataset.repo;
      clearFieldError();
      el.form.requestSubmit();
    });
  }

  (async () => {
    lang = detectLang();
    paint();
    await loadStrings();
    paint();
    await checkHealth();
  })();
})();
