package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"github.com/pr-preflight/pr-preflight/internal/diff"
	"github.com/pr-preflight/pr-preflight/internal/preflight"
)

// runDiff checks the committed range between the current branch and its merge
// base with the base branch. It is local only: no network requests.
func runDiff(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { usage(stderr) }
	base := fs.String("base", "", "对比的基准分支（默认 .preflight.yml 的 diff.base → origin/HEAD → main）")
	asJSON := fs.Bool("json", false, "输出结构化 JSON")
	configPath := fs.String("config", "", "配置文件路径（默认 .preflight.yml）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "错误: diff 不接受位置参数 %q\n", fs.Arg(0))
		return 2
	}

	outcome, err := diff.Analyze(diff.Options{Base: *base, ConfigPath: *configPath})
	if err != nil {
		fmt.Fprintf(stderr, "错误: %v\n", err)
		return 2
	}
	report := outcome.Report

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(jsonReport{
			Report:    report,
			MergeBase: outcome.MergeBase,
			Files:     outcome.Files,
		}); err != nil {
			fmt.Fprintf(stderr, "错误: %v\n", err)
			return 2
		}
		return report.ExitCode
	}

	header := fmt.Sprintf("pr-preflight diff  %s  base=%s  merge-base=%s  %d 个文件",
		outcome.Repo, outcome.Base, outcome.MergeBase, len(outcome.Files))
	printHuman(stdout, report, header)
	return report.ExitCode
}

// jsonReport is the check report plus the local range metadata. Embedding the
// preflight.Report keeps verdict/exit_code/results identical to `check`.
type jsonReport struct {
	*preflight.Report
	MergeBase string      `json:"merge_base"`
	Files     []diff.File `json:"files"`
}
