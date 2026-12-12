// Package ui serves a local single-page interface over the same preflight
// checks the CLI runs. Assets are embedded, so the binary works offline.
package ui

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pr-preflight/pr-preflight/internal/preflight"
)

//go:embed assets
var assets embed.FS

// pageFS is the embedded assets directory, ready for http.FileServerFS.
var pageFS = func() fs.FS {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		panic("internal/ui: 内嵌资源缺失: " + err.Error())
	}
	return sub
}()

// Request is one validated /api/check body.
type Request struct {
	Repo  string `json:"repo"`
	Issue int    `json:"issue,omitempty"`
	Base  string `json:"base,omitempty"`
}

// Runner performs one check. Tests inject a stub so no request leaves the host.
type Runner func(Request) (*preflight.Report, error)

// Options configures a Server.
type Options struct {
	// Runner defaults to liveRunner, which reads GitHub through gh or a token.
	Runner Runner
	// Exposed marks a non-loopback bind; the page then shows a warning banner.
	Exposed bool
}

// Server serves the embedded page and the JSON API.
type Server struct {
	run     Runner
	exposed bool
	busy    sync.Mutex
}

// New builds a Server. A nil Runner means real GitHub access.
func New(opts Options) *Server {
	run := opts.Runner
	if run == nil {
		run = liveRunner
	}
	return &Server{run: run, exposed: opts.Exposed}
}

// liveRunner is the production path: same client and checks as the CLI, but
// without .preflight.yml so a long-lived server is not tied to its start dir.
func liveRunner(req Request) (*preflight.Report, error) {
	client, err := preflight.NewClient(req.Repo)
	if err != nil {
		return nil, err
	}
	return preflight.Run(client, preflight.Options{Repo: req.Repo, Issue: req.Issue, Base: req.Base})
}

// Handler wires the API plus the embedded static files.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/check", s.handleCheck)
	mux.Handle("/", noCache(http.FileServerFS(pageFS)))
	return mux
}

// Serve listens on host:port, announces the URL, optionally opens a browser
// and blocks until the server stops.
func Serve(host string, port int, opts Options, out io.Writer, open bool) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("端口 %d 超出范围（1-65535）", port)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("监听 %s:%d: %w", host, port, err)
	}

	opts.Exposed = opts.Exposed || !isLoopback(host)
	srv := New(opts)

	url := browserURL(host, port)
	fmt.Fprintf(out, "pr-preflight ui  %s  (Ctrl+C 退出)\n", url)
	if opts.Exposed {
		fmt.Fprintf(out, "警告: 绑定在 %s，同网络的其他人也能访问本页。\n", host)
	}
	if open {
		if err := openBrowser(url); err != nil {
			fmt.Fprintf(out, "无法自动打开浏览器: %v（手动访问上面的地址即可）\n", err)
		}
	}

	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	return httpSrv.Serve(ln)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "只支持 GET")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "exposed": s.exposed})
}

func (s *Server) handleCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "只支持 POST")
		return
	}
	var req Request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return
	}
	if err := req.validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if !s.busy.TryLock() {
		writeError(w, http.StatusTooManyRequests, "已有检查在运行，等它结束后再试")
		return
	}
	defer s.busy.Unlock()

	rep, err := s.run(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, newResponse(rep))
}

var repoPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)

// validate rejects anything that is not owner/name plus an optional positive
// issue number.
func (req *Request) validate() error {
	repo := strings.TrimSpace(req.Repo)
	if repo == "" {
		return fmt.Errorf("repo 不能为空，格式 owner/repo")
	}
	if len(repo) > 200 || !repoPattern.MatchString(repo) {
		return fmt.Errorf("repo 必须是 owner/repo 形式，只含字母、数字、- _ .")
	}
	for _, seg := range strings.Split(repo, "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("repo 里的 owner 和 name 不能是 . 或 ..")
		}
	}
	req.Repo = repo
	if req.Issue < 0 {
		return fmt.Errorf("issue 必须是正整数")
	}
	req.Base = strings.TrimSpace(req.Base)
	if strings.ContainsAny(req.Base, " \t\r\n") {
		return fmt.Errorf("base 不能包含空白字符")
	}
	return nil
}

// checkResponse is the stable JSON shape the page consumes.
type checkResponse struct {
	Repo          string   `json:"repo"`
	Base          string   `json:"base"`
	DefaultBranch string   `json:"default_branch"`
	Issue         int      `json:"issue,omitempty"`
	Verdict       string   `json:"verdict"`
	ExitCode      int      `json:"exit_code"`
	Counts        counts   `json:"counts"`
	Results       []result `json:"results"`
	Suggestions   []string `json:"suggestions"`
}

type counts struct {
	Pass  int `json:"pass"`
	Warn  int `json:"warn"`
	Block int `json:"block"`
}

type result struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Level      string     `json:"level"`
	Message    string     `json:"message"`
	Suggestion string     `json:"suggestion,omitempty"`
	Skipped    []string   `json:"skipped,omitempty"`
	Evidence   []evidence `json:"evidence,omitempty"`
}

type evidence struct {
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Snippet string `json:"snippet,omitempty"`
}

func newResponse(rep *preflight.Report) checkResponse {
	out := checkResponse{
		Repo:          rep.Repo,
		Base:          rep.Base,
		DefaultBranch: rep.DefaultBranch,
		Issue:         rep.Issue,
		Verdict:       string(rep.Verdict),
		ExitCode:      rep.ExitCode,
		Results:       make([]result, 0, len(rep.Results)),
		Suggestions:   rep.NextSteps,
	}
	for _, r := range rep.Results {
		res := result{
			ID:         r.ID,
			Name:       r.Name,
			Level:      string(r.Level),
			Message:    r.Message,
			Suggestion: r.Suggestion,
			Skipped:    r.Skipped,
		}
		for _, e := range r.Evidence {
			res.Evidence = append(res.Evidence, evidence{File: e.File, Line: e.Line, Snippet: e.Text})
		}
		out.Results = append(out.Results, res)
		switch r.Level {
		case preflight.Block:
			out.Counts.Block++
		case preflight.Warn:
			out.Counts.Warn++
		default:
			out.Counts.Pass++
		}
	}
	if out.Suggestions == nil {
		out.Suggestions = []string{}
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// noCache keeps a rebuilt binary from being masked by a cached asset.
func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

// isLoopback reports whether host only accepts local connections.
func isLoopback(host string) bool {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if host == "" || strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// browserURL turns a wildcard bind address into something a browser can open.
func browserURL(host string, port int) string {
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/"
}

func openBrowser(url string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
