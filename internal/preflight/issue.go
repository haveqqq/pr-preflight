package preflight

import "fmt"

// GitUser is a GitHub login.
type GitUser struct {
	Login string `json:"login"`
}

// PullRequestRef is the `pull_request` marker GitHub puts on issues that are
// actually pull requests.
type PullRequestRef struct {
	URL     string `json:"url"`
	HTMLURL string `json:"html_url"`
}

// Issue is the subset of /issues/{n} the checks need.
type Issue struct {
	Number      int             `json:"number"`
	Title       string          `json:"title"`
	State       string          `json:"state"`
	HTMLURL     string          `json:"html_url"`
	User        GitUser         `json:"user"`
	Assignee    *GitUser        `json:"assignee"`
	Assignees   []GitUser       `json:"assignees"`
	PullRequest *PullRequestRef `json:"pull_request"`
}

// Comment is the subset of /issues/{n}/comments the checks need.
type Comment struct {
	User      GitUser `json:"user"`
	Body      string  `json:"body"`
	CreatedAt string  `json:"created_at"`
}

// TimelineEvent is the subset of /issues/{n}/timeline the checks need.
type TimelineEvent struct {
	Event  string  `json:"event"`
	Actor  GitUser `json:"actor"`
	Source *struct {
		Type  string `json:"type"`
		Issue struct {
			Number      int             `json:"number"`
			Title       string          `json:"title"`
			State       string          `json:"state"`
			HTMLURL     string          `json:"html_url"`
			PullRequest *PullRequestRef `json:"pull_request"`
		} `json:"issue"`
	} `json:"source"`
}

// claimPhrases are how people grab an issue in a comment.
var claimPhrases = []string{"/claim", "认领", "i'll take", "i’ll take", "我来了"}

// CheckIssue runs every issue-level rule against already fetched JSON. It is
// pure so the tests can feed fixtures without touching the network.
func CheckIssue(issue *Issue, comments []Comment, events []TimelineEvent) []Result {
	if issue == nil {
		return nil
	}
	var out []Result
	ref := fmt.Sprintf("#%d", issue.Number)

	if issue.PullRequest != nil {
		out = append(out, newResult("issue-is-pr", Block,
			ref+" 是一个 PR 编号，不是 issue",
			Evidence{File: "api:issues/" + ref, Text: issue.PullRequest.HTMLURL}))
	}
	if issue.State == "closed" {
		out = append(out, newResult("issue-closed", Block,
			ref+" 已关闭，基于它提 PR 通常会被忽略",
			Evidence{File: "api:issues/" + ref, Text: issue.Title}))
	}

	var claimed []string
	if issue.Assignee != nil && issue.Assignee.Login != "" {
		claimed = append(claimed, issue.Assignee.Login)
	}
	for _, a := range issue.Assignees {
		if a.Login != "" && (len(claimed) == 0 || claimed[0] != a.Login) {
			claimed = append(claimed, a.Login)
		}
	}
	if len(claimed) > 0 {
		out = append(out, newResult("issue-claimed", Warn,
			ref+" 已被 @"+claimed[0]+" 认领，先确认对方进度",
			Evidence{File: "api:issues/" + ref, Text: "assignees: " + joinLogins(claimed)}))
	}

	if c, idx, phrase, ok := firstClaim(comments); ok {
		out = append(out, newResult("issue-claim-comment", Warn,
			ref+" 的评论里有人表达了认领意向（"+phrase+"）",
			Evidence{File: "api:issues/" + ref + "/comments", Line: idx + 1,
				Text: "@" + c.User.Login + ": " + excerpt(c.Body)}))
	}

	var linked []Evidence
	for _, e := range events {
		if e.Event != "cross-referenced" || e.Source == nil {
			continue
		}
		si := e.Source.Issue
		if si.PullRequest == nil || si.State != "open" {
			continue
		}
		linked = append(linked, Evidence{File: "api:issues/" + ref + "/timeline",
			Text: fmt.Sprintf("#%d [open] %s", si.Number, si.Title)})
	}
	if len(linked) > 0 {
		out = append(out, newResult("issue-linked-pr", Warn,
			fmt.Sprintf("%s 已有 %d 个关联的 open PR，先看是否被抢先", ref, len(linked)), linked...))
	}
	return out
}

// firstClaim returns the first comment that claims the issue.
func firstClaim(comments []Comment) (Comment, int, string, bool) {
	for i, c := range comments {
		for _, p := range claimPhrases {
			if containsFold(c.Body, p) {
				return c, i, p, true
			}
		}
	}
	return Comment{}, 0, "", false
}

func joinLogins(logins []string) string {
	s := ""
	for i, l := range logins {
		if i > 0 {
			s += ", "
		}
		s += "@" + l
	}
	return s
}
