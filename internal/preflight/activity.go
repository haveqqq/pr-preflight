package preflight

import "fmt"

// Activity is the maintainer responsiveness snapshot.
type Activity struct {
	MergedLast30    int // merged PRs in the last 30 days
	ClosedRecent    int // how many closed PRs were sampled
	MergedRecent    int // how many of those were merged
	DistinctAuthors int // distinct authors across the sampled merged PRs
}

// CheckActivity turns the snapshot into a result.
func CheckActivity(a Activity) Result {
	ev := Evidence{File: "api:search/issues", Text: fmt.Sprintf(
		"merged(30d)=%d closed20=%d merged20=%d authors=%d",
		a.MergedLast30, a.ClosedRecent, a.MergedRecent, a.DistinctAuthors)}

	switch {
	case a.MergedLast30 == 0:
		r := newResult("maintainer-activity", Warn, "30 天无合并，可能不是活跃项目", ev)
		r.Suggestion = "先确认维护者是否还在；长期无合并的仓库提 PR 大概率石沉大海"
		return r
	case a.ClosedRecent >= 10 && a.MergedRecent == 0:
		r := newResult("maintainer-activity", Warn,
			fmt.Sprintf("近 30 天合并 %d 个，但最近 %d 个关闭 PR 全部未合并", a.MergedLast30, a.ClosedRecent), ev)
		r.Suggestion = "合并率极低，先开 issue 问维护者的意愿"
		return r
	}
	return newResult("maintainer-activity", Pass,
		fmt.Sprintf("近 30 天合并 %d 个 PR，近 %d 个关闭 PR 中 %d 个被合并，涉及 %d 位作者",
			a.MergedLast30, a.ClosedRecent, a.MergedRecent, a.DistinctAuthors), ev)
}
