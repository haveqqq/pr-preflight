(() => {
  'use strict';

  const HISTORY_KEY = 'pr-preflight:history:v1';
  const HISTORY_MAX = 10;
  const REPO_RE = /^[A-Za-z0-9._-]+\/[A-Za-z0-9._-]+$/;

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
  };

  let current = null;
  let busy = false;
  let tickTimer = null;
  let tickStart = 0;
  let progressLabel = '';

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
      setFieldError('仓库不能为空，格式 owner/repo');
      return null;
    }
    if (!REPO_RE.test(repo) || repo.split('/').some((seg) => seg === '.' || seg === '..')) {
      setFieldError('仓库必须是 owner/repo 形式，只含字母、数字、- _ .');
      return null;
    }
    let issue = 0;
    const rawIssue = el.issue.value.trim();
    if (rawIssue) {
      issue = Number(rawIssue);
      if (!Number.isInteger(issue) || issue < 1) {
        setFieldError('Issue 必须是正整数', el.issue);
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
        showError('服务返回了无法解析的响应：' + text.slice(0, 300));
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
    progressLabel = '正在检查 ' + repo + '…';
    tickStart = Date.now();
    el.progress.hidden = false;
    tick();
    tickTimer = setInterval(tick, 1000);
  }

  function tick() {
    const secs = Math.round((Date.now() - tickStart) / 1000);
    el.progressText.textContent = secs >= 3 ? `${progressLabel}  已用 ${secs}s` : progressLabel;
  }

  function stopProgress() {
    if (tickTimer) clearInterval(tickTimer);
    tickTimer = null;
    el.progress.hidden = true;
  }

  /* ---------- errors ---------- */

  const HINTS = [
    [/未找到 gh CLI/i, '没有 gh CLI：安装 gh 并运行 gh auth login，或设置 GITHUB_TOKEN / GH_TOKEN 后重启服务。'],
    [/not logged in|gh auth login|authentication|bad credentials|HTTP 401/i, '看起来 gh 未登录：在终端运行 gh auth login，或设置 GITHUB_TOKEN 后重启服务。'],
    [/HTTP 40[34]|not found|404/i, '仓库不存在、名字写错了，或当前账号没有访问权限（私有仓库）。'],
    [/已有检查在运行|429/i, '等上一个检查跑完再提交。'],
    [/failed to fetch|networkerror|network error/i, '连不上后端：确认 pr-preflight ui 进程还在运行。'],
  ];

  function hintFor(message) {
    for (const [pattern, hint] of HINTS) {
      if (pattern.test(message)) return hint;
    }
    return '把消息里的 gh 命令复制到终端手动跑一次，能区分是登录态、网络还是仓库权限问题。';
  }

  function showError(message) {
    el.errorMessage.textContent = message;
    el.errorHint.textContent = hintFor(message);
    el.errorBox.hidden = false;
    el.results.hidden = true;
    el.errorBox.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  }

  function hideError() {
    el.errorBox.hidden = true;
    el.errorMessage.textContent = '';
    el.errorHint.textContent = '';
  }

  /* ---------- report ---------- */

  function renderReport(report) {
    current = report;
    const level = String(report.verdict || 'PASS').toLowerCase();
    el.verdict.className = 'verdict verdict-' + level;
    el.verdictLevel.className = 'badge ' + level;
    el.verdictLevel.textContent = report.verdict || '—';

    const bits = [report.repo];
    if (report.issue) bits.push('issue #' + report.issue);
    bits.push('base ' + report.base);
    if (report.default_branch && report.default_branch !== report.base) {
      bits.push('默认 ' + report.default_branch);
    }
    el.verdictRepo.textContent = bits.join('  ·  ');

    const counts = report.counts || { block: 0, warn: 0, pass: 0 };
    el.verdictCounts.textContent = `${counts.block} 阻塞 · ${counts.warn} 警告 · ${counts.pass} 通过`;

    el.cards.replaceChildren(...(report.results || []).map(cardFor));
    el.nextSteps.replaceChildren(...(report.suggestions || []).map((step) => {
      const li = document.createElement('li');
      li.textContent = step;
      return li;
    }));

    el.openRepo.href = 'https://github.com/' + report.repo;
    el.openRepo.textContent = '打开 ' + report.repo;

    el.results.hidden = false;
    el.results.scrollIntoView({ behavior: 'smooth', block: 'start' });
  }

  function cardFor(res) {
    const level = String(res.level || 'WARN').toLowerCase();
    const card = document.createElement('article');
    card.className = 'card result level-' + level;

    const head = document.createElement('header');
    head.className = 'result-head';
    const badge = document.createElement('span');
    badge.className = 'badge ' + level;
    badge.textContent = res.level || '—';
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
      p.textContent = '被跳过的工作流：';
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
      p.textContent = '建议：' + res.suggestion;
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
    el.actionNote.textContent = '已导出 ' + name;
  }

  async function copyCommand() {
    if (!current) return;
    const cmd = cliCommand(current);
    const ok = await copyText(cmd);
    el.actionNote.textContent = ok ? '已复制：' + cmd : '复制失败，手动执行：' + cmd;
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
    badge.textContent = item.verdict || '—';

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
    el.actionNote.textContent = '';
    renderReport(item.report);
  }

  function formatAgo(ts) {
    if (!ts) return '';
    const diff = Date.now() - ts;
    if (diff < 60e3) return '刚刚';
    if (diff < 3600e3) return Math.floor(diff / 60e3) + ' 分钟前';
    if (diff < 86400e3) return Math.floor(diff / 3600e3) + ' 小时前';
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
        el.warnDetail.textContent =
          `当前地址 ${location.host}：同一网络内任何人都能打开本页并触发检查，会消耗你的 GitHub API 配额。` +
          '检查是只读的，不会改仓库；仅在你信任当前网络时使用。';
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

  for (const chip of document.querySelectorAll('.chip[data-repo]')) {
    chip.addEventListener('click', () => {
      el.repo.value = chip.dataset.repo;
      clearFieldError();
      el.form.requestSubmit();
    });
  }

  renderHistory();
  checkHealth();
})();
