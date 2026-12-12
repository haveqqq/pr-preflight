package preflight

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func readJSON(t *testing.T, name string, out any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", name))
	if err != nil {
		t.Fatalf("读取 %s: %v", name, err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		t.Fatalf("解析 %s: %v", name, err)
	}
}

func TestCheckIssueIsPullRequest(t *testing.T) {
	var issue Issue
	readJSON(t, "issue_is_pr.json", &issue)
	rs := CheckIssue(&issue, nil, nil)
	r := findResult(rs, "issue-is-pr")
	if r == nil || r.Level != Block {
		t.Fatalf("want BLOCK issue-is-pr, got %+v", rs)
	}
	if len(rs) != 1 {
		t.Errorf("PR 编号只应报一条阻塞: %+v", rs)
	}
}

func TestCheckIssueClosed(t *testing.T) {
	var issue Issue
	readJSON(t, "issue_closed.json", &issue)
	r := findResult(CheckIssue(&issue, nil, nil), "issue-closed")
	if r == nil || r.Level != Block {
		t.Fatal("want BLOCK issue-closed")
	}
}

func TestCheckIssueClaimed(t *testing.T) {
	var issue Issue
	readJSON(t, "issue_claimed.json", &issue)
	var comments []Comment
	readJSON(t, "issue_claimed_comments.json", &comments)

	rs := CheckIssue(&issue, comments, nil)
	claimed := findResult(rs, "issue-claimed")
	if claimed == nil || claimed.Level != Warn {
		t.Fatalf("want WARN issue-claimed, got %+v", rs)
	}
	if want := "@bob"; !containsFold(claimed.Message, want) {
		t.Errorf("message %q 未包含 %s", claimed.Message, want)
	}
	claim := findResult(rs, "issue-claim-comment")
	if claim == nil || claim.Level != Warn {
		t.Fatalf("want WARN issue-claim-comment, got %+v", rs)
	}
	if claim.Evidence[0].Line != 1 {
		t.Errorf("命中行 = %d, want 1", claim.Evidence[0].Line)
	}
}

func TestCheckIssueLinkedPR(t *testing.T) {
	var issue Issue
	readJSON(t, "issue_linked.json", &issue)
	var events []TimelineEvent
	readJSON(t, "issue_linked_timeline.json", &events)

	rs := CheckIssue(&issue, nil, events)
	r := findResult(rs, "issue-linked-pr")
	if r == nil || r.Level != Warn {
		t.Fatalf("want WARN issue-linked-pr, got %+v", rs)
	}
	if len(r.Evidence) != 1 {
		t.Errorf("只有 open 的联动 PR 才应计入, got %+v", r.Evidence)
	}
	if findResult(rs, "issue-closed") != nil {
		t.Error("open issue 不应报 issue-closed")
	}
}

func TestCheckIssueClean(t *testing.T) {
	var issue Issue
	readJSON(t, "issue_linked.json", &issue)
	if rs := CheckIssue(&issue, nil, nil); len(rs) != 0 {
		t.Fatalf("干净 issue 不应有结果: %+v", rs)
	}
}
