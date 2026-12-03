package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/runs"
	"github.com/henriquezani/factory/internal/sandbox"
)

type fakeBoard struct {
	mu       sync.Mutex
	items    []board.Item
	comments map[int][]board.Comment
	calls    int
	fail     bool
	// posted are the comments written: "<number> <marker or user>: <body>".
	posted       []string
	created      []string
	moved        []string
	commentReads int
}

func (b *fakeBoard) Comment(card config.Card, marker, body string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.posted = append(b.posted, fmt.Sprintf("%d %s: %s", card.Number, marker, body))
	b.comments[card.Number] = append(b.comments[card.Number], comment(marker, body))
	return "https://github.com/x/y/issues/1#c", nil
}

func (b *fakeBoard) Answer(card config.Card, body string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.posted = append(b.posted, fmt.Sprintf("%d user: %s", card.Number, body))
	b.comments[card.Number] = append(b.comments[card.Number], comment(board.UserStage, body))
	return "https://github.com/x/y/issues/1#c", nil
}

func (b *fakeBoard) CreateIssue(repo *config.Repo, title, body string, labels []string) (board.Created, error) {
	b.created = append(b.created, fmt.Sprintf("%s %q %q %v", repo.Key, title, body, labels))
	return board.Created{Card: config.Card{Repo: repo, Number: 99}, URL: "https://github.com/" + repo.GitHub + "/issues/99", ID: 999}, nil
}

func (b *fakeBoard) AddSubIssue(parent config.Card, id int64) error {
	b.created = append(b.created, fmt.Sprintf("sub-issue of %s: %d", parent.Ref(), id))
	return nil
}

func (b *fakeBoard) Move(card config.Card, column string) (string, string, error) {
	b.moved = append(b.moved, fmt.Sprintf("%s → %s", card.Ref(), column))
	return "", column, nil
}

func (b *fakeBoard) Cards() ([]board.Item, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	if b.fail {
		return nil, errors.New("gh: network down")
	}
	return b.items, nil
}

func (b *fakeBoard) Comments(card config.Card) ([]board.Comment, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.commentReads++
	return b.comments[card.Number], nil
}

type fakeSandboxes struct {
	mu    sync.Mutex
	slots map[int]sandbox.Slot
	dirty []string
}

func (s *fakeSandboxes) Slots() (map[int]sandbox.Slot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.slots, nil
}

func (s *fakeSandboxes) Info(card config.Card) (sandbox.Info, error) {
	return sandbox.Info{Slot: 1, Card: card.Ref(), Branch: card.Branch(), Options: []string{}, Path: "/sandboxes/" + card.Branch(),
		Show: []string{"app http://localhost:8100"}, Status: []string{"app  running"},
		Worktrees: []sandbox.WorktreeInfo{{Repo: "shop", Path: "/sandboxes/" + card.Branch(), Ahead: 2, Dirty: len(s.dirty)}}}, nil
}

func (s *fakeSandboxes) Dirty(config.Card) ([]string, error) { return s.dirty, nil }

type fakeLauncher struct {
	launched [][]string
	busy     bool
}

func (l *fakeLauncher) Launch(cfg *config.Config, card, action string, args []string) (Job, error) {
	l.launched = append(l.launched, args)
	return Job{ID: "1", Factory: cfg.Name, Card: card, Action: action}, nil
}
func (l *fakeLauncher) Jobs() []Job              { return nil }
func (l *fakeLauncher) Job(string) (Job, bool)   { return Job{}, false }
func (l *fakeLauncher) Busy(string, string) bool { return l.busy }

func comment(stage, body string) board.Comment { return board.Comment{Stage: stage, Body: body} }

// newServer is the Shop factory with a board of cards in every column, a
// sandbox for shop-17 and a clock the test moves.
func newServer(t *testing.T) (*Server, *fakeBoard, *fakeSandboxes, *fakeLauncher, *time.Time) {
	t.Helper()
	cfg, err := config.Load("../../testdata/shop")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Sandbox.Dir = t.TempDir()
	b := &fakeBoard{
		items: []board.Item{
			{Repo: "acme/shop", Number: 10, Title: "Todo", Column: "Todo"},
			{Repo: "acme/shop", Number: 44, Title: "Painel", URL: "https://github.com/acme/shop/issues/44", Column: "Refinement"},
			{Repo: "acme/shop", Number: 30, Title: "Parado", Column: "Needs You", Labels: []string{"precisa: decisão"}},
			{Repo: "acme/agent", Number: 4, Title: "Agente", Column: "Approved"},
			{Repo: "acme/shop", Number: 12, Title: "Feito", Column: "Done"},
			{Repo: "acme/shop", Number: 17, Title: "Feito com sandbox", Column: "Done"},
			{Repo: "someone/else", Number: 5, Title: "Outro", Column: "Refinement"},
		},
		comments: map[int][]board.Comment{
			44: {comment("spec", "## Especificação")},
			// Decide counts rejections since the card last left Needs You: none here.
			30: {comment("spec", ""), comment("implementation", ""), comment("review:rejected", ""),
				comment("needs-you", "## Precisa de você\n\nO agente perguntou:\n\nQual porta usar?\nOutra linha\nMais uma")},
			4: {comment("approved", "## Aprovado\n\n- https://github.com/acme/agent/pull/9\n- https://github.com/acme/shop/pull/55")},
		},
	}
	s := &fakeSandboxes{slots: map[int]sandbox.Slot{1: {Number: 1, Branch: "shop-17"}}}
	l := &fakeLauncher{}
	clock := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	server := &Server{Factories: []*Factory{{Name: cfg.Name, Config: cfg, Board: b, Sandboxes: s}}, Launcher: l, Addr: "127.0.0.1:7400", Token: testToken, Now: func() time.Time { return clock }}
	return server, b, s, l, &clock
}

const testToken = "test-token"

func get(t *testing.T, server *Server, path string, into any) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", path, nil)
	request.Host = "127.0.0.1:7400"
	server.Handler().ServeHTTP(recorder, request)
	if into != nil {
		if err := json.Unmarshal(recorder.Body.Bytes(), into); err != nil {
			t.Fatalf("GET %s: %v\n%s", path, err, recorder.Body)
		}
	}
	return recorder
}

func post(server *Server, path, body, origin string) *httptest.ResponseRecorder {
	return postToken(server, path, body, origin, testToken)
}

func postToken(server *Server, path, body, origin, token string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", path, strings.NewReader(body))
	request.Host = "127.0.0.1:7400"
	if token != "" {
		request.Header.Set(TokenHeader, token)
	}
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func TestPageAndListen(t *testing.T) {
	server, _, _, _, _ := newServer(t)
	recorder := get(t, server, "/", nil)
	if recorder.Code != 200 || !strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/html") || !strings.Contains(recorder.Body.String(), "<title>") {
		t.Fatalf("GET /: %d %s", recorder.Code, recorder.Header())
	}
	cases := []struct {
		flag     string
		port     int
		registry string
		want     string
	}{
		{"", 0, "", "127.0.0.1:7400"},
		{"", 0, "localhost:9000", "localhost:9000"},
		{"", 7500, "localhost:9000", "localhost:7500"},
		{"127.0.0.1:8001", 0, "localhost:9000", "127.0.0.1:8001"},
		{"[::1]:8002", 0, "", "[::1]:8002"},
	}
	for _, c := range cases {
		if got, err := Listen(c.flag, c.port, c.registry, ""); err != nil || got != c.want {
			t.Errorf("Listen(%q, %d, %q) = %q, %v; want %q", c.flag, c.port, c.registry, got, err, c.want)
		}
	}
	for _, c := range []struct {
		flag, auth, want string
		port             int
	}{
		{"0.0.0.0:7400", "", "only listens on this machine", 0},
		{"192.168.0.10:7400", "none", "only listens on this machine", 0},
		{"", "github", "not supported yet", 0},
		{"", "", "is not a port", 70000},
		{"7400", "", "missing port", 0},
	} {
		if _, err := Listen(c.flag, c.port, "", c.auth); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Listen(%q, %d, auth %q): expected %q, got %v", c.flag, c.port, c.auth, c.want, err)
		}
	}
}

func TestStateShowsThePipelineCards(t *testing.T) {
	server, _, _, _, _ := newServer(t)
	var state State
	get(t, server, "/api/state", &state)

	var refs []string
	for _, card := range state.Cards {
		refs = append(refs, card.Ref)
	}
	if got := strings.Join(refs, " "); got != "shop-44 shop-30 agent-4 shop-17" {
		t.Fatalf("cards %s", got)
	}
	refinement, needsYou, approved := state.Cards[0], state.Cards[1], state.Cards[2]
	if refinement.LastMarker != "spec" || refinement.NeedsYou != nil || refinement.URL == "" {
		t.Fatalf("refinement %+v", refinement)
	}
	if needsYou.NeedsYou == nil || needsYou.NeedsYou.Reason != "decisão" || !needsYou.NeedsYou.Waiting ||
		needsYou.NeedsYou.Excerpt != "O agente perguntou:\nQual porta usar?\nOutra linha" || needsYou.Rejections != 0 || needsYou.LastMarker != "needs-you" {
		t.Fatalf("needs you %+v %+v", needsYou, needsYou.NeedsYou)
	}
	if strings.Join(approved.PullRequests, " ") != "https://github.com/acme/agent/pull/9 https://github.com/acme/shop/pull/55" {
		t.Fatalf("approved %+v", approved)
	}
	if len(state.Sandboxes) != 2 || state.Sandboxes[0].Card != "shop-17" || state.Sandboxes[0].Worktrees[0].Ahead != 2 || !state.Sandboxes[1].Free {
		t.Fatalf("sandboxes %+v", state.Sandboxes)
	}
	if state.BoardError != "" || state.BoardReadAt == nil {
		t.Fatalf("board %q %v", state.BoardError, state.BoardReadAt)
	}

	// A free slot is only {slot, free}.
	recorder := get(t, server, "/api/state", nil)
	if !strings.Contains(recorder.Body.String(), `{"free":true,"slot":2}`) {
		t.Fatalf("free slot: %s", recorder.Body)
	}
}

func TestTheBoardIsCachedAndKeptWhenGhFails(t *testing.T) {
	server, b, _, _, clock := newServer(t)
	get(t, server, "/api/state", nil)
	*clock = clock.Add(20 * time.Second)
	get(t, server, "/api/state", nil)
	if b.calls != 1 {
		t.Fatalf("read the board %d times within the cache", b.calls)
	}
	get(t, server, "/api/state?refresh=1", nil)
	*clock = clock.Add(31 * time.Second)
	get(t, server, "/api/state", nil)
	if b.calls != 3 {
		t.Fatalf("expected a read on refresh and after the cache, got %d", b.calls)
	}

	b.fail = true
	var state State
	get(t, server, "/api/state?refresh=1", &state)
	if !strings.Contains(state.BoardError, "network down") || len(state.Cards) != 4 || len(state.Sandboxes) != 2 || state.BoardReadAt == nil {
		t.Fatalf("failed reading: %q %d cards %d slots %v", state.BoardError, len(state.Cards), len(state.Sandboxes), state.BoardReadAt)
	}
}

func TestHistoryReadsTheCardsLogs(t *testing.T) {
	server, _, _, _, _ := newServer(t)
	logs := filepath.Join(server.Factories[0].Config.Sandbox.Dir, "logs")
	os.MkdirAll(logs, 0o755)
	write := func(name, content string) { os.WriteFile(filepath.Join(logs, name), []byte(content), 0o644) }
	write("shop-44-spec-20261202-091426.json", `{"result": "Feito.\nRESULT: spec", "duration_ms": 60000, "total_cost_usd": 1.5}`)
	write("shop-44-review-20261202-093000.json", `{"result": "RESULT: review:approved", "is_error": true, "duration_ms": 1000, "total_cost_usd": 0.25}`)
	write("shop-44-test-20261202-094500.json", `not json`)
	write("shop-44-test-20261202-094500.stderr", `boom`)
	write("shop-4-spec-20261202-080000.json", `{"result": "RESULT: spec"}`)
	write("shop-44-unknown-20261202-080000.json", `{"result": "RESULT: spec"}`)

	var history History
	get(t, server, "/api/cards/44/history", &history)
	if len(history.Sessions) != 3 {
		t.Fatalf("sessions %+v", history.Sessions)
	}
	var got []string
	for _, session := range history.Sessions {
		got = append(got, session.Stage+"="+session.Result)
	}
	if strings.Join(got, " ") != "spec=spec review=erro test=erro" {
		t.Fatalf("got %v", got)
	}
	if history.TotalCostUsd != 1.75 || history.TotalDurationMs != 61000 || !strings.HasSuffix(history.Sessions[2].Stderr, ".stderr") {
		t.Fatalf("totals %+v", history)
	}
	if recorder := get(t, server, "/api/cards/abc/history", nil); recorder.Code != 400 {
		t.Fatalf("an invalid card: %d", recorder.Code)
	}
}

func TestDownRefusesADirtySandbox(t *testing.T) {
	server, _, sandboxes, launcher, _ := newServer(t)
	sandboxes.dirty = []string{"/sandboxes/shop-17"}
	recorder := post(server, "/api/sandboxes/shop-17/down", "", "")
	if recorder.Code != 409 || !strings.Contains(recorder.Body.String(), "uncommitted") || len(launcher.launched) != 0 {
		t.Fatalf("dirty down: %d %s %v", recorder.Code, recorder.Body, launcher.launched)
	}
	sandboxes.dirty = nil
	recorder = post(server, "/api/sandboxes/17/down", "", "")
	if recorder.Code != 202 || strings.Join(launcher.launched[0], " ") != "sandbox down shop-17" {
		t.Fatalf("clean down: %d %v", recorder.Code, launcher.launched)
	}
}

func TestUpChecksOptionsAndCards(t *testing.T) {
	server, _, _, launcher, _ := newServer(t)
	if recorder := post(server, "/api/sandboxes/shop-17/up", `{"options":["agent"]}`, ""); recorder.Code != 202 {
		t.Fatalf("up: %d %s", recorder.Code, recorder.Body)
	}
	if strings.Join(launcher.launched[0], " ") != "sandbox up shop-17 --agent" {
		t.Fatalf("launched %v", launcher.launched)
	}
	if recorder := post(server, "/api/sandboxes/shop-17/up", `{"options":["x"]}`, ""); recorder.Code != 400 || !strings.Contains(recorder.Body.String(), "unknown option --x") {
		t.Fatalf("unknown option: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := post(server, "/api/sandboxes/abc/up", `{}`, ""); recorder.Code != 400 {
		t.Fatalf("invalid card: %d", recorder.Code)
	}
}

func TestRunRefusesABusyCard(t *testing.T) {
	server, _, _, launcher, _ := newServer(t)
	if recorder := post(server, "/api/cards/44/run", `{"dryRun":true}`, ""); recorder.Code != 202 {
		t.Fatalf("dry run: %d %s", recorder.Code, recorder.Body)
	}
	if strings.Join(launcher.launched[0], " ") != "run shop-44 --dry-run" {
		t.Fatalf("launched %v", launcher.launched)
	}
	launcher.busy = true
	if recorder := post(server, "/api/cards/44/run", `{}`, ""); recorder.Code != 409 {
		t.Fatalf("busy with an action: %d", recorder.Code)
	}
	launcher.busy = false
	runs.Write(RunsDir(server.Factories[0].Config), runs.Run{Branch: "shop-44", PID: os.Getpid()})
	if recorder := post(server, "/api/cards/44/run", `{}`, ""); recorder.Code != 409 || len(launcher.launched) != 1 {
		t.Fatalf("busy with a run: %d %v", recorder.Code, launcher.launched)
	}
	var state State
	get(t, server, "/api/state", &state)
	if len(state.Running) != 1 || state.Running[0].Branch != "shop-44" {
		t.Fatalf("running %+v", state.Running)
	}
}

func TestPostsFromOtherSitesAreRefused(t *testing.T) {
	server, _, _, launcher, _ := newServer(t)
	if recorder := post(server, "/api/cards/44/run", `{}`, "http://evil.example"); recorder.Code != 403 || len(launcher.launched) != 0 {
		t.Fatalf("other site: %d %v", recorder.Code, launcher.launched)
	}
	for _, origin := range []string{"http://127.0.0.1:7400", "http://localhost:7400", ""} {
		if recorder := post(server, "/api/cards/44/run", `{"dryRun":true}`, origin); recorder.Code != 202 {
			t.Errorf("origin %q: %d", origin, recorder.Code)
		}
	}
	if recorder := post(server, "/api/cards/44/run", `{}`, "http://127.0.0.1:9999"); recorder.Code != 403 {
		t.Fatalf("another port of this machine: %d", recorder.Code)
	}
	for _, token := range []string{"", "wrong"} {
		if recorder := postToken(server, "/api/cards/44/run", `{}`, "", token); recorder.Code != 403 || !strings.Contains(recorder.Body.String(), "token") {
			t.Errorf("token %q: %d %s", token, recorder.Code, recorder.Body)
		}
	}
	if len(launcher.launched) != 3 {
		t.Fatalf("launched %v", launcher.launched)
	}

	// A name that a DNS trick points at this machine is not the dashboard.
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/", nil)
	request.Host = "evil.example:7400"
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != 403 {
		t.Fatalf("host evil.example: %d", recorder.Code)
	}
}

func TestFactoriesAreChosenByName(t *testing.T) {
	server, _, _, _, _ := newServer(t)
	server.Factories = append(server.Factories, &Factory{Name: "broken", Error: "schemaVersion is missing"})
	var factories []FactoryInfo
	get(t, server, "/api/factories", &factories)
	if len(factories) != 2 || factories[0].Name != "shop" || len(factories[0].Options) != 1 || factories[0].Options[0].Name != "agent" || factories[1].Error == "" {
		t.Fatalf("factories %+v", factories)
	}
	if recorder := get(t, server, "/api/state?factory=broken", nil); recorder.Code != 409 || !strings.Contains(recorder.Body.String(), "schemaVersion") {
		t.Fatalf("invalid factory: %d %s", recorder.Code, recorder.Body)
	}
	if recorder := get(t, server, "/api/state?factory=nope", nil); recorder.Code != 404 {
		t.Fatalf("unknown factory: %d", recorder.Code)
	}
	if recorder := get(t, server, "/api/state?factory=shop", nil); recorder.Code != 200 {
		t.Fatalf("by name: %d", recorder.Code)
	}
}

func TestPageRoutes(t *testing.T) {
	server, _, _, _, _ := newServer(t)
	server.Page = fstest.MapFS{
		"index.html":       {Data: []byte("<head><title>page</title></head>")},
		"assets/app-1.js":  {Data: []byte("console.log(1)")},
		".keep":            {Data: nil},
		"assets/app-1.css": {Data: []byte("body{}")},
	}
	for _, path := range []string{"/", "/inbox", "/f/loja", "/index.html", "/.keep"} {
		recorder := get(t, server, path, nil)
		// The page carries the token for its POSTs.
		if recorder.Code != 200 || recorder.Body.String() != "<head><title>page</title><meta name=\"factory-token\" content=\"test-token\">\n</head>" || recorder.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("GET %s: %d %q %s", path, recorder.Code, recorder.Body, recorder.Header())
		}
	}
	recorder := get(t, server, "/assets/app-1.js", nil)
	if recorder.Code != 200 || recorder.Body.String() != "console.log(1)" || !strings.Contains(recorder.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("GET /assets/app-1.js: %d %q %s", recorder.Code, recorder.Body, recorder.Header())
	}
	recorder = get(t, server, "/api/nope", nil)
	if recorder.Code != 404 || !strings.Contains(recorder.Body.String(), `"error"`) {
		t.Errorf("GET /api/nope: %d %q", recorder.Code, recorder.Body)
	}

	// A binary built without the page says how to build it.
	server.Page = fstest.MapFS{".keep": {Data: nil}}
	recorder = get(t, server, "/inbox", nil)
	if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), "make build") {
		t.Errorf("GET /inbox without a build: %d %q", recorder.Code, recorder.Body)
	}
}

func jsonUnmarshal(data []byte, into any) error { return json.Unmarshal(data, into) }
