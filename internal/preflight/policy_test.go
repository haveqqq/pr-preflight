package preflight

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// loadFixture reads testdata/<dir>/<path> and keeps <path> as the repo path.
func loadFixture(t *testing.T, dir, path string) repoFile {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", dir, filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("读取 fixture %s/%s: %v", dir, path, err)
	}
	return repoFile{Path: path, Content: string(b)}
}

func findResult(rs []Result, id string) *Result {
	for i := range rs {
		if rs[i].ID == id {
			return &rs[i]
		}
	}
	return nil
}

func evidenceLines(r *Result) []int {
	var out []int
	for _, e := range r.Evidence {
		out = append(out, e.Line)
	}
	return out
}

func sameInts(a, b []int) bool {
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

func TestScanPolicyForbiddenRepo(t *testing.T) {
	f := loadFixture(t, "repo-forbidden", "CONTRIBUTING.md")
	rs := scanPolicy([]repoFile{f}, nil)

	r := findResult(rs, "policy-contribution")
	if r == nil {
		t.Fatalf("期望 policy-contribution，得到 %+v", rs)
	}
	if r.Level != Block {
		t.Errorf("level = %s, want BLOCK", r.Level)
	}
	// line 3: "do not open", line 5: "no pull requests" + "not accepting contributions"
	if got, want := evidenceLines(r), []int{3, 5}; !sameInts(got, want) {
		t.Errorf("evidence lines = %v, want %v", got, want)
	}
	if r.Evidence[0].File != "CONTRIBUTING.md" {
		t.Errorf("evidence file = %q", r.Evidence[0].File)
	}
}

func TestScanPolicyHumanNoteTemplate(t *testing.T) {
	f := loadFixture(t, "repo-human-note", ".github/PULL_REQUEST_TEMPLATE.md")
	rs := scanPolicy([]repoFile{f}, nil)

	proc := findResult(rs, "policy-process")
	if proc == nil {
		t.Fatalf("期望 policy-process，得到 %+v", rs)
	}
	if proc.Level != Warn {
		t.Errorf("level = %s, want WARN", proc.Level)
	}
	// human note on line 5, 本人说明 on lines 5 and 7
	if got, want := evidenceLines(proc), []int{5, 7}; !sameInts(got, want) {
		t.Errorf("process evidence lines = %v, want %v", got, want)
	}

	ai := findResult(rs, "policy-ai")
	if ai == nil {
		t.Fatalf("期望 policy-ai，得到 %+v", rs)
	}
	if got, want := evidenceLines(ai), []int{7}; !sameInts(got, want) {
		t.Errorf("ai evidence lines = %v, want %v", got, want)
	}
}

func TestScanPolicyExtraBlockPhrases(t *testing.T) {
	f := repoFile{Path: "CONTRIBUTING.md", Content: "Home\n\nWe accept no unsolicited PRs here.\n"}
	rs := scanPolicy([]repoFile{f}, []string{"no unsolicited PRs"})
	r := findResult(rs, "policy-contribution")
	if r == nil {
		t.Fatalf("自定义 block 短语未生效: %+v", rs)
	}
	if got, want := evidenceLines(r), []int{3}; !sameInts(got, want) {
		t.Errorf("evidence lines = %v, want %v", got, want)
	}
}

func TestScanPolicyClean(t *testing.T) {
	f := repoFile{Path: "CONTRIBUTING.md", Content: "# Contributing\n\nThanks for helping out.\n"}
	if rs := scanPolicy([]repoFile{f}, nil); len(rs) != 0 {
		t.Fatalf("干净文档不应命中任何规则: %+v", rs)
	}
}

func TestScanTemplate(t *testing.T) {
	f := loadFixture(t, "repo-human-note", ".github/PULL_REQUEST_TEMPLATE.md")
	ti := scanTemplate([]repoFile{f})
	if ti == nil {
		t.Fatal("未识别到模板")
	}
	if !ti.HumanNote {
		t.Error("应识别出 Human Note")
	}
	if ti.Checkbox != 2 {
		t.Errorf("checkbox = %d, want 2", ti.Checkbox)
	}
	want := []string{"Summary", "Human Note / 本人说明", "Checklist"}
	if len(ti.Sections) != len(want) {
		t.Fatalf("sections = %v, want %v", ti.Sections, want)
	}
	for i := range want {
		if ti.Sections[i] != want[i] {
			t.Errorf("sections[%d] = %q, want %q", i, ti.Sections[i], want[i])
		}
	}

	r := checkTemplate([]repoFile{f})
	if r.ID != "pr-template" || r.Level != Warn {
		t.Errorf("checkTemplate = %s/%s, want pr-template/WARN", r.ID, r.Level)
	}
}

func TestCheckTemplateMissing(t *testing.T) {
	r := checkTemplate([]repoFile{{Path: "CONTRIBUTING.md", Content: "hi"}})
	if r.Level != Pass {
		t.Errorf("无模板应为 PASS，得到 %s", r.Level)
	}
}

func TestDetectTargetBranch(t *testing.T) {
	f := loadFixture(t, "repo-base-pin", "CONTRIBUTING.md")
	tb, ok := detectTargetBranch([]repoFile{f})
	if !ok {
		t.Fatal("未识别到目标分支")
	}
	if tb.Branch != "stable" {
		t.Errorf("branch = %q, want stable", tb.Branch)
	}
	if tb.Line != 7 {
		t.Errorf("line = %d, want 7", tb.Line)
	}

	if _, ok := detectTargetBranch([]repoFile{{Path: "CONTRIBUTING.md", Content: "PRs are welcome.\n"}}); ok {
		t.Error("普通文档不应识别出目标分支")
	}
}

func TestDoNotOpenNeedsPRContext(t *testing.T) {
	noise := repoFile{Path: "CONTRIBUTING.md", Content: "Security issues: do not open a public issue, see SECURITY.md.\n"}
	if r := findResult(scanPolicy([]repoFile{noise}, nil), "policy-contribution"); r != nil {
		t.Fatalf("提到 issue 的 do not open 不应判 BLOCK: %+v", r)
	}
	real := repoFile{Path: "CONTRIBUTING.md", Content: "Please do not open PRs against this repo.\n"}
	if r := findResult(scanPolicy([]repoFile{real}, nil), "policy-contribution"); r == nil {
		t.Fatal("明确说 do not open PRs 应判 BLOCK")
	}
}

func TestCheckBaseBranchPlaceholder(t *testing.T) {
	files := []repoFile{{Path: "CONTRIBUTING.md", Content: "**Base branch**: the newest `vX.Y.Z` (see above).\n"}}
	r := checkBaseBranch(files, "main")
	if r.Level != Warn {
		t.Fatalf("占位符分支应为 WARN，得到 %s (%s)", r.Level, r.Message)
	}
	if !strings.Contains(r.Message, "vX.Y.Z") {
		t.Errorf("message = %q", r.Message)
	}
}

func TestCheckBaseBranchExactBlock(t *testing.T) {
	files := []repoFile{{Path: "CONTRIBUTING.md", Content: "Send PRs against the `v1.2.9` branch.\n"}}
	r := checkBaseBranch(files, "main")
	if r.Level != Block {
		t.Fatalf("want BLOCK, got %s", r.Level)
	}
	if r := checkBaseBranch(files, "v1.2.9"); r.Level != Pass {
		t.Fatalf("want PASS, got %s", r.Level)
	}
}
