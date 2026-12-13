import test from 'node:test';
import assert from 'node:assert/strict';

import {
  BLOCK,
  PASS,
  WARN,
  UsageError,
  GhError,
  NotFoundError,
  checkActivity,
  checkBaseBranch,
  checkIssue,
  checkTemplate,
  detectTargetBranch,
  exitCodeOf,
  firstClaim,
  isPlaceholderBranch,
  main,
  matchBranch,
  nextSteps,
  orderResults,
  parseArgs,
  parseScalarList,
  parseWorkflow,
  renderHuman,
  run,
  scanPolicy,
  scanTemplate,
  stripComment,
  verdictOf,
  workflowFilter,
  workflowTriggers,
} from './preflight.mjs';

// --------------------------------------------------------------------------
// Fixtures

const NOW = new Date('2024-01-31T00:00:00Z');

function fakeFetcher({ files = {}, dirs = {}, jsonRoutes = [] }) {
  return {
    repo: '',
    bindRepo(repo) {
      this.repo = repo;
    },
    file(p) {
      return p in files ? { found: true, content: files[p] } : { found: false, content: '' };
    },
    dir(p) {
      return p in dirs ? { found: true, names: dirs[p] } : { found: false, names: [] };
    },
    json(p) {
      for (const [m, v] of jsonRoutes) {
        if (typeof m === 'string' ? m === p : m.test(p)) return v;
      }
      throw new NotFoundError(p);
    },
  };
}

function capture() {
  const out = [];
  const err = [];
  return {
    io: { out: { write: (s) => out.push(s) }, err: { write: (s) => err.push(s) } },
    out: () => out.join(''),
    err: () => err.join(''),
  };
}

const HEALTHY_REPO = {
  default_branch: 'main',
  full_name: 'o/r',
};

const HEALTHY_SEARCH = { total_count: 12, items: [{ user: { login: 'alice' } }, { user: { login: 'o' } }] };
const HEALTHY_PULLS = [{ merged_at: '2024-01-20T00:00:00Z' }, { merged_at: null }];

function healthyFetcher(extra = {}) {
  return fakeFetcher({
    dirs: { '.github/workflows': ['ci.yml'] },
    files: {
      '.github/workflows/ci.yml': 'on: [push, pull_request]\njobs:\n  build:\n    runs-on: ubuntu-latest\n',
      ...(extra.files || {}),
    },
    jsonRoutes: [
      ['', HEALTHY_REPO],
      [/^\/search\/issues\?/, HEALTHY_SEARCH],
      ['pulls?state=closed&per_page=20&sort=updated&direction=desc', HEALTHY_PULLS],
      ...(extra.jsonRoutes || []),
    ],
  });
}

// --------------------------------------------------------------------------
// CLI parsing

test('parseArgs reads repo, issue, base and --json', () => {
  const opts = parseArgs(['check', 'o/r', '--issue', '12', '--base=dev', '--json']);
  assert.deepEqual(opts, { repo: 'o/r', issue: 12, base: 'dev', json: true, help: false });
});

test('parseArgs rejects bad input with a clear message', () => {
  assert.throws(() => parseArgs([]), (e) => e instanceof UsageError && /owner\/repo/.test(e.message));
  assert.throws(() => parseArgs(['owneronly']), (e) => e instanceof UsageError && /仓库格式不合法/.test(e.message));
  assert.throws(() => parseArgs(['a/b', '--issue', 'abc']), (e) => e instanceof UsageError && /正整数/.test(e.message));
  assert.throws(() => parseArgs(['a/b', '--issue', '0']), UsageError);
  assert.throws(() => parseArgs(['a/b', '--base']), (e) => e instanceof UsageError && /--base/.test(e.message));
  assert.throws(() => parseArgs(['a/b', '--nope']), (e) => e instanceof UsageError && /未知参数/.test(e.message));
});

test('parseArgs supports --help without a repo', () => {
  assert.equal(parseArgs(['--help']).help, true);
});

// --------------------------------------------------------------------------
// Policy scanning

test('scanPolicy reports the exact file:line of each policy phrase', () => {
  const files = [{
    path: 'CONTRIBUTING.md',
    content: [
      '# Contributing',
      '',
      'We are not accepting contributions right now.',
      '',
      'Please open an issue first.',
      '',
      'AI-generated PR descriptions are not allowed.',
    ].join('\n'),
  }];

  const results = scanPolicy(files);
  const byId = Object.fromEntries(results.map((r) => [r.id, r]));

  assert.equal(byId['policy-contribution'].level, BLOCK);
  assert.equal(byId['policy-contribution'].evidence[0].file, 'CONTRIBUTING.md');
  assert.equal(byId['policy-contribution'].evidence[0].line, 3);
  assert.match(byId['policy-contribution'].message, /"not accepting contributions"/);

  assert.equal(byId['policy-process'].level, WARN);
  assert.equal(byId['policy-process'].evidence[0].line, 5);

  assert.equal(byId['policy-ai'].level, WARN);
  assert.equal(byId['policy-ai'].evidence[0].line, 7);
  assert.match(byId['policy-ai'].evidence[0].text, /AI-generated/);
});

test('scanPolicy only counts "do not open" when the line is about pull requests', () => {
  const files = [{
    path: 'README.md',
    content: 'Do not open a public issue for security problems.\nDo not open pull requests without an issue.\n',
  }];
  const results = scanPolicy(files);
  const hit = results.find((r) => r.id === 'policy-contribution');
  assert.ok(hit, 'expected a block-level hit');
  assert.equal(hit.evidence.length, 1);
  assert.equal(hit.evidence[0].line, 2);
});

test('scanPolicy adds extra block phrases', () => {
  const files = [{ path: 'README.md', content: 'no unsolicited PRs please\n' }];
  assert.equal(scanPolicy(files).length, 0);
  assert.equal(scanPolicy(files, ['no unsolicited prs'])[0].level, BLOCK);
});

test('scanPolicy keeps one evidence line per file:line and caps at 6', () => {
  const content = Array.from({ length: 10 }, (_, i) => `line ${i} ai-generated`).join('\n');
  const ai = scanPolicy([{ path: 'README.md', content }]).find((r) => r.id === 'policy-ai');
  assert.equal(ai.evidence.length, 6);
  assert.equal(new Set(ai.evidence.map((e) => `${e.file}:${e.line}`)).size, 6);
});

// --------------------------------------------------------------------------
// PR template

test('scanTemplate extracts headings, checkboxes and the Human Note marker', () => {
  const files = [{
    path: '.github/PULL_REQUEST_TEMPLATE.md',
    content: ['## Human Note / 本人说明', '<!-- write it yourself -->', '', '## Checklist', '- [ ] tests', '- [x] docs'].join('\n'),
  }];
  const ti = scanTemplate(files);
  assert.deepEqual(ti.sections, ['Human Note / 本人说明', 'Checklist']);
  assert.equal(ti.checkbox, 2);
  assert.equal(ti.humanNote, true);
});

test('checkTemplate is WARN with required sections, PASS without a template', () => {
  const files = [{
    path: '.github/pull_request_template.md',
    content: '# Summary\n# Testing\n',
  }];
  const r = checkTemplate(files);
  assert.equal(r.level, WARN);
  assert.match(r.message, /Summary \/ Testing/);
  assert.equal(r.evidence[0].file, '.github/pull_request_template.md');

  const none = checkTemplate([{ path: 'README.md', content: '# hi' }]);
  assert.equal(none.level, PASS);
});

// --------------------------------------------------------------------------
// Base branch

test('detectTargetBranch finds a pinned base branch and ignores templates', () => {
  const tb = detectTargetBranch([
    { path: '.github/PULL_REQUEST_TEMPLATE.md', content: 'target branch: `nope`\n' },
    { path: 'CONTRIBUTING.md', content: 'Please target the `release` branch.\n' },
  ]);
  assert.equal(tb.branch, 'release');
  assert.equal(tb.file, 'CONTRIBUTING.md');
  assert.equal(tb.line, 1);
});

test('checkBaseBranch blocks on a mismatch and warns on a placeholder', () => {
  const pin = [{ path: 'CONTRIBUTING.md', content: 'Please target the `release` branch.\n' }];
  assert.equal(checkBaseBranch(pin, 'main').level, BLOCK);
  assert.equal(checkBaseBranch(pin, 'release').level, PASS);

  const placeholder = [{ path: 'CONTRIBUTING.md', content: 'Base branch**: the newest `vX.Y.Z` (see above).\n' }];
  const r = checkBaseBranch(placeholder, 'v1.3.0');
  assert.equal(r.level, WARN);
  assert.equal(isPlaceholderBranch('vX.Y.Z'), true);
  assert.equal(isPlaceholderBranch('v1.3.0'), false);
});

// --------------------------------------------------------------------------
// Workflow parsing

test('parseWorkflow reads an inline branches list', () => {
  const text = [
    'name: CI',
    'on:',
    '  pull_request:',
    "    branches: [main, 'dev/*']",
    'jobs:',
    '  build:',
    '    runs-on: ubuntu-latest',
  ].join('\n');
  const w = parseWorkflow('.github/workflows/ci.yml', text);
  assert.equal(w.trigger, 'pull_request');
  assert.equal(w.allBranches, false);
  assert.deepEqual(w.branches, ['main', 'dev/*']);
  assert.deepEqual(w.branchesIgnore, []);
});

test('parseWorkflow reads a block branches-ignore list', () => {
  const text = [
    'on:',
    '  pull_request_target:',
    '    branches-ignore:',
    '      - main',
    '      - "release/**"  # long lived',
    'jobs:',
    '  x:',
    '    runs-on: ubuntu-latest',
  ].join('\n');
  const w = parseWorkflow('.github/workflows/x.yml', text);
  assert.equal(w.trigger, 'pull_request_target');
  assert.deepEqual(w.branchesIgnore, ['main', 'release/**']);
  assert.equal(w.allBranches, false);
  assert.equal(workflowTriggers(w, 'main'), false);
  assert.equal(workflowTriggers(w, 'release/1.x'), false);
  assert.equal(workflowTriggers(w, 'feature/x'), true);
  assert.equal(workflowFilter(w), 'branches-ignore: main, release/**');
});

test('parseWorkflow handles flow triggers, quoted keys and empty filters', () => {
  const flow = parseWorkflow('a.yml', 'on: [push, pull_request]\njobs: {}\n');
  assert.equal(flow.trigger, 'pull_request');
  assert.equal(flow.allBranches, true);

  const scalar = parseWorkflow('b.yml', 'on: pull_request\njobs: {}\n');
  assert.equal(scalar.allBranches, true);

  const quoted = parseWorkflow('c.yml', '"on":\n  pull_request:\n    branches: main\njobs: {}\n');
  assert.deepEqual(quoted.branches, ['main']);

  const noPull = parseWorkflow('d.yml', 'on:\n  push:\n    branches: [main]\njobs: {}\n');
  assert.equal(noPull, null);

  const onlyPush = parseWorkflow('e.yml', 'on: push\njobs: {}\n');
  assert.equal(onlyPush, null);
});

test('workflowTriggers implements GitHub branch globs', () => {
  assert.equal(matchBranch('v*', 'v1.3.0'), true);
  assert.equal(matchBranch('main', 'v1.3.0'), false);
  assert.equal(matchBranch('release/**', 'release/1.x'), true);
  assert.equal(matchBranch('release/*', 'release/1/x'), false, '* must not cross /');
  assert.equal(matchBranch('release/*', 'release/1.x'), true);
  assert.equal(matchBranch('feat?re', 'feature'), true);

  const w = { file: 'ci.yml', trigger: 'pull_request', allBranches: false, branches: ['v*'], branchesIgnore: [] };
  assert.equal(workflowTriggers(w, 'v1.3.0'), true);
  assert.equal(workflowTriggers(w, 'main'), false);
  assert.equal(workflowFilter(w), 'branches: v*');
});

test('stripComment and parseScalarList stay quote aware', () => {
  assert.equal(stripComment('branches: [main] # only main'), 'branches: [main] ');
  assert.equal(stripComment('title: "a # b"'), 'title: "a # b"');
  assert.deepEqual(parseScalarList('[main, "dev", \'release/x\']'), ['main', 'dev', 'release/x']);
  assert.deepEqual(parseScalarList('main'), ['main']);
  assert.deepEqual(parseScalarList(''), []);
});

// --------------------------------------------------------------------------
// Issue rules

const ISSUE = {
  number: 42,
  title: 'Add widget',
  state: 'open',
  user: { login: 'alice' },
  assignee: null,
  assignees: [],
};

test('checkIssue flags a PR number as a block', () => {
  const results = checkIssue(
    { ...ISSUE, pull_request: { html_url: 'https://github.com/o/r/pull/42' } },
    [],
    [],
  );
  const r = results.find((x) => x.id === 'issue-is-pr');
  assert.equal(r.level, BLOCK);
  assert.equal(r.evidence[0].file, 'api:issues/#42');
});

test('checkIssue warns about a claimed issue and a /claim comment', () => {
  const results = checkIssue(
    { ...ISSUE, assignees: [{ login: 'bob' }, { login: 'carol' }] },
    [{ user: { login: 'dave' }, body: '/claim I got this' }],
    [],
  );
  const claimed = results.find((x) => x.id === 'issue-claimed');
  assert.equal(claimed.level, WARN);
  assert.match(claimed.message, /@bob/);
  assert.match(claimed.evidence[0].text, /assignees: @bob, @carol/);

  const comment = results.find((x) => x.id === 'issue-claim-comment');
  assert.equal(comment.level, WARN);
  assert.equal(comment.evidence[0].file, 'api:issues/#42/comments');
  assert.equal(comment.evidence[0].line, 1);
  assert.match(comment.evidence[0].text, /@dave: \/claim/);
});

test('checkIssue reports closed issues and open linked PRs', () => {
  const results = checkIssue(
    { ...ISSUE, state: 'closed' },
    [],
    [
      { event: 'cross-referenced', source: { issue: { number: 7, title: 'fix it', state: 'open', pull_request: { url: 'u' } } } },
      { event: 'cross-referenced', source: { issue: { number: 8, title: 'old', state: 'closed', pull_request: { url: 'u' } } } },
      { event: 'labeled' },
    ],
  );
  assert.equal(results.find((x) => x.id === 'issue-closed').level, BLOCK);
  const linked = results.find((x) => x.id === 'issue-linked-pr');
  assert.match(linked.message, /已有 1 个关联的 open PR/);
  assert.match(linked.evidence[0].text, /#7 \[open\] fix it/);
});

test('firstClaim returns the first claiming comment only', () => {
  const hit = firstClaim([
    { user: { login: 'a' }, body: 'looks good' },
    { user: { login: 'b' }, body: "I'll take this one" },
    { user: { login: 'c' }, body: '认领' },
  ]);
  assert.equal(hit.comment.user.login, 'b');
  assert.equal(hit.index, 1);
  assert.equal(firstClaim([{ user: { login: 'a' }, body: 'hi' }]), null);
});

// --------------------------------------------------------------------------
// Activity

test('checkActivity separates dead, unresponsive and healthy repositories', () => {
  assert.equal(checkActivity({ mergedLast30: 0, closedRecent: 20, mergedRecent: 0, distinctAuthors: 0 }).level, WARN);
  assert.equal(checkActivity({ mergedLast30: 3, closedRecent: 20, mergedRecent: 0, distinctAuthors: 1 }).level, WARN);
  const ok = checkActivity({ mergedLast30: 9, closedRecent: 20, mergedRecent: 18, distinctAuthors: 4 });
  assert.equal(ok.level, PASS);
  assert.match(ok.message, /近 30 天合并 9 个 PR/);
  assert.match(ok.evidence[0].text, /merged\(30d\)=9 closed20=20 merged20=18 authors=4/);
});

// --------------------------------------------------------------------------
// Ordering / verdict / exit codes

test('orderResults follows the registry order and verdict maps to exit codes', () => {
  const ordered = orderResults([
    { id: 'maintainer-activity', level: PASS },
    { id: 'custom', level: WARN },
    { id: 'policy-contribution', level: BLOCK },
    { id: 'pr-template', level: WARN },
  ]);
  assert.deepEqual(ordered.map((r) => r.id),
    ['policy-contribution', 'pr-template', 'maintainer-activity', 'custom']);

  assert.equal(verdictOf(ordered), BLOCK);
  assert.equal(verdictOf([{ level: WARN }, { level: PASS }]), WARN);
  assert.equal(verdictOf([{ level: PASS }]), PASS);
  assert.equal(exitCodeOf(BLOCK), 2);
  assert.equal(exitCodeOf(WARN), 1);
  assert.equal(exitCodeOf(PASS), 0);
});

test('nextSteps dedupes suggestions and falls back to a pass message', () => {
  assert.deepEqual(nextSteps([{ level: PASS, suggestion: 'x' }]), ['没有发现阻塞项，可以开 PR']);
  assert.deepEqual(
    nextSteps([
      { level: WARN, suggestion: 'a' },
      { level: BLOCK, suggestion: 'a' },
      { level: WARN, suggestion: 'b' },
    ]),
    ['a', 'b'],
  );
});

// --------------------------------------------------------------------------
// End-to-end report with an injected fetcher (no network)

test('run reports BLOCK and exit 2 for a repository that refuses PRs', () => {
  const fetcher = fakeFetcher({
    files: { 'CONTRIBUTING.md': '# Rules\n\nWe are not accepting contributions.\n' },
    dirs: { '.github/workflows': ['ci.yml'] },
    jsonRoutes: [
      ['', { default_branch: 'main' }],
      [/^\/search\/issues\?/, HEALTHY_SEARCH],
      ['pulls?state=closed&per_page=20&sort=updated&direction=desc', HEALTHY_PULLS],
    ],
  });
  // workflow file lookup: give the fake a real file too
  fetcher.file = ((orig) => (p) => {
    if (p === '.github/workflows/ci.yml') return { found: true, content: 'on: pull_request\n' };
    return orig(p);
  })(fetcher.file);

  const report = run(fetcher, { repo: 'o/r' }, NOW);
  assert.equal(report.verdict, BLOCK);
  assert.equal(report.exit_code, 2);
  assert.equal(report.base, 'main');
  assert.equal(report.results[0].id, 'policy-contribution');
  assert.equal(report.results[0].evidence[0].line, 3);
  assert.ok(report.next_steps.length > 0);
});

test('run reports PASS and exit 0 for a clean active repository', () => {
  const report = run(healthyFetcher(), { repo: 'o/r' }, NOW);
  assert.equal(report.verdict, PASS);
  assert.equal(report.exit_code, 0);
  assert.equal(report.next_steps[0], '没有发现阻塞项，可以开 PR');
  const ids = report.results.map((r) => r.id);
  assert.deepEqual(ids, ['pr-template', 'base-branch', 'default-branch', 'ci-branch', 'maintainer-activity']);
});

test('run wires --issue data and keeps the JSON shape compact', () => {
  const fetcher = healthyFetcher({
    jsonRoutes: [
      ['issues/7', { number: 7, title: 'Add widget', state: 'open', assignees: [{ login: 'bob' }] }],
      ['issues/7/comments?per_page=100', [{ user: { login: 'bob' }, body: '/claim' }]],
      ['issues/7/timeline?per_page=100', []],
    ],
  });
  const report = run(fetcher, { repo: 'o/r', issue: 7 }, NOW);
  assert.equal(report.issue, 7);
  assert.equal(report.verdict, WARN);
  assert.equal(report.exit_code, 1);

  const claimed = report.results.find((r) => r.id === 'issue-claimed');
  assert.equal(claimed.level, WARN);
  assert.match(claimed.evidence[0].file, /^api:issues\/#7$/);

  const template = report.results.find((r) => r.id === 'pr-template');
  assert.equal(template.evidence, undefined, 'empty evidence arrays are omitted');
  assert.equal(template.skipped, undefined, 'skipped only appears for ci-branch');

  // Stable key order survives a JSON round trip.
  const round = JSON.parse(JSON.stringify(report));
  assert.deepEqual(Object.keys(round), [
    'repo', 'base', 'default_branch', 'verdict', 'exit_code', 'results', 'next_steps', 'issue',
  ]);
});

test('run marks CI workflows the base branch skips', () => {
  const fetcher = fakeFetcher({
    dirs: { '.github/workflows': ['lint.yml', 'tests.yml'] },
    files: {
      '.github/workflows/lint.yml': 'on:\n  pull_request:\n    branches: [main]\n',
      '.github/workflows/tests.yml': 'on:\n  pull_request:\n',
    },
    jsonRoutes: [
      ['', { default_branch: 'main' }],
      [/^\/search\/issues\?/, HEALTHY_SEARCH],
      ['pulls?state=closed&per_page=20&sort=updated&direction=desc', HEALTHY_PULLS],
    ],
  });
  const report = run(fetcher, { repo: 'o/r', base: 'v1.3.0' }, NOW);
  const ci = report.results.find((r) => r.id === 'ci-branch');
  assert.equal(ci.level, WARN);
  assert.match(ci.message, /v1\.3\.0 会触发 1\/2/);
  assert.deepEqual(ci.skipped, ['.github/workflows/lint.yml']);
  assert.equal(ci.evidence[0].file, '.github/workflows/lint.yml');
});

test('run surfaces partial GitHub access as a WARN instead of failing', () => {
  const fetcher = fakeFetcher({
    files: { 'CONTRIBUTING.md': 'hello\n' },
    dirs: { '.github/workflows': [] },
    jsonRoutes: [['', { default_branch: 'main' }]], // search API will 404
  });
  const report = run(fetcher, { repo: 'o/r' }, NOW);
  const access = report.results.find((r) => r.id === 'github-access');
  assert.equal(access.level, WARN);
  assert.ok(report.results.some((r) => r.id === 'ci-branch'));
});

// --------------------------------------------------------------------------
// CLI behaviour: output, JSON, exit codes, error hints

test('main prints human output with file:line evidence and returns the verdict code', () => {
  const reporter = capture();
  const fetcher = healthyFetcher({ files: { 'CONTRIBUTING.md': 'x\nPlease open an issue first.\n' } });
  const code = main(['o/r'], reporter.io, { fetcher, now: NOW });
  const text = reporter.out();
  assert.equal(code, 1);
  assert.match(text, /^pr-preflight {2}o\/r {2}base=main {2}default=main/);
  assert.match(text, /WARN\s+前置流程/);
  assert.match(text, /CONTRIBUTING\.md:2 {2}«Please open an issue first\.»/);
  assert.match(text, /结论: WARN {2}\(0 阻塞 \/ 1 警告 \/ \d+ 通过\)/);
});

test('main --json emits parseable JSON with actionable next steps', () => {
  const reporter = capture();
  const code = main(['o/r', '--json'], reporter.io, { fetcher: healthyFetcher(), now: NOW });
  assert.equal(code, 0);
  const parsed = JSON.parse(reporter.out());
  assert.equal(parsed.repo, 'o/r');
  assert.equal(parsed.verdict, PASS);
  assert.equal(parsed.exit_code, 0);
  assert.ok(Array.isArray(parsed.results));
  assert.ok(parsed.results.every((r) => typeof r.id === 'string' && typeof r.name === 'string'));
});

test('main returns 2 and prints usage for invalid input', () => {
  const reporter = capture();
  const code = main(['not-a-repo'], reporter.io, {});
  assert.equal(code, 2);
  assert.match(reporter.err(), /错误: 仓库格式不合法/);
  assert.match(reporter.err(), /用法:/);
  assert.equal(reporter.out(), '');
});

test('main turns gh failures into a hint, never a stack trace', () => {
  const reporter = capture();
  const fetcher = {
    bindRepo() {},
    file() { return { found: false, content: '' }; },
    dir() { return { found: false, names: [] }; },
    json() { throw new GhError('未找到 gh CLI', '安装 GitHub CLI，再运行 gh auth login'); },
  };
  const code = main(['o/r'], reporter.io, { fetcher, now: NOW });
  assert.equal(code, 2);
  assert.match(reporter.err(), /错误: 未找到 gh CLI/);
  assert.match(reporter.err(), /提示: 安装 GitHub CLI/);
  assert.doesNotMatch(reporter.err(), /at file:/);
});

test('renderHuman shows skipped workflows and suggestions', () => {
  const report = run(healthyFetcher(), { repo: 'o/r' }, NOW);
  const text = renderHuman(report);
  assert.match(text, /PASS\s+CI 触发分支/);
  assert.match(text, /下一步建议:/);
  assert.match(text, /没有发现阻塞项，可以开 PR/);
});
