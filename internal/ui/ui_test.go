package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/pr-preflight/pr-preflight/internal/preflight"
)

func fakeReport(req Request) *preflight.Report {
	return &preflight.Report{
		Repo:          req.Repo,
		Base:          "main",
		DefaultBranch: "main",
		Issue:         req.Issue,
		Verdict:       preflight.Warn,
		ExitCode:      1,
		Results: []preflight.Result{
			{
				ID: "policy-process", Name: "前置流程", Level: preflight.Warn,
				Message:    "存在前置流程要求",
				Evidence:   []preflight.Evidence{{File: "CONTRIBUTING.md", Line: 198, Text: "Open an issue first"}},
				Suggestion: "先按文档走流程",
			},
			{
				ID: "default-branch", Name: "默认分支", Level: preflight.Pass,
				Message: "仓库默认分支 main",
			},
		},
		NextSteps: []string{"先按文档走流程"},
	}
}

func serverWith(run Runner) *Server {
	return New(Options{Runner: run})
}

func do(t *testing.T, srv *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestCheckOK(t *testing.T) {
	var got Request
	srv := serverWith(func(req Request) (*preflight.Report, error) {
		got = req
		return fakeReport(req), nil
	})

	rec := do(t, srv, http.MethodPost, "/api/check", `{"repo":"acme/widget","issue":7,"base":"dev"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("content-type = %q", ct)
	}
	if got.Repo != "acme/widget" || got.Issue != 7 || got.Base != "dev" {
		t.Errorf("runner 收到的请求 = %+v", got)
	}

	var resp checkResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v\n%s", err, rec.Body.String())
	}
	if resp.Repo != "acme/widget" || resp.Verdict != "WARN" || resp.ExitCode != 1 {
		t.Errorf("头部字段 = %+v", resp)
	}
	if resp.Issue != 7 || resp.Base != "main" || resp.DefaultBranch != "main" {
		t.Errorf("repo 元信息 = %+v", resp)
	}
	if resp.Counts != (counts{Pass: 1, Warn: 1}) {
		t.Errorf("counts = %+v, want 1 pass 1 warn", resp.Counts)
	}
	if len(resp.Results) != 2 || resp.Results[0].ID != "policy-process" {
		t.Fatalf("results = %+v", resp.Results)
	}
	ev := resp.Results[0].Evidence
	if len(ev) != 1 || ev[0].File != "CONTRIBUTING.md" || ev[0].Line != 198 || ev[0].Snippet != "Open an issue first" {
		t.Errorf("evidence = %+v", ev)
	}
	if resp.Results[0].Suggestion != "先按文档走流程" || resp.Results[0].Message == "" {
		t.Errorf("result 字段缺失: %+v", resp.Results[0])
	}
	if len(resp.Suggestions) != 1 || resp.Suggestions[0] != "先按文档走流程" {
		t.Errorf("suggestions = %v", resp.Suggestions)
	}
}

// A runner error is a gateway problem (GitHub or gh), not a client mistake.
func TestCheckRunnerError(t *testing.T) {
	srv := serverWith(func(Request) (*preflight.Report, error) {
		return nil, errors.New("gh api repos/x/y: exit status 1: gh: Not logged in to github.com")
	})
	rec := do(t, srv, http.MethodPost, "/api/check", `{"repo":"acme/widget"}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("错误响应不是 JSON: %v", err)
	}
	if !strings.Contains(body["error"], "Not logged in") {
		t.Errorf("error = %q，原始错误应透传", body["error"])
	}
}

func TestCheckInvalidInput(t *testing.T) {
	// The runner must never run for a rejected request.
	srv := serverWith(func(Request) (*preflight.Report, error) {
		t.Error("非法请求不应调用 runner")
		return fakeReport(Request{Repo: "x/y"}), nil
	})

	cases := []struct {
		name string
		body string
	}{
		{"缺 repo", `{"issue":3}`},
		{"没有斜杠", `{"repo":"acmewidget"}`},
		{"多段", `{"repo":"a/b/c"}`},
		{"上跳", `{"repo":"../x"}`},
		{"名字是 ..", `{"repo":"owner/.."}`},
		{"空白字符", `{"repo":"acme/wid get"}`},
		{"issue 为负", `{"repo":"acme/widget","issue":-3}`},
		{"issue 非整数", `{"repo":"acme/widget","issue":1.5}`},
		{"base 带空格", `{"repo":"acme/widget","base":"my branch"}`},
		{"不是 JSON", `not json`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, srv, http.MethodPost, "/api/check", tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
			}
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("错误响应不是 JSON: %v", err)
			}
			if strings.TrimSpace(body["error"]) == "" {
				t.Errorf("缺少 error 字段")
			}
		})
	}
}

func TestCheckWrongMethod(t *testing.T) {
	srv := serverWith(func(req Request) (*preflight.Report, error) { return fakeReport(req), nil })
	rec := do(t, srv, http.MethodGet, "/api/check", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if rec.Header().Get("Allow") != http.MethodPost {
		t.Errorf("Allow = %q", rec.Header().Get("Allow"))
	}
}

func TestHealth(t *testing.T) {
	rec := do(t, serverWith(nil), http.MethodGet, "/api/health", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body struct {
		OK      bool `json:"ok"`
		Exposed bool `json:"exposed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || body.Exposed {
		t.Errorf("health = %+v, want ok=true exposed=false", body)
	}

	exposed := New(Options{Exposed: true})
	rec = do(t, exposed, http.MethodGet, "/api/health", "")
	if !strings.Contains(rec.Body.String(), `"exposed":true`) {
		t.Errorf("非本机监听应标记 exposed: %s", rec.Body.String())
	}
}

// The page ships inside the binary; if the embed directive or a file name
// breaks, the server answers 404 instead of the form.
func TestEmbeddedAssets(t *testing.T) {
	srv := serverWith(nil)

	page := do(t, srv, http.MethodGet, "/", "")
	if page.Code != http.StatusOK {
		t.Fatalf("GET / = %d", page.Code)
	}
	if ct := page.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content-type = %q", ct)
	}
	for _, want := range []string{`id="check-form"`, `id="repo"`, `id="results"`, `id="cards"`, `id="lang-toggle"`} {
		if !strings.Contains(page.Body.String(), want) {
			t.Errorf("index.html 缺少 %s", want)
		}
	}
	if !strings.Contains(page.Body.String(), `data-i18n="`) {
		t.Error("index.html 没有任何 data-i18n 文案键")
	}

	for _, path := range []string{"/app.css", "/app.js", "/i18n.json"} {
		rec := do(t, srv, http.MethodGet, path, "")
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("GET %s = %d, %d bytes", path, rec.Code, rec.Body.Len())
		}
	}
	if !strings.Contains(do(t, srv, http.MethodGet, "/app.js", "").Body.String(), "/api/check") {
		t.Error("app.js 未指向 /api/check")
	}

	// The page fetches the copy table at boot; a raw non-JSON content type
	// would make res.json() fail and leave the page stuck in Chinese.
	i18n := do(t, srv, http.MethodGet, "/i18n.json", "")
	if ct := i18n.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("GET /i18n.json content-type = %q", ct)
	}
}

/* ---------- 中英双语文案表 ---------- */

// copyTable is assets/i18n.json: one flat key/value table per language.
type copyTable map[string]map[string]string

func loadCopyTable(t *testing.T) copyTable {
	t.Helper()
	raw, err := assets.ReadFile("assets/i18n.json")
	if err != nil {
		t.Fatalf("读取 i18n.json: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var table copyTable
	if err := dec.Decode(&table); err != nil {
		t.Fatalf("i18n.json 不是严格 JSON: %v", err)
	}
	if dec.More() {
		t.Fatal("i18n.json 在顶层 JSON 之后还有多余内容")
	}
	return table
}

// Every key must exist in both languages, with real copy on each side.
func TestI18nTableComplete(t *testing.T) {
	table := loadCopyTable(t)
	zh, en := table["zh"], table["en"]
	if len(zh) == 0 || len(en) == 0 {
		t.Fatalf("缺少语言表: zh=%d en=%d 条", len(zh), len(en))
	}
	if len(zh) != len(en) {
		t.Errorf("中英键数量不一致: zh=%d en=%d", len(zh), len(en))
	}
	for key, val := range zh {
		if strings.TrimSpace(val) == "" {
			t.Errorf("中文文案为空: %q", key)
		}
		if other, ok := en[key]; !ok {
			t.Errorf("英文缺键 %q", key)
		} else if strings.TrimSpace(other) == "" {
			t.Errorf("英文文案为空: %q", key)
		}
	}
	for key := range en {
		if _, ok := zh[key]; !ok {
			t.Errorf("中文缺键 %q", key)
		}
	}
}

var (
	// data-i18n="key", data-i18n-title="key", data-i18n-placeholder="key", ...
	markupKeyRe = regexp.MustCompile(`data-i18n(?:-[a-z-]+)?="([^"]+)"`)
	// t('key') and tr('key') are the only ways app.js reads the table.
	scriptKeyRe = regexp.MustCompile(`\btr?\(\s*'([^']+)'`)
)

// Guards both directions: markup and script never reference a missing key, and
// the table never carries copy nobody renders.
func TestI18nKeysMatchMarkup(t *testing.T) {
	table := loadCopyTable(t)

	page, err := assets.ReadFile("assets/index.html")
	if err != nil {
		t.Fatalf("读取 index.html: %v", err)
	}
	script, err := assets.ReadFile("assets/app.js")
	if err != nil {
		t.Fatalf("读取 app.js: %v", err)
	}

	used := map[string]bool{}
	for _, m := range markupKeyRe.FindAllStringSubmatch(string(page), -1) {
		used[m[1]] = true
	}
	for _, m := range scriptKeyRe.FindAllStringSubmatch(string(script), -1) {
		used[m[1]] = true
	}

	for key := range used {
		if _, ok := table["zh"][key]; !ok {
			t.Errorf("页面引用的键 %q 不在中文表里", key)
		}
		if _, ok := table["en"][key]; !ok {
			t.Errorf("页面引用的键 %q 不在英文表里", key)
		}
	}
	for key := range table["zh"] {
		if !used[key] {
			t.Errorf("文案键 %q 没有被页面引用", key)
		}
	}
}

func TestOnlyOneCheckAtATime(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := serverWith(func(req Request) (*preflight.Report, error) {
		entered <- struct{}{}
		<-release
		return fakeReport(req), nil
	})

	first := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/check", strings.NewReader(`{"repo":"acme/widget"}`)))
		first <- rec.Code
	}()

	<-entered // the first check holds the lock now
	rec := do(t, srv, http.MethodPost, "/api/check", `{"repo":"acme/widget"}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("并发请求 status = %d, want 429: %s", rec.Code, rec.Body.String())
	}
	close(release)
	if code := <-first; code != http.StatusOK {
		t.Errorf("第一个请求 status = %d, want 200", code)
	}
}
