package preflight

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRepo serves fixtures from disk plus canned API payloads, so Run can be
// tested end to end without touching the network.
type fakeRepo struct {
	root          string
	defaultBranch string
	issue         *Issue
	comments      []Comment
	timeline      []TimelineEvent
}

func (f fakeRepo) File(path string) (string, bool, error) {
	b, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(path)))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(b), true, nil
}

func (f fakeRepo) Dir(path string) ([]string, bool, error) {
	entries, err := os.ReadDir(filepath.Join(f.root, filepath.FromSlash(path)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, true, nil
}

func (f fakeRepo) JSON(path string, out any) error {
	var v any
	switch {
	case path == "":
		v = map[string]any{"default_branch": f.defaultBranch, "full_name": "acme/widget"}
	case f.issue != nil && strings.HasPrefix(path, "issues/") && strings.Contains(path, "/timeline"):
		v = f.timeline
	case f.issue != nil && strings.HasPrefix(path, "issues/") && strings.Contains(path, "/comments"):
		v = f.comments
	case f.issue != nil && strings.HasPrefix(path, "issues/"):
		v = f.issue
	case strings.HasPrefix(path, "/search/issues"):
		v = map[string]any{"total_count": 8, "items": []any{
			map[string]any{"user": map[string]any{"login": "ext1"}},
			map[string]any{"user": map[string]any{"login": "ext2"}},
		}}
	case strings.HasPrefix(path, "pulls?"):
		v = []any{
			map[string]any{"merged_at": "2025-01-01T00:00:00Z", "user": map[string]any{"login": "ext1"}},
			map[string]any{"merged_at": "2025-01-02T00:00:00Z", "user": map[string]any{"login": "ext2"}},
		}
	default:
		return ErrNotFound
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func fixtureRepo(dir string) fakeRepo {
	return fakeRepo{root: filepath.Join("..", "..", "testdata", dir), defaultBranch: "main"}
}

func mustRun(t *testing.T, f Fetcher, opts Options) *Report {
	t.Helper()
	opts.Repo = "acme/widget"
	if opts.Repo == "" {
		t.Fatalf("repo 不能为空")
	}
	rep, err := Run(f, opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return rep
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRunCleanRepo(t *testing.T) {
	rep := mustRun(t, fixtureRepo("repo-clean"), Options{})
	if rep.Verdict != Pass {
		t.Fatalf("verdict = %s, want PASS\n%+v", rep.Verdict, rep.Results)
	}
	if rep.ExitCode != 0 {
		t.Errorf("exit = %d, want 0", rep.ExitCode)
	}
	if r := findResult(rep.Results, "ci-branch"); r == nil || r.Level != Pass {
		t.Errorf("ci-branch = %+v, want PASS", r)
	}
	if r := findResult(rep.Results, "pr-template"); r == nil || r.Level != Pass {
		t.Errorf("pr-template = %+v, want PASS", r)
	}
	if rep.Base != "main" {
		t.Errorf("base = %q, want main", rep.Base)
	}
}

func TestRunForbiddenRepo(t *testing.T) {
	rep := mustRun(t, fixtureRepo("repo-forbidden"), Options{})
	if rep.Verdict != Block || rep.ExitCode != 2 {
		t.Fatalf("verdict = %s exit = %d, want BLOCK/2", rep.Verdict, rep.ExitCode)
	}
	if r := findResult(rep.Results, "policy-contribution"); r == nil {
		t.Fatal("缺少 policy-contribution")
	}
}

func TestRunBaseMismatchBlocks(t *testing.T) {
	rep := mustRun(t, fixtureRepo("repo-base-pin"), Options{})
	r := findResult(rep.Results, "base-branch")
	if r == nil || r.Level != Block {
		t.Fatalf("base-branch = %+v, want BLOCK", r)
	}
	if len(r.Evidence) != 1 || r.Evidence[0].Line != 7 || r.Evidence[0].File != "CONTRIBUTING.md" {
		t.Errorf("evidence = %+v", r.Evidence)
	}
	if r.Suggestion != "改用 --base stable" {
		t.Errorf("suggestion = %q", r.Suggestion)
	}
	if rep.ExitCode != 2 {
		t.Errorf("exit = %d, want 2", rep.ExitCode)
	}

	ok := mustRun(t, fixtureRepo("repo-base-pin"), Options{Base: "stable"})
	if r := findResult(ok.Results, "base-branch"); r.Level != Pass {
		t.Errorf("base=stable 应为 PASS, got %+v", r)
	}
}

func TestRunCIBranchMiss(t *testing.T) {
	rep := mustRun(t, fixtureRepo("repo-ci-main"), Options{Base: "dev"})
	r := findResult(rep.Results, "ci-branch")
	if r == nil || r.Level != Warn {
		t.Fatalf("ci-branch = %+v, want WARN", r)
	}
	if !strings.Contains(r.Message, "该分支不会触发远端 CI") {
		t.Errorf("message = %q", r.Message)
	}
	if r.Skipped[0] != ".github/workflows/ci.yml" {
		t.Errorf("skipped = %v", r.Skipped)
	}
	if len(r.Evidence) != 1 || !strings.Contains(r.Evidence[0].Text, "main") {
		t.Errorf("evidence 应指出 branches 只有 main: %+v", r.Evidence)
	}

	hit := mustRun(t, fixtureRepo("repo-ci-main"), Options{})
	if r := findResult(hit.Results, "ci-branch"); r.Level != Pass {
		t.Errorf("base=main 应为 PASS, got %+v", r)
	}
}

// A base that triggers only part of the pull_request workflows is not a pass:
// the skipped job may be the only one that actually tests the change.
func TestRunCIMixedListsSkipped(t *testing.T) {
	rep := mustRun(t, fixtureRepo("repo-ci-mixed"), Options{Base: "dev"})
	r := findResult(rep.Results, "ci-branch")
	if r == nil || r.Level != Warn {
		t.Fatalf("ci-branch = %+v, want WARN", r)
	}
	if want := []string{".github/workflows/windows-lib-tests.yml"}; !sameStrings(r.Skipped, want) {
		t.Errorf("skipped = %v, want %v", r.Skipped, want)
	}
	if !strings.Contains(r.Message, "dev 会触发 1/2") {
		t.Errorf("message 未分别列出命中数: %q", r.Message)
	}
	if !strings.Contains(r.Message, "windows-lib-tests.yml (branches: main)") {
		t.Errorf("message 未点名被跳过的工作流: %q", r.Message)
	}
	if strings.Contains(strings.SplitN(r.Message, "跳过", 2)[0], "windows-lib-tests.yml") {
		t.Errorf("被跳过的工作流不应出现在“会触发”列表里: %q", r.Message)
	}
	if len(r.Evidence) != 1 || r.Evidence[0].File != ".github/workflows/windows-lib-tests.yml" {
		t.Errorf("evidence = %+v", r.Evidence)
	}
	if len(rep.NextSteps) == 0 {
		t.Error("应给出下一步建议")
	}

	all := mustRun(t, fixtureRepo("repo-ci-mixed"), Options{Base: "main"})
	if r := findResult(all.Results, "ci-branch"); r.Level != Pass || len(r.Skipped) != 0 {
		t.Errorf("base=main 应全命中并 PASS: %+v", r)
	}
}

func TestReportJSONCarriesSkipped(t *testing.T) {
	rep := mustRun(t, fixtureRepo("repo-ci-mixed"), Options{Base: "dev"})
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"skipped":[".github/workflows/windows-lib-tests.yml"]`) {
		t.Errorf("JSON 未带 skipped 列表: %s", string(b))
	}
}

func TestRunConfigIgnore(t *testing.T) {
	rep := mustRun(t, fixtureRepo("repo-forbidden"), Options{
		Config: Config{Ignore: []string{"policy-contribution"}},
	})
	if findResult(rep.Results, "policy-contribution") != nil {
		t.Fatal("ignore 未生效")
	}
}

func TestRunIssueClaimed(t *testing.T) {
	var issue Issue
	readJSON(t, "issue_claimed.json", &issue)
	var comments []Comment
	readJSON(t, "issue_claimed_comments.json", &comments)

	f := fixtureRepo("repo-clean")
	f.issue, f.comments = &issue, comments
	rep := mustRun(t, f, Options{Issue: 12})

	if findResult(rep.Results, "issue-claimed") == nil {
		t.Fatal("缺少 issue-claimed")
	}
	if findResult(rep.Results, "issue-claim-comment") == nil {
		t.Fatal("缺少 issue-claim-comment")
	}
	if rep.Issue != 12 {
		t.Errorf("issue = %d", rep.Issue)
	}
	if len(rep.NextSteps) == 0 {
		t.Error("应给出下一步建议")
	}
}

func TestLoadConfig(t *testing.T) {
	cfg, err := LoadConfig(filepath.Join("..", "..", "testdata", "config.yml"))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(cfg.Ignore) != 1 || cfg.Ignore[0] != "policy-ai" {
		t.Errorf("ignore = %v", cfg.Ignore)
	}
	if len(cfg.ExtraBlockPhrases) != 1 || cfg.ExtraBlockPhrases[0] != "no unsolicited PRs" {
		t.Errorf("extra = %v", cfg.ExtraBlockPhrases)
	}
	if cfg.Base != "v1.2.9" {
		t.Errorf("base = %q", cfg.Base)
	}
}

func TestOrderAndVerdict(t *testing.T) {
	rs := []Result{
		newResult("maintainer-activity", Pass, "p"),
		newResult("policy-ai", Warn, "w"),
	}
	if v := Verdict(rs); v != Warn {
		t.Errorf("verdict = %s", v)
	}
	ordered := orderResults(rs)
	if ordered[0].ID != "policy-ai" {
		t.Errorf("顺序 = %+v", ordered)
	}
}
