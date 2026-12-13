#!/usr/bin/env node
/**
 * pr-preflight (Agent Skill)
 *
 * Reads a repository's contribution rules before a pull request is opened:
 * policy phrases, PR template, base branch, CI branch filters, issue state and
 * maintainer activity.
 *
 * Zero dependencies. Node 18+. Every GitHub read goes through the logged-in
 * `gh` CLI, so no token handling lives here.
 *
 *   node preflight.mjs <owner/repo> [--issue N] [--base BRANCH] [--json]
 *
 * Exit codes: 0 PASS, 1 WARN, 2 BLOCK (and 2 for invalid input / gh errors).
 */

import { spawnSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

export const PASS = 'PASS';
export const WARN = 'WARN';
export const BLOCK = 'BLOCK';

const EXIT_CODE = { [PASS]: 0, [WARN]: 1, [BLOCK]: 2 };

// ---------------------------------------------------------------------------
// Errors

/** Bad CLI input. The message is meant for the user verbatim. */
export class UsageError extends Error {}

/** A gh / network failure, with an actionable one-line hint. */
export class GhError extends Error {
  constructor(message, hint = '') {
    super(message);
    this.hint = hint;
  }
}

/** The API answered 404. */
export class NotFoundError extends Error {}

// ---------------------------------------------------------------------------
// Rule registry (report order, ids match the Go CLI)

export const RULES = [
  { id: 'policy-contribution', name: '贡献政策', level: BLOCK, summary: 'CONTRIBUTING/README 明确拒收外部 PR' },
  { id: 'policy-ai', name: 'AI 政策', level: WARN, summary: '提到 AI/LLM/自动化 PR 的政策，需人工核对' },
  { id: 'policy-process', name: '前置流程', level: WARN, summary: '要求先讨论、先开 issue 或 /claim 认领' },
  { id: 'pr-template', name: 'PR 模板', level: WARN, summary: '存在模板时列出提交必含段落' },
  { id: 'base-branch', name: '目标分支', level: BLOCK, summary: 'CONTRIBUTING 指定的目标分支与 base 不一致' },
  { id: 'default-branch', name: '默认分支', level: PASS, summary: '仓库默认分支' },
  { id: 'ci-branch', name: 'CI 触发分支', level: WARN, summary: 'base 分支不会触发 pull_request 工作流' },
  { id: 'issue-is-pr', name: 'issue 实为 PR', level: BLOCK, summary: '--issue 指向的是 PR 编号' },
  { id: 'issue-closed', name: 'issue 已关闭', level: BLOCK, summary: 'issue 状态为 closed' },
  { id: 'issue-claimed', name: 'issue 已被认领', level: WARN, summary: 'issue 已有 assignee' },
  { id: 'issue-linked-pr', name: '已有联动 PR', level: WARN, summary: 'timeline 里有 open 的 cross-referenced PR' },
  { id: 'issue-claim-comment', name: '评论中有人认领', level: WARN, summary: '评论出现 /claim、认领、I\'ll take 等' },
  { id: 'maintainer-activity', name: '维护者活跃度', level: WARN, summary: '近 30 天合并数为 0 或近 20 个关闭 PR 全未合并' },
  { id: 'github-access', name: 'GitHub 访问', level: WARN, summary: '部分 API 读取失败，结论可能不完整' },
];

const RULE_BY_ID = new Map(RULES.map((r) => [r.id, r]));

/** newResult builds a result whose name comes from the registry. */
export function newResult(id, level, message, evidence = []) {
  const rule = RULE_BY_ID.get(id) || { id, name: id };
  return { id, name: rule.name, level, message, evidence };
}

/** verdict folds every result into the worst level present. */
export function verdictOf(results) {
  let v = PASS;
  for (const r of results) {
    if (r.level === BLOCK) return BLOCK;
    if (r.level === WARN) v = WARN;
  }
  return v;
}

/** exitCode maps a level to the 0/1/2 contract. */
export function exitCodeOf(level) {
  return EXIT_CODE[level] ?? 2;
}

/** orderResults sorts results into registry order so output is stable. */
export function orderResults(results) {
  const rank = new Map(RULES.map((r, i) => [r.id, i]));
  const key = (id) => (rank.has(id) ? rank.get(id) : RULES.length);
  return [...results].sort((a, b) => key(a.id) - key(b.id));
}

/** nextSteps collects actionable suggestions, deduped and capped at 5. */
export function nextSteps(results) {
  const seen = new Set();
  const steps = [];
  for (const r of results) {
    if (r.level === PASS || !r.suggestion || seen.has(r.suggestion)) continue;
    seen.add(r.suggestion);
    steps.push(r.suggestion);
    if (steps.length === 5) break;
  }
  return steps.length ? steps : ['没有发现阻塞项，可以开 PR'];
}

// ---------------------------------------------------------------------------
// Contribution docs

const POLICY_FILES = [
  'CONTRIBUTING.md',
  '.github/CONTRIBUTING.md',
  'docs/CONTRIBUTING.md',
  'README.md',
  '.github/PULL_REQUEST_TEMPLATE.md',
  '.github/pull_request_template.md',
  'pull_request_template.md',
];

const TEMPLATE_DIR = '.github/PULL_REQUEST_TEMPLATE';

const BLOCK_PHRASES = ['no pull requests', 'do not open', 'not accepting contributions', '不接受 pr'];
const AI_PHRASES = ['ai-generated', 'ai generated', 'llm', 'chatgpt', 'copilot', 'automated pr', '不要用 ai', 'ai 生成'];
const PROCESS_PHRASES = [
  'human note', '本人说明', 'discuss first', 'open an issue first', '/claim', '先讨论', '先提 issue',
];

const MAX_EVIDENCE = 6;
const MAX_EXCERPT = 160;

// "do not open" alone is too generic (it is used for security issue channels),
// so that phrase only counts when the line is about pull requests.
const PR_MENTION = /\bprs?\b|pull request/i;
const PHRASE_CONTEXT = new Map([['do not open', PR_MENTION]]);

/** excerpt trims markdown noise and caps the evidence snippet. */
export function excerpt(line) {
  let s = String(line).replace(/\r/g, '').trim();
  s = s.replace(/^[#>\-*|\s]+/, '');
  return s.length > MAX_EXCERPT ? s.slice(0, MAX_EXCERPT) + '…' : s;
}

function containsFold(line, phrase) {
  return line.toLowerCase().includes(phrase.toLowerCase());
}

/** collect finds every occurrence of each phrase, in file then line order. */
function collect(files, phrases) {
  const out = [];
  let last = '';
  for (const f of files) {
    const lines = f.content.split('\n');
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      for (const phrase of phrases) {
        if (!containsFold(line, phrase)) continue;
        const guard = PHRASE_CONTEXT.get(phrase);
        if (guard && !guard.test(line)) continue;
        const key = `${f.path}:${i + 1}`;
        if (key === last) continue; // one evidence line per file:line
        last = key;
        out.push({ phrase, evidence: { file: f.path, line: i + 1, text: excerpt(line) } });
      }
    }
  }
  return out.slice(0, MAX_EVIDENCE);
}

function flatten(hits) {
  const evidence = hits.map((h) => h.evidence);
  const phrases = [];
  const seen = new Set();
  for (const h of hits) {
    if (seen.has(h.phrase)) continue;
    seen.add(h.phrase);
    phrases.push(`"${h.phrase}"`);
  }
  return { evidence, phrases };
}

/** scanPolicy greps every policy file for the built-in phrase classes. */
export function scanPolicy(files, extraBlock = []) {
  const blockHits = collect(files, [...BLOCK_PHRASES, ...extraBlock]);
  const aiHits = collect(files, AI_PHRASES);
  const processHits = collect(files, PROCESS_PHRASES);
  const results = [];

  if (blockHits.length) {
    const { evidence, phrases } = flatten(blockHits);
    const r = newResult('policy-contribution', BLOCK, '仓库声明不接受外部 PR：' + phrases.join(', '), evidence);
    r.suggestion = '不要提交 PR；先开 issue 询问维护者是否有例外通道';
    results.push(r);
  }
  if (aiHits.length) {
    const { evidence, phrases } = flatten(aiHits);
    const r = newResult('policy-ai', WARN, `存在 AI/自动化政策（${phrases.join(', ')}），提交前逐条核对原文`, evidence);
    r.suggestion = '人工改写并遵守政策；若禁止 AI 生成，PR 描述必须由本人撰写';
    results.push(r);
  }
  if (processHits.length) {
    const { evidence, phrases } = flatten(processHits);
    const r = newResult('policy-process', WARN, `存在前置流程要求（${phrases.join(', ')}），按顺序完成再提 PR`, evidence);
    r.suggestion = '先按文档走流程：开 issue / 讨论 / /claim，拿到同意后再提 PR';
    results.push(r);
  }
  return results;
}

/** isTemplatePath reports whether a repo path is a PR template candidate. */
export function isTemplatePath(p) {
  const lp = p.toLowerCase();
  if (lp.startsWith(TEMPLATE_DIR.toLowerCase() + '/')) return true;
  const base = lp.slice(lp.lastIndexOf('/') + 1);
  return base === 'pull_request_template.md';
}

/** scanTemplate extracts headings, checkbox count and Human Note from the first template. */
export function scanTemplate(files) {
  for (const f of files) {
    if (!isTemplatePath(f.path)) continue;
    const info = { path: f.path, sections: [], checkbox: 0, humanNote: false };
    const seen = new Set();
    for (const line of f.content.split('\n')) {
      const t = line.trim();
      if (t.startsWith('#')) {
        const title = t.replace(/^#+/, '').replace(/[#\s]+$/, '').trim();
        if (title && !seen.has(title)) {
          seen.add(title);
          info.sections.push(title);
        }
      }
      if (t.startsWith('- [') || t.startsWith('* [') || t.startsWith('+ [')) info.checkbox += 1;
      if (containsFold(t, 'human note') || containsFold(t, '本人说明')) info.humanNote = true;
    }
    return info;
  }
  return null;
}

/** checkTemplate renders the PR template finding. */
export function checkTemplate(files) {
  const ti = scanTemplate(files);
  if (!ti) return newResult('pr-template', PASS, '仓库没有 PR 模板，无需按段落填写');

  let message = '提交时必须包含以下段落：' + ti.sections.join(' / ');
  if (!ti.sections.length) message = `仓库有 PR 模板（${ti.path}），按模板原文填写`;
  if (ti.humanNote) message += '（模板要求 Human Note / 本人说明）';
  if (ti.checkbox > 0) message += `；另有 ${ti.checkbox} 个 checkbox 需自检（不阻塞）`;

  const r = newResult('pr-template', WARN, message, [{ file: ti.path }]);
  r.suggestion = '把上述段落逐条写进 PR 描述';
  return r;
}

// CONTRIBUTING may pin the PR base ("target the v1.2.9 branch"). Narrow on purpose.
const TARGET_BRANCH_PATTERNS = [
  /\b(?:base|target)\s+branch\b[^\n]{0,30}?[`"']([A-Za-z0-9][A-Za-z0-9._/-]*)[`"']/i,
  /\b(?:base|target)\s+branch\s*(?:is|:|=)\s*`?([A-Za-z0-9][A-Za-z0-9._/-]*)/i,
  /\b(?:against|onto|into|to|target)\s+the\s+[`"']([A-Za-z0-9][A-Za-z0-9._/-]*)[`"']\s+branch/i,
  /[`"']([A-Za-z0-9][A-Za-z0-9._/-]*v[0-9]+(?:\.[0-9]+)*)[`"']\s+branch/i,
];

const PLACEHOLDER_BRANCH = /^v?x(\.y(\.z)?)?$|^[<{].*[>}]$/i;

/** isPlaceholderBranch matches doc templates such as vX.Y.Z or <branch>. */
export function isPlaceholderBranch(b) {
  return PLACEHOLDER_BRANCH.test(b);
}

/** detectTargetBranch returns the first pinned base branch found, in file order. */
export function detectTargetBranch(files) {
  for (const f of files) {
    if (isTemplatePath(f.path)) continue;
    const lines = f.content.split('\n');
    for (let i = 0; i < lines.length; i++) {
      for (const re of TARGET_BRANCH_PATTERNS) {
        const m = re.exec(lines[i]);
        if (!m) continue;
        return { branch: m[1].replace(/^[`"']+|[`"']+$/g, ''), file: f.path, line: i + 1, text: excerpt(lines[i]) };
      }
    }
  }
  return null;
}

/** checkBaseBranch compares the doc-pinned target branch with the chosen base. */
export function checkBaseBranch(files, base) {
  const tb = detectTargetBranch(files);
  if (!tb) return newResult('base-branch', PASS, `贡献文档未指定目标分支，按 base=${base} 处理`);

  const ev = [{ file: tb.file, line: tb.line, text: tb.text }];
  if (isPlaceholderBranch(tb.branch)) {
    const r = newResult('base-branch', WARN,
      `贡献文档要求目标分支是「${tb.branch}」这类开发分支，而不是 ${base}，分支名需人工确认`, ev);
    r.suggestion = '找最新的 v* 开发分支，用 --base 指定';
    return r;
  }
  if (tb.branch !== base) {
    const r = newResult('base-branch', BLOCK, `贡献文档指定目标分支 ${tb.branch}，当前 base=${base}`, ev);
    r.suggestion = `改用 --base ${tb.branch}`;
    return r;
  }
  return newResult('base-branch', PASS, `贡献文档指定的目标分支与 base 一致（${base}）`, ev);
}

// ---------------------------------------------------------------------------
// GitHub Actions workflow parsing
//
// Only the `on:` block is read. A full YAML parser would be a dependency, and
// the block is always plain indentation: no anchors, no multi-document docs.

function indentOf(line) {
  return line.length - line.replace(/^[ \t]+/, '').length;
}

function isBlankOrComment(line) {
  return /^\s*(#.*)?$/.test(line);
}

/** stripComment removes a trailing `# …` that is outside quotes. */
export function stripComment(s) {
  let single = false;
  let double = false;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === "'" && !double) single = !single;
    else if (c === '"' && !single) double = !double;
    else if (c === '#' && !single && !double && (i === 0 || /\s/.test(s[i - 1]))) return s.slice(0, i);
  }
  return s;
}

function unquote(s) {
  const t = s.trim();
  if (t.length >= 2 && ((t[0] === '"' && t.at(-1) === '"') || (t[0] === "'" && t.at(-1) === "'"))) {
    return t.slice(1, -1);
  }
  return t;
}

/** splitKeyValue splits "key: value" and tolerates quoted keys. */
function splitKeyValue(line) {
  const text = stripComment(line);
  let single = false;
  let double = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (c === "'" && !double) single = !single;
    else if (c === '"' && !single) double = !double;
    else if (c === ':' && !single && !double) {
      if (i + 1 < text.length && !/\s/.test(text[i + 1])) continue; // a: b vs url https://
      return { key: unquote(text.slice(0, i)), value: text.slice(i + 1).trim() };
    }
  }
  return null;
}

/** readMapping returns key -> {value, from, to} for one indentation level. */
function readMapping(lines, from, to, indent) {
  const out = new Map();
  let i = from;
  while (i < to) {
    const raw = lines[i];
    if (isBlankOrComment(raw) || indentOf(raw) !== indent) {
      i += 1;
      continue;
    }
    const kv = splitKeyValue(raw);
    if (!kv) {
      i += 1;
      continue;
    }
    let j = i + 1;
    while (j < to && (isBlankOrComment(lines[j]) || indentOf(lines[j]) > indent)) j += 1;
    out.set(kv.key, { value: kv.value, from: i + 1, to: j });
    i = j;
  }
  return out;
}

function childIndent(lines, from, to) {
  for (let i = from; i < to; i++) {
    if (!isBlankOrComment(lines[i])) return indentOf(lines[i]);
  }
  return -1;
}

/** parseScalarList reads `[a, "b"]` or `a` into a string list. */
export function parseScalarList(value) {
  const v = stripComment(value).trim();
  if (!v) return [];
  if (v.startsWith('[')) {
    const inner = v.replace(/^\[/, '').replace(/\][^[]*$/, '');
    return splitFlow(inner).map(unquote).filter(Boolean);
  }
  return splitFlow(v).map(unquote).filter(Boolean);
}

/** splitFlow splits a flow sequence body on top-level commas. */
function splitFlow(s) {
  const parts = [];
  let cur = '';
  let single = false;
  let double = false;
  for (const c of s) {
    if (c === "'" && !double) single = !single;
    else if (c === '"' && !single) double = !double;
    if (c === ',' && !single && !double) {
      parts.push(cur);
      cur = '';
      continue;
    }
    cur += c;
  }
  parts.push(cur);
  return parts.map((p) => p.trim()).filter(Boolean);
}

/** readSequence reads a `- item` block list at the given indent. */
function readSequence(lines, from, to, indent) {
  const out = [];
  for (let i = from; i < to; i++) {
    const raw = lines[i];
    if (isBlankOrComment(raw) || indentOf(raw) !== indent) continue;
    const m = /^\s*-\s*(.*)$/.exec(stripComment(raw));
    if (!m) continue;
    const item = unquote(m[1]);
    if (item) out.push(item);
  }
  return out;
}

/** valueList reads a branch filter value: inline list, comma string or block list. */
function valueList(lines, entry) {
  if (entry.value) return parseScalarList(entry.value);
  const indent = childIndent(lines, entry.from, entry.to);
  if (indent < 0) return [];
  return readSequence(lines, entry.from, entry.to, indent);
}

/**
 * parseWorkflow extracts the pull_request trigger from a workflow file.
 * Returns null when the file has no pull_request / pull_request_target trigger.
 */
export function parseWorkflow(file, text) {
  const lines = String(text).split(/\r?\n/);
  const onIdx = lines.findIndex((l) => /^(?:"on"|'on'|on)\s*:/.test(l));
  if (onIdx < 0) return null;

  const inline = stripComment(lines[onIdx].replace(/^(?:"on"|'on'|on)\s*:/, '')).trim();

  // `on: pull_request` / `on: [push, pull_request]`
  if (inline.startsWith('[')) {
    const events = parseScalarList(inline);
    const trigger = events.find((e) => e === 'pull_request' || e === 'pull_request_target');
    return trigger ? { file, trigger, allBranches: true, branches: [], branchesIgnore: [] } : null;
  }
  if (inline && !inline.startsWith('{')) {
    if (inline !== 'pull_request' && inline !== 'pull_request_target') return null;
    return { file, trigger: inline, allBranches: true, branches: [], branchesIgnore: [] };
  }
  if (inline.startsWith('{')) {
    // Flow mapping (`on: {pull_request: {branches: [main]}}`) is rare; treat the
    // filter as unknown so the check never invents a skip.
    return /pull_request/.test(inline)
      ? { file, trigger: 'pull_request', allBranches: true, branches: [], branchesIgnore: [] }
      : null;
  }

  // Block form: find where the `on:` block ends.
  let end = lines.length;
  for (let i = onIdx + 1; i < lines.length; i++) {
    if (isBlankOrComment(lines[i])) continue;
    if (indentOf(lines[i]) === 0) {
      end = i;
      break;
    }
  }
  const indent = childIndent(lines, onIdx + 1, end);
  if (indent < 0) return null;
  const events = readMapping(lines, onIdx + 1, end, indent);

  const name = events.has('pull_request') ? 'pull_request'
    : events.has('pull_request_target') ? 'pull_request_target' : null;
  if (!name) return null;

  const ev = events.get(name);
  if (ev.value) {
    // `pull_request: {branches: [main]}` — unknown filter, assume all branches.
    return { file, trigger: name, allBranches: !ev.value.startsWith('['), branches: [], branchesIgnore: [] };
  }
  const filterIndent = childIndent(lines, ev.from, ev.to);
  if (filterIndent < 0) return { file, trigger: name, allBranches: true, branches: [], branchesIgnore: [] };

  const filters = readMapping(lines, ev.from, ev.to, filterIndent);
  const branches = filters.has('branches') ? valueList(lines, filters.get('branches')) : [];
  const branchesIgnore = filters.has('branches-ignore') ? valueList(lines, filters.get('branches-ignore')) : [];
  return {
    file,
    trigger: name,
    allBranches: branches.length === 0 && branchesIgnore.length === 0,
    branches,
    branchesIgnore,
  };
}

/** globToRegExp implements GitHub branch filters: `*` stops at `/`, `**` does not. */
export function globToRegExp(pattern) {
  let b = '^';
  for (let i = 0; i < pattern.length; i++) {
    const c = pattern[i];
    if (c === '*') {
      if (pattern[i + 1] === '*') {
        b += '.*';
        i += 1;
        continue;
      }
      b += '[^/]*';
    } else if (c === '?') {
      b += '[^/]';
    } else if ('+.()|[]{}^$\\'.includes(c)) {
      b += '\\' + c;
    } else {
      b += c;
    }
  }
  return new RegExp(b + '$');
}

/** matchBranch reports whether a filter pattern covers branch. */
export function matchBranch(pattern, branch) {
  try {
    return globToRegExp(pattern).test(branch);
  } catch {
    return pattern === branch;
  }
}

/** workflowTriggers reports whether the workflow runs for a PR into branch. */
export function workflowTriggers(w, branch) {
  if (w.allBranches) return true;
  if (w.branches.length) return w.branches.some((p) => matchBranch(p, branch));
  return !w.branchesIgnore.some((p) => matchBranch(p, branch));
}

/** workflowFilter renders the branch filter that decided the trigger. */
export function workflowFilter(w) {
  if (w.branches.length) return 'branches: ' + w.branches.join(', ');
  if (w.branchesIgnore.length) return 'branches-ignore: ' + w.branchesIgnore.join(', ');
  return '所有分支';
}

// ---------------------------------------------------------------------------
// Issue checks (pure: fed with already fetched JSON)

const CLAIM_PHRASES = ['/claim', '认领', "i'll take", 'i’ll take', '我来了'];

function joinLogins(logins) {
  return logins.map((l) => '@' + l).join(', ');
}

/** firstClaim returns the first comment that claims the issue. */
export function firstClaim(comments = []) {
  for (let i = 0; i < comments.length; i++) {
    const c = comments[i];
    for (const phrase of CLAIM_PHRASES) {
      if (containsFold(c.body || '', phrase)) return { comment: c, index: i, phrase };
    }
  }
  return null;
}

/** checkIssue runs every issue-level rule against already fetched JSON. */
export function checkIssue(issue, comments = [], events = []) {
  if (!issue) return [];
  const out = [];
  const ref = `#${issue.number}`;

  if (issue.pull_request) {
    out.push(newResult('issue-is-pr', BLOCK, `${ref} 是一个 PR 编号，不是 issue`, [
      { file: `api:issues/${ref}`, text: issue.pull_request.html_url },
    ]));
  }
  if (issue.state === 'closed') {
    out.push(newResult('issue-closed', BLOCK, `${ref} 已关闭，基于它提 PR 通常会被忽略`, [
      { file: `api:issues/${ref}`, text: issue.title },
    ]));
  }

  const claimed = [];
  if (issue.assignee && issue.assignee.login) claimed.push(issue.assignee.login);
  for (const a of issue.assignees || []) {
    if (a.login && claimed[0] !== a.login) claimed.push(a.login);
  }
  if (claimed.length) {
    out.push(newResult('issue-claimed', WARN, `${ref} 已被 @${claimed[0]} 认领，先确认对方进度`, [
      { file: `api:issues/${ref}`, text: 'assignees: ' + joinLogins(claimed) },
    ]));
  }

  const claim = firstClaim(comments);
  if (claim) {
    out.push(newResult('issue-claim-comment', WARN, `${ref} 的评论里有人表达了认领意向（${claim.phrase}）`, [
      {
        file: `api:issues/${ref}/comments`,
        line: claim.index + 1,
        text: `@${claim.comment.user?.login || '?'}: ${excerpt(claim.comment.body || '')}`,
      },
    ]));
  }

  const linked = [];
  for (const e of events) {
    if (e.event !== 'cross-referenced' || !e.source) continue;
    const si = e.source.issue || {};
    if (!si.pull_request || si.state !== 'open') continue;
    linked.push({ file: `api:issues/${ref}/timeline`, text: `#${si.number} [open] ${si.title}` });
  }
  if (linked.length) {
    out.push(newResult('issue-linked-pr', WARN, `${ref} 已有 ${linked.length} 个关联的 open PR，先看是否被抢先`, linked));
  }
  return out;
}

// ---------------------------------------------------------------------------
// Maintainer activity

/** checkActivity turns a merge snapshot into a result. */
export function checkActivity(a) {
  const ev = [{
    file: 'api:search/issues',
    text: `merged(30d)=${a.mergedLast30} closed20=${a.closedRecent} merged20=${a.mergedRecent} authors=${a.distinctAuthors}`,
  }];

  if (a.mergedLast30 === 0) {
    const r = newResult('maintainer-activity', WARN, '30 天无合并，可能不是活跃项目', ev);
    r.suggestion = '先确认维护者是否还在；长期无合并的仓库提 PR 大概率石沉大海';
    return r;
  }
  if (a.closedRecent >= 10 && a.mergedRecent === 0) {
    const r = newResult('maintainer-activity', WARN,
      `近 30 天合并 ${a.mergedLast30} 个，但最近 ${a.closedRecent} 个关闭 PR 全部未合并`, ev);
    r.suggestion = '合并率极低，先开 issue 问维护者的意愿';
    return r;
  }
  return newResult('maintainer-activity', PASS,
    `近 30 天合并 ${a.mergedLast30} 个 PR，近 ${a.closedRecent} 个关闭 PR 中 ${a.mergedRecent} 个被合并，涉及 ${a.distinctAuthors} 位作者`, ev);
}

// ---------------------------------------------------------------------------
// gh transport (the only network surface)

/** ghExec runs `gh` with a literal argv and captures UTF-8 output. */
export function ghExec(args) {
  const r = spawnSync('gh', args, { encoding: 'utf8', maxBuffer: 32 << 20, windowsHide: true });
  if (r.error) {
    if (r.error.code === 'ENOENT') {
      throw new GhError('未找到 gh CLI', '安装 GitHub CLI（https://cli.github.com），再运行 gh auth login');
    }
    throw new GhError(`启动 gh 失败: ${r.error.message}`, '确认 gh 可执行且 PATH 正确');
  }
  return { status: r.status ?? 1, stdout: r.stdout ?? '', stderr: r.stderr ?? '' };
}

function firstLine(s) {
  return String(s).trim().split('\n')[0] || '';
}

/**
 * createFetcher returns {file, dir, json} backed by `gh api`.
 * Pass a replacement exec to test without the network.
 */
export function createFetcher(exec = ghExec) {
  const call = (path, accept) => {
    const args = ['api', '--method', 'GET'];
    if (accept) args.push('-H', 'Accept: ' + accept);
    args.push(path);
    const r = exec(args);
    if (r.status === 0) return { status: 200, body: r.stdout };
    const err = r.stderr || '';
    if (/HTTP 404|not found/i.test(err)) return { status: 404, body: '' };
    if (/HTTP 401|HTTP 403|Bad credentials|authentication|not logged|no oauth token/i.test(err)) {
      throw new GhError(`GitHub 拒绝了请求: ${firstLine(err)}`, '运行 gh auth login，确认账号对目标仓库有读取权限');
    }
    throw new GhError(`gh api 调用失败: ${firstLine(err) || 'exit ' + r.status}`, '确认能访问 api.github.com，且 gh 已登录');
  };

  const contentsPath = (repo, p) => (p.startsWith('/') ? p.slice(1) : `repos/${repo}/contents/${p}`);
  const repoPath = (repo, p) => (p.startsWith('/') ? p.slice(1) : p === '' ? `repos/${repo}` : `repos/${repo}/${p}`);
  let currentRepo = '';

  const jsonOf = (body, path) => {
    try {
      return JSON.parse(body);
    } catch {
      throw new GhError(`解析 ${path} 的响应失败`, '可能是 gh 输出了告警文本；重试一次，或升级 gh');
    }
  };

  return {
    /** bindRepo points the fetcher at the repository under check. */
    bindRepo(repo) {
      currentRepo = repo;
    },
    file(path) {
      const r = call(contentsPath(currentRepo, path), 'application/vnd.github.raw');
      return r.status === 404 ? { found: false, content: '' } : { found: true, content: r.body };
    },
    dir(path) {
      const r = call(contentsPath(currentRepo, path), 'application/vnd.github+json');
      if (r.status === 404) return { found: false, names: [] };
      const entries = jsonOf(r.body, path);
      const names = (Array.isArray(entries) ? entries : []).filter((e) => e.type === 'file').map((e) => e.name);
      return { found: true, names };
    },
    json(path) {
      const r = call(repoPath(currentRepo, path), 'application/vnd.github+json');
      if (r.status === 404) throw new NotFoundError(path || 'repo');
      return jsonOf(r.body, path);
    },
  };
}

// ---------------------------------------------------------------------------
// Orchestration

function fetchDocs(fetcher, access) {
  const files = [];
  for (const p of POLICY_FILES) {
    try {
      const r = fetcher.file(p);
      if (r.found) files.push({ path: p, content: r.content });
    } catch (e) {
      access.push(`${p}: ${e.message}`);
    }
  }
  let listing;
  try {
    listing = fetcher.dir(TEMPLATE_DIR);
  } catch (e) {
    access.push(`${TEMPLATE_DIR}: ${e.message}`);
    return files;
  }
  if (!listing.found) return files;
  for (const n of [...listing.names].sort()) {
    const path = `${TEMPLATE_DIR}/${n}`;
    try {
      const r = fetcher.file(path);
      if (r.found) files.push({ path, content: r.content });
    } catch (e) {
      access.push(`${path}: ${e.message}`);
    }
  }
  return files;
}

function fileExists(fetcher, path) {
  try {
    return fetcher.file(path);
  } catch (e) {
    return { error: e };
  }
}

/** checkCI verifies that base actually triggers a pull_request workflow. */
export function checkCI(fetcher, base, access = []) {
  let listing;
  try {
    listing = fetcher.dir('.github/workflows');
  } catch (e) {
    access.push(`.github/workflows: ${e.message}`);
    listing = { found: false, names: [] };
  }
  if (!listing.found || !listing.names.length) {
    const r = newResult('ci-branch', WARN, `仓库没有 .github/workflows，该分支不会触发远端 CI（base=${base}）`);
    r.suggestion = '确认 CI 是否在别处（CircleCI / Azure / 本地脚本），否则合并前没有自动检查兜底';
    return [r];
  }

  const workflows = [];
  for (const n of [...listing.names].sort()) {
    const ln = n.toLowerCase();
    if (!ln.endsWith('.yml') && !ln.endsWith('.yaml')) continue;
    const path = `.github/workflows/${n}`;
    const r = fileExists(fetcher, path);
    if (r.error) {
      access.push(`${path}: ${r.error.message}`);
      continue;
    }
    if (!r.found) continue;
    let w;
    try {
      w = parseWorkflow(path, r.content);
    } catch (e) {
      access.push(`${path}: ${e.message}`);
      continue;
    }
    if (w) workflows.push(w);
  }

  if (!workflows.length) {
    const r = newResult('ci-branch', WARN, `没有工作流监听 pull_request，该分支不会触发远端 CI（base=${base}）`);
    r.suggestion = '接受无远端 checks，或先问维护者 CI 是否在别处';
    return [r];
  }

  const hit = workflows.filter((w) => workflowTriggers(w, base));
  const miss = workflows.filter((w) => !workflowTriggers(w, base));
  const describe = (ws) => ws.map((w) => `${w.file} (${workflowFilter(w)})`).join('; ');
  const names = (ws) => ws.map((w) => w.file);
  const skipped = (ws) => ws.map((w) => ({ file: w.file, text: workflowFilter(w) }));

  if (!hit.length) {
    const r = newResult('ci-branch', WARN,
      `该分支不会触发远端 CI：${base} 被全部 ${workflows.length} 个 pull_request 工作流跳过 — ${describe(miss)}`,
      skipped(miss));
    r.skipped = names(miss);
    r.suggestion = '换用会触发 CI 的 base，或接受 PR 上没有 checks';
    return [r];
  }
  if (miss.length) {
    const r = newResult('ci-branch', WARN,
      `${base} 会触发 ${hit.length}/${workflows.length} 个 pull_request 工作流：${names(hit).join(', ')}；`
      + `被分支过滤跳过 ${miss.length} 个：${describe(miss)}`, skipped(miss));
    r.skipped = names(miss);
    r.suggestion = '被跳过的工作流不会在 PR 上产生 checks；若它含关键测试，换用会触发它的 base';
    return [r];
  }
  return [newResult('ci-branch', PASS,
    `${base} 会触发 ${hit.length}/${workflows.length} 个 pull_request 工作流：${names(hit).join(', ')}`,
    [{ file: hit[0].file, text: `${base} 命中 ${names(hit).join(', ')}` }])];
}

/** checkIssueRemote loads the issue, its comments and its timeline. */
export function checkIssueRemote(fetcher, number, access = []) {
  let issue;
  try {
    issue = fetcher.json(`issues/${number}`);
  } catch (e) {
    access.push(`issues/${number}: ${e.message}`);
    return [];
  }
  let comments = [];
  try {
    comments = fetcher.json(`issues/${number}/comments?per_page=100`);
  } catch (e) {
    access.push(`issues/${number}/comments: ${e.message}`);
  }
  let events = [];
  try {
    events = fetcher.json(`issues/${number}/timeline?per_page=100`);
  } catch (e) {
    access.push(`issues/${number}/timeline: ${e.message}`);
  }
  return checkIssue(issue, Array.isArray(comments) ? comments : [], Array.isArray(events) ? events : []);
}

function ymd(date) {
  return date.toISOString().slice(0, 10);
}

/** checkActivityRemote samples merge behaviour over the last 30 days. */
export function checkActivityRemote(fetcher, repo, access = [], now = new Date()) {
  const since = ymd(new Date(now.getTime() - 30 * 24 * 3600 * 1000));
  const q = new URLSearchParams({ q: `repo:${repo} is:pr is:merged merged:>=${since}`, per_page: '100' });

  let search;
  try {
    search = fetcher.json(`/search/issues?${q.toString()}`);
  } catch (e) {
    access.push('search/issues(merged 30d): ' + e.message);
    return [];
  }
  let closed;
  try {
    closed = fetcher.json('pulls?state=closed&per_page=20&sort=updated&direction=desc');
  } catch (e) {
    access.push('pulls(closed 20): ' + e.message);
    return [];
  }

  const owner = repo.split('/')[0];
  const authors = new Set();
  for (const it of search.items || []) {
    const login = it.user?.login;
    if (login && login.toLowerCase() !== owner.toLowerCase()) authors.add(login);
  }
  const list = Array.isArray(closed) ? closed : [];
  const snapshot = {
    mergedLast30: search.total_count || 0,
    closedRecent: list.length,
    mergedRecent: list.filter((p) => p.merged_at).length,
    distinctAuthors: authors.size,
  };
  return [checkActivity(snapshot)];
}

/** run performs every check and returns the report. It only reads. */
export function run(fetcher, opts, now = new Date()) {
  const repo = opts.repo;
  const access = [];

  if (typeof fetcher.bindRepo === 'function') fetcher.bindRepo(repo);

  let info;
  try {
    info = fetcher.json('');
  } catch (e) {
    if (e instanceof NotFoundError) {
      throw new GhError(`仓库 ${repo} 不存在或无权访问`, '检查 owner/repo 拼写，或 gh auth login 后重试');
    }
    throw e;
  }
  const defaultBranch = info.default_branch || '';
  const base = (opts.base || defaultBranch || 'main').trim();

  const files = fetchDocs(fetcher, access);
  let results = [];
  results.push(...scanPolicy(files));
  results.push(checkTemplate(files));
  results.push(checkBaseBranch(files, base));
  results.push(newResult('default-branch', PASS, '仓库默认分支 ' + defaultBranch, [
    { file: `api:repos/${repo}`, text: 'default_branch=' + defaultBranch },
  ]));
  results.push(...checkCI(fetcher, base, access));
  if (opts.issue > 0) results.push(...checkIssueRemote(fetcher, opts.issue, access));
  results.push(...checkActivityRemote(fetcher, repo, access, now));

  if (access.length) {
    results.push(newResult('github-access', WARN, '部分数据读取失败，结论可能不完整',
      access.slice(0, 4).map((a) => ({ file: 'api', text: a.length > 160 ? a.slice(0, 160) + '…' : a }))));
  }

  results = orderResults(results);
  const report = {
    repo,
    base,
    default_branch: defaultBranch,
    verdict: verdictOf(results),
    exit_code: 0,
    results,
    next_steps: nextSteps(results),
  };
  if (opts.issue > 0) report.issue = opts.issue;
  report.exit_code = exitCodeOf(report.verdict);

  // Keep the JSON stable and free of empty arrays (mirrors the Go --json shape).
  report.results = report.results.map((r) => {
    const out = { id: r.id, name: r.name, level: r.level, message: r.message };
    if (r.evidence && r.evidence.length) out.evidence = r.evidence;
    if (r.skipped && r.skipped.length) out.skipped = r.skipped;
    if (r.suggestion) out.suggestion = r.suggestion;
    return out;
  });
  return report;
}

// ---------------------------------------------------------------------------
// CLI

export const USAGE = `pr-preflight — 提 PR 前检查目标仓库的贡献规则

用法:
  node preflight.mjs <owner/repo> [--issue N] [--base BRANCH] [--json]

退出码: 0 = PASS, 1 = WARN, 2 = BLOCK

示例:
  node preflight.mjs farion1231/cc-switch
  node preflight.mjs zhukunpenglinyutong/desktop-cc-gui --base v1.3.0 --json
  node preflight.mjs t8y2/dbx --issue 16830
`;

const REPO_RE = /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/;

/** parseArgs validates the CLI. Throws UsageError with a user-facing message. */
export function parseArgs(argv) {
  const args = [...argv];
  if (args[0] === 'check') args.shift();

  const opts = { repo: '', issue: 0, base: '', json: false, help: false };
  const positional = [];

  for (let i = 0; i < args.length; i++) {
    const a = args[i];
    if (a === '--help' || a === '-h') {
      opts.help = true;
    } else if (a === '--json') {
      opts.json = true;
    } else if (a === '--issue' || a.startsWith('--issue=')) {
      const v = a.includes('=') ? a.slice(a.indexOf('=') + 1) : args[++i];
      if (v === undefined || !/^\d+$/.test(String(v).trim()) || Number(v) <= 0) {
        throw new UsageError('--issue 必须是正整数，例如 --issue 16830');
      }
      opts.issue = Number(v);
    } else if (a === '--base' || a.startsWith('--base=')) {
      const v = a.includes('=') ? a.slice(a.indexOf('=') + 1) : args[++i];
      if (v === undefined || !String(v).trim()) throw new UsageError('--base 后面要跟分支名，例如 --base main');
      opts.base = String(v).trim();
    } else if (a.startsWith('-')) {
      throw new UsageError(`未知参数 ${a}`);
    } else {
      positional.push(a);
    }
  }

  if (opts.help) return opts;
  if (positional.length === 0) throw new UsageError('第一个参数必须是 owner/repo');
  if (positional.length > 1) throw new UsageError(`多余的参数 ${positional[1]}`);
  const repo = positional[0].trim();
  if (!REPO_RE.test(repo)) throw new UsageError(`仓库格式不合法: ${repo}（应为 owner/repo）`);
  opts.repo = repo;
  return opts;
}

function evidenceLine(e) {
  const parts = [];
  if (e.file && e.line > 0) parts.push(`${e.file}:${e.line}`);
  else if (e.file) parts.push(e.file);
  if (e.text) parts.push(`«${e.text}»`);
  return parts.join('  ');
}

/** renderHuman is the human-readable report. */
export function renderHuman(r) {
  let header = `pr-preflight  ${r.repo}  base=${r.base}  default=${r.default_branch}`;
  if (r.issue) header += `  issue=#${r.issue}`;
  const rule = '-'.repeat([...header].length);
  const out = [header, rule];

  for (const res of r.results) {
    out.push(`${res.level.padEnd(5)}  ${res.name}  ${res.message}`);
    for (const e of res.evidence || []) out.push(`       ${evidenceLine(e)}`);
  }

  const count = (lvl) => r.results.filter((x) => x.level === lvl).length;
  out.push(rule);
  out.push(`结论: ${r.verdict}  (${count(BLOCK)} 阻塞 / ${count(WARN)} 警告 / ${count(PASS)} 通过)`);
  out.push('下一步建议:');
  r.next_steps.forEach((s, i) => out.push(`  ${i + 1}. ${s}`));
  return out.join('\n') + '\n';
}

/** main runs the CLI. deps allows injecting exec/fetcher in tests. */
export function main(argv = process.argv.slice(2), io = { out: process.stdout, err: process.stderr }, deps = {}) {
  let opts;
  try {
    opts = parseArgs(argv);
  } catch (e) {
    io.err.write(`错误: ${e.message}\n\n${USAGE}`);
    return 2;
  }
  if (opts.help) {
    io.out.write(USAGE);
    return 0;
  }

  try {
    const fetcher = deps.fetcher || createFetcher(deps.exec || ghExec);
    const report = run(fetcher, opts, deps.now || new Date());
    io.out.write(opts.json ? JSON.stringify(report, null, 2) + '\n' : renderHuman(report));
    return report.exit_code;
  } catch (e) {
    const hint = e instanceof GhError && e.hint ? `\n提示: ${e.hint}` : '';
    io.err.write(`错误: ${e.message}${hint}\n`);
    return 2;
  }
}

const invokedDirectly = process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href;
if (invokedDirectly) process.exitCode = main();
