package preflight

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseWorkflowBranchesList(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "repo-ci-main", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	w, err := ParseWorkflow(".github/workflows/ci.yml", b)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if w == nil {
		t.Fatal("未识别到 pull_request 触发器")
	}
	if w.Trigger != "pull_request" {
		t.Errorf("trigger = %q", w.Trigger)
	}
	if w.AllBranches {
		t.Error("不应是所有分支")
	}
	if len(w.Branches) != 1 || w.Branches[0] != "main" {
		t.Fatalf("branches = %v, want [main]", w.Branches)
	}
	if !w.Triggers("main") {
		t.Error("main 应触发")
	}
	if w.Triggers("dev") {
		t.Error("dev 不应触发")
	}
}

func TestParseWorkflowSequenceForm(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "repo-clean", ".github", "workflows", "test.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	w, err := ParseWorkflow("test.yaml", b)
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || !w.AllBranches {
		t.Fatalf("on: [push, pull_request] 应视为所有分支: %+v", w)
	}
	if !w.Triggers("anything") {
		t.Error("任意分支都应触发")
	}
}

func TestParseWorkflowVariants(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantNil bool
		all     bool
		branch  []string
		ignore  []string
	}{
		{name: "scalar", yaml: "on: pull_request\n", all: true},
		{name: "null filters", yaml: "on:\n  pull_request:\n", all: true},
		{name: "scalar branch", yaml: "on:\n  pull_request:\n    branches: main\n", branch: []string{"main"}},
		{name: "ignore", yaml: "on:\n  pull_request:\n    branches-ignore: [gh-pages, 'wip/*']\n", ignore: []string{"gh-pages", "wip/*"}},
		{name: "mirror", yaml: "name: x\non:\n  mirror:\n    branches: [main]\n  pull_request_target:\n    branches: [release]\n", branch: []string{"release"}},
		{name: "no pr", yaml: "on:\n  push:\n    branches: [main]\n", wantNil: true},
		{name: "empty", yaml: "", wantNil: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, err := ParseWorkflow("x.yml", []byte(c.yaml))
			if err != nil {
				t.Fatalf("解析失败: %v", err)
			}
			if c.wantNil {
				if w != nil {
					t.Fatalf("want nil, got %+v", w)
				}
				return
			}
			if w == nil {
				t.Fatal("want workflow, got nil")
			}
			if w.AllBranches != c.all {
				t.Errorf("allBranches = %v, want %v", w.AllBranches, c.all)
			}
			if len(c.branch) > 0 && (len(w.Branches) != len(c.branch) || w.Branches[0] != c.branch[0]) {
				t.Errorf("branches = %v, want %v", w.Branches, c.branch)
			}
			if len(c.ignore) > 0 && (len(w.BranchesIgnore) != len(c.ignore) || w.BranchesIgnore[1] != c.ignore[1]) {
				t.Errorf("branches-ignore = %v, want %v", w.BranchesIgnore, c.ignore)
			}
		})
	}
}

func TestMatchBranch(t *testing.T) {
	cases := []struct {
		pattern, branch string
		want            bool
	}{
		{"main", "main", true},
		{"main", "main2", false},
		{"*", "main", true},
		{"*", "feat/x", false},
		{"**", "feat/x", true},
		{"v1.*", "v1.2", true},
		{"v1.*", "v2.0", false},
		{"releases/**", "releases/1.0/hotfix", true},
		{"v?.0", "v1.0", true},
	}
	for _, c := range cases {
		if got := matchBranch(c.pattern, c.branch); got != c.want {
			t.Errorf("matchBranch(%q, %q) = %v, want %v", c.pattern, c.branch, got, c.want)
		}
	}
}

func TestTriggersBranchesIgnore(t *testing.T) {
	w := &Workflow{BranchesIgnore: []string{"gh-pages"}}
	if !w.Triggers("main") {
		t.Error("main 应触发")
	}
	if w.Triggers("gh-pages") {
		t.Error("gh-pages 应被忽略")
	}
}
