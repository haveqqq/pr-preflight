// Command pr-preflight checks a repository's contribution rules before you
// open a pull request.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/pr-preflight/pr-preflight/internal/preflight"
	"github.com/pr-preflight/pr-preflight/internal/ui"
)

const version = "v0.1.2"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "check":
		return runCheck(args[1:], stdout, stderr)
	case "diff":
		return runDiff(args[1:], stdout, stderr)
	case "rules":
		return runRules(stdout)
	case "ui":
		return runUI(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	case "version", "-v", "--version":
		fmt.Fprintf(stdout, "pr-preflight %s\n", version)
		return 0
	}
	fmt.Fprintf(stderr, "未知命令 %q\n\n", args[0])
	usage(stderr)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprint(w, `pr-preflight — 提 PR 前检查目标仓库的贡献规则

用法:
  pr-preflight check <owner/repo> [--issue N] [--base BRANCH] [--json] [--config FILE]
  pr-preflight diff [--base BRANCH] [--json] [--config FILE]
  pr-preflight rules
  pr-preflight ui [--port 8788] [--host 127.0.0.1] [--no-open]
  pr-preflight version

退出码: 0 = PASS, 1 = WARN, 2 = BLOCK

示例:
  pr-preflight check farion1231/cc-switch --issue 42 --base main
  pr-preflight check zhukunpenglinyutong/desktop-cc-gui --json
  pr-preflight diff --base master          # 推送前看自己分支相对 master 的改动
  pr-preflight ui                    # 本地网页 http://127.0.0.1:8788/

配置: 当前目录的 .preflight.yml
  ignore: [ai-policy]
  extra_block_phrases: ["no unsolicited PRs"]
  base: v1.2.9
  diff:
    base: main
    max_files: 10
    max_lines: 400
`)
}

func runUI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { usage(stderr) }
	port := fs.Int("port", 8788, "监听端口")
	host := fs.String("host", "127.0.0.1", "监听地址；0.0.0.0 会让同网络的其他人也能访问")
	noOpen := fs.Bool("no-open", false, "不自动打开浏览器")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "错误: ui 不接受位置参数 %q\n", fs.Arg(0))
		return 2
	}
	if err := ui.Serve(*host, *port, ui.Options{}, stdout, !*noOpen); err != nil {
		fmt.Fprintf(stderr, "错误: %v\n", err)
		return 1
	}
	return 0
}

func runRules(w io.Writer) int {
	fmt.Fprintf(w, "%-22s %-6s %s\n", "ID", "LEVEL", "说明")
	for _, r := range preflight.Rules {
		fmt.Fprintf(w, "%-22s %-6s %s — %s\n", r.ID, r.Level, r.Name, r.Summary)
	}
	return 0
}

func runCheck(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { usage(stderr) }
	issue := fs.Int("issue", 0, "要检查的 issue 编号")
	base := fs.String("base", "", "PR 目标分支（默认取仓库默认分支）")
	asJSON := fs.Bool("json", false, "输出结构化 JSON")
	configPath := fs.String("config", "", "配置文件路径（默认 .preflight.yml）")

	// Flags may appear before or after the positional repo argument.
	var repo string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		if repo == "" {
			repo = fs.Arg(0)
		}
		rest = fs.Args()[1:]
	}
	repo = strings.TrimSpace(repo)
	if !strings.Contains(repo, "/") || strings.Count(repo, "/") != 1 {
		fmt.Fprintln(stderr, "错误: 第一个参数必须是 owner/repo")
		return 2
	}

	cfg, err := preflight.LoadConfig(*configPath)
	if err != nil {
		fmt.Fprintf(stderr, "错误: %v\n", err)
		return 2
	}
	client, err := preflight.NewClient(repo)
	if err != nil {
		fmt.Fprintf(stderr, "错误: %v\n", err)
		return 2
	}

	report, err := preflight.Run(client, preflight.Options{
		Repo: repo, Issue: *issue, Base: *base, Config: cfg,
	})
	if err != nil {
		fmt.Fprintf(stderr, "错误: %v\n", err)
		return 2
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintf(stderr, "错误: %v\n", err)
			return 2
		}
		return report.ExitCode
	}
	printHuman(stdout, report, checkHeader(report))
	return report.ExitCode
}

// checkHeader is the remote-check headline: repo, base and default branch.
func checkHeader(r *preflight.Report) string {
	header := fmt.Sprintf("pr-preflight  %s  base=%s  default=%s", r.Repo, r.Base, r.DefaultBranch)
	if r.Issue > 0 {
		header += fmt.Sprintf("  issue=#%d", r.Issue)
	}
	return header
}

func printHuman(w io.Writer, r *preflight.Report, header string) {
	fmt.Fprintln(w, header)
	fmt.Fprintln(w, strings.Repeat("-", len([]rune(header))))

	for _, res := range r.Results {
		fmt.Fprintf(w, "%-5s  %s  %s\n", res.Level, res.Name, res.Message)
		for _, e := range res.Evidence {
			fmt.Fprintf(w, "       %s\n", evidence(e))
		}
	}

	var pass, warn, block int
	for _, res := range r.Results {
		switch res.Level {
		case preflight.Block:
			block++
		case preflight.Warn:
			warn++
		default:
			pass++
		}
	}

	fmt.Fprintln(w, strings.Repeat("-", len([]rune(header))))
	fmt.Fprintf(w, "结论: %s  (%d 阻塞 / %d 警告 / %d 通过)\n", r.Verdict, block, warn, pass)
	fmt.Fprintln(w, "下一步建议:")
	for i, s := range r.NextSteps {
		fmt.Fprintf(w, "  %d. %s\n", i+1, s)
	}
}

func evidence(e preflight.Evidence) string {
	var parts []string
	switch {
	case e.File != "" && e.Line > 0:
		parts = append(parts, fmt.Sprintf("%s:%d", e.File, e.Line))
	case e.File != "":
		parts = append(parts, e.File)
	}
	if e.Text != "" {
		parts = append(parts, fmt.Sprintf("«%s»", e.Text))
	}
	return strings.Join(parts, "  ")
}
