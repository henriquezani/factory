// Package dashboard serves the factory dashboard: a local page that shows,
// for each registered factory, its sandboxes, the cards in its pipeline,
// what is running now and each card's history, and that brings sandboxes up
// and down and runs cards by starting the factory binary itself.
//
// The dashboard keeps no state of its own: it reads the board, the sandbox
// slots, the live runs (internal/runs) and the logs every time.
package dashboard

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/pipeline"
	"github.com/henriquezani/factory/internal/runs"
	"github.com/henriquezani/factory/internal/sandbox"
)

// DefaultListen is where the dashboard listens without --listen or
// dashboard.listen in the registry.
const DefaultListen = "127.0.0.1:7400"

// BoardCache is how long a reading of the board is reused.
const BoardCache = 30 * time.Second

// Board is what the dashboard reads and writes of a factory's board: it
// answers gates and Needs You and opens issues.
type Board interface {
	Cards() ([]board.Item, error)
	Comments(config.Card) ([]board.Comment, error)
	Comment(card config.Card, marker, body string) (string, error)
	Answer(card config.Card, body string) (string, error)
	board.Opener
}

// Sandboxes is what the dashboard reads of a factory's sandboxes.
type Sandboxes interface {
	Slots() (map[int]sandbox.Slot, error)
	Info(config.Card) (sandbox.Info, error)
	Dirty(config.Card) ([]string, error)
}

// Factory is one factory the dashboard shows. A factory whose definition
// does not load has only Name and Error.
type Factory struct {
	Name      string
	Error     string
	Config    *config.Config
	Board     Board
	Sandboxes Sandboxes
}

// Server is the dashboard.
type Server struct {
	Factories []*Factory
	Launcher  Launcher
	// Addr is host:port the dashboard listens on, for the Origin check.
	Addr string
	// Page is the page's built files; the embedded web/dist when nil.
	Page fs.FS
	// Token is what every POST must carry in X-Factory-Token. The page gets
	// it in its index.html, which another site cannot read; Handler makes
	// one when it is empty.
	Token string
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	mu      sync.Mutex
	boards  map[string]*boardReading
	metrics map[string]*metricsReading
	closed  map[string][]board.Comment
}

type boardReading struct {
	cards  []Card
	readAt time.Time
	err    string
	// stale is set by an action that changed the board.
	stale bool
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Handler returns the dashboard's routes.
func (s *Server) Handler() http.Handler {
	if s.Token == "" {
		s.Token = newToken()
	}
	mux := http.NewServeMux()
	files := s.Page
	if files == nil {
		files = pageFiles()
	}
	mux.HandleFunc("GET /", pageHandler(files, s.Token))
	mux.HandleFunc("GET /api/factories", s.factories)
	mux.HandleFunc("GET /api/overview", s.overview)
	mux.HandleFunc("GET /api/inbox", s.inbox)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("GET /api/state", s.withFactory(s.state))
	mux.HandleFunc("GET /api/pipeline", s.withFactory(s.pipeline))
	mux.HandleFunc("GET /api/definition", s.definition)
	mux.HandleFunc("GET /api/metrics", s.withFactory(s.metricsRoute))
	mux.HandleFunc("GET /api/cards/{card}/history", s.withFactory(s.history))
	mux.HandleFunc("GET /api/jobs", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, s.Launcher.Jobs()) })
	mux.HandleFunc("GET /api/jobs/{id}", s.job)
	mux.HandleFunc("POST /api/sandboxes/{card}/up", s.guard(s.withFactory(s.up)))
	mux.HandleFunc("POST /api/sandboxes/{card}/down", s.guard(s.withFactory(s.down)))
	mux.HandleFunc("POST /api/cards/{card}/run", s.guard(s.withFactory(s.run)))
	mux.HandleFunc("POST /api/cards/{card}/answer", s.guard(s.withFactory(s.answer)))
	mux.HandleFunc("POST /api/cards/{card}/gate", s.guard(s.withFactory(s.gate)))
	mux.HandleFunc("POST /api/issues", s.guard(s.withFactory(s.newIssue)))
	return s.localHost(mux)
}

func newToken() string {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return hex.EncodeToString(buf)
}

// localHost refuses a request whose Host is not this machine: a site whose
// name a DNS trick points at 127.0.0.1 must not read the page or its token.
func (s *Server) localHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			host = h
		}
		if !loopback(strings.Trim(host, "[]")) {
			writeError(w, http.StatusForbidden, "the dashboard only answers to 127.0.0.1, localhost or [::1]")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// guard refuses a POST that does not come from the dashboard's own page:
// the dashboard has no login, so a site open in the browser must not start
// factory runs. The page sends the token it was served with, which another
// site cannot read; a browser's Origin, when sent, must be the dashboard's.
func (s *Server) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && !slices.Contains(s.origins(), origin) {
			writeError(w, http.StatusForbidden, "this action only comes from the dashboard's own page")
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(TokenHeader)), []byte(s.Token)) != 1 {
			writeError(w, http.StatusForbidden, "this action needs the dashboard's token: reload the page")
			return
		}
		next(w, r)
	}
}

// TokenHeader carries the dashboard's token on a POST.
const TokenHeader = "X-Factory-Token"

func (s *Server) origins() []string {
	host, port, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return nil
	}
	origins := []string{"http://127.0.0.1:" + port, "http://localhost:" + port, "http://[::1]:" + port}
	if host != "" && host != "127.0.0.1" && host != "localhost" && host != "::1" {
		origins = append(origins, "http://"+net.JoinHostPort(host, port))
	}
	return origins
}

type factoryHandler func(w http.ResponseWriter, r *http.Request, f *Factory)

// withFactory picks the factory of ?factory=<name>, the first one without it.
func (s *Server) withFactory(next factoryHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, ok := s.pick(w, r)
		if !ok {
			return
		}
		if f.Config == nil {
			writeError(w, http.StatusConflict, fmt.Sprintf("factory %s is invalid: %s", f.Name, f.Error))
			return
		}
		next(w, r, f)
	}
}

// pick is the factory of ?factory=<name>, the first one without it, valid
// or not.
func (s *Server) pick(w http.ResponseWriter, r *http.Request) (*Factory, bool) {
	if len(s.Factories) == 0 {
		writeError(w, http.StatusNotFound, "no factory: register one with factory factories add <dir>")
		return nil, false
	}
	f := s.Factories[0]
	if name := r.URL.Query().Get("factory"); name != "" {
		if f = s.named(name); f == nil {
			writeError(w, http.StatusNotFound, fmt.Sprintf("no factory named %q", name))
			return nil, false
		}
	}
	return f, true
}

// FactoryInfo is a factory in the selector.
type FactoryInfo struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Path        string   `json:"path"`
	Error       string   `json:"error,omitempty"`
	Options     []Option `json:"options"`
	// Repos and Columns are for the new card form.
	Repos   []RepoInfo `json:"repos"`
	Columns []Column   `json:"columns"`
}

// RepoInfo is one of a factory's repositories.
type RepoInfo struct {
	Key     string `json:"key"`
	GitHub  string `json:"github"`
	Default bool   `json:"default"`
}

// Column is a column of the board.
type Column struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// Option is a sandbox option, for the up form.
type Option struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (s *Server) factories(w http.ResponseWriter, r *http.Request) {
	list := []FactoryInfo{}
	for _, f := range s.Factories {
		info := FactoryInfo{Name: f.Name, Error: f.Error, Options: []Option{}, Repos: []RepoInfo{}, Columns: []Column{}}
		if f.Config != nil {
			info.Description, info.Path = f.Config.Description, f.Config.Path
			for _, name := range slices.Sorted(maps.Keys(f.Config.Sandbox.Options)) {
				info.Options = append(info.Options, Option{Name: name, Description: f.Config.Sandbox.Options[name].Description})
			}
			for _, repo := range f.Config.Repos {
				info.Repos = append(info.Repos, RepoInfo{Key: repo.Key, GitHub: repo.GitHub, Default: repo.Default})
			}
			for _, column := range f.Config.Board.Columns {
				info.Columns = append(info.Columns, Column{Key: column.Key, Name: column.Name})
			}
		}
		list = append(list, info)
	}
	writeJSON(w, http.StatusOK, list)
}

// Slot is a sandbox slot: free, or the sandbox.Info of its card.
type Slot struct {
	sandbox.Info
	Free  bool   `json:"free,omitempty"`
	Error string `json:"error,omitempty"`
}

// MarshalJSON writes a free slot as {slot, free}.
func (slot Slot) MarshalJSON() ([]byte, error) {
	if slot.Free {
		return json.Marshal(map[string]any{"slot": slot.Slot, "free": true})
	}
	return json.Marshal(struct {
		sandbox.Info
		Error string `json:"error,omitempty"`
	}{slot.Info, slot.Error})
}

// Card is a card of the pipeline.
type Card struct {
	Ref          string    `json:"ref"`
	Title        string    `json:"title"`
	URL          string    `json:"url"`
	Column       string    `json:"column"`
	LastMarker   string    `json:"lastMarker"`
	Rejections   int       `json:"rejections"`
	NeedsYou     *NeedsYou `json:"needsYou"`
	PullRequests []string  `json:"pullRequests"`
	// Repo is the key of the card's repository.
	Repo string `json:"repo"`
	// Error is set when the card's comments could not be read.
	Error string `json:"error,omitempty"`

	branch string
}

// NeedsYou is why a card in Needs You stopped.
type NeedsYou struct {
	Reason  string `json:"reason"`
	Excerpt string `json:"excerpt"`
	Waiting bool   `json:"waiting"`
	// Gate is the gate the card waits at, "" for a Needs You.
	Gate string `json:"gate,omitempty"`
	// Question is the whole comment that asks, without its marker; Since
	// is when it was posted, and URL where.
	Question string `json:"question"`
	Since    string `json:"since,omitempty"`
	URL      string `json:"url,omitempty"`
}

// State is everything the page shows of a factory.
type State struct {
	Factory     string     `json:"factory"`
	Sandboxes   []Slot     `json:"sandboxes"`
	Cards       []Card     `json:"cards"`
	Running     []runs.Run `json:"running"`
	Jobs        []Job      `json:"jobs"`
	BoardError  string     `json:"boardError"`
	BoardReadAt *time.Time `json:"boardReadAt"`
}

func (s *Server) state(w http.ResponseWriter, r *http.Request, f *Factory) {
	state := State{Factory: f.Name, Sandboxes: s.slots(f), Running: s.running(f), Jobs: []Job{}}
	for _, job := range s.Launcher.Jobs() {
		if job.Factory == f.Name {
			state.Jobs = append(state.Jobs, job)
		}
	}
	reading := s.readBoard(f, r.URL.Query().Get("refresh") == "1")
	state.BoardError = reading.err
	if !reading.readAt.IsZero() {
		state.BoardReadAt = &reading.readAt
	}

	// The pipeline's cards, then any other card that has a sandbox or a
	// live run, whatever its column.
	busy := map[string]bool{}
	for _, slot := range state.Sandboxes {
		if !slot.Free {
			busy[slot.Branch] = true
		}
	}
	for _, run := range state.Running {
		busy[run.Branch] = true
	}
	pipelineColumns := s.pipelineColumns(f.Config)
	state.Cards = []Card{}
	for _, card := range reading.cards {
		if slices.Contains(pipelineColumns, card.Column) || busy[card.branch] {
			state.Cards = append(state.Cards, card)
		}
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) slots(f *Factory) []Slot {
	if f.Config.Sandbox.Repo == "" {
		return []Slot{}
	}
	taken, err := f.Sandboxes.Slots()
	if err != nil {
		return []Slot{{Error: err.Error()}}
	}
	var slots []Slot
	for number := 1; number <= f.Config.Sandbox.Slots; number++ {
		slot, ok := taken[number]
		if !ok {
			slots = append(slots, Slot{Info: sandbox.Info{Slot: number}, Free: true})
			continue
		}
		card, err := f.Config.ParseCard(slot.Branch)
		if err != nil {
			slots = append(slots, Slot{Info: sandbox.Info{Slot: number, Branch: slot.Branch}, Error: err.Error()})
			continue
		}
		info, err := f.Sandboxes.Info(card)
		if err != nil {
			slots = append(slots, Slot{Info: sandbox.Info{Slot: number, Card: card.Ref(), Branch: slot.Branch}, Error: err.Error()})
			continue
		}
		slots = append(slots, Slot{Info: info})
	}
	if slots == nil {
		slots = []Slot{}
	}
	return slots
}

func (s *Server) running(f *Factory) []runs.Run {
	if f.Config.Sandbox.Dir == "" {
		return []runs.Run{}
	}
	live, _ := runs.List(RunsDir(f.Config))
	if live == nil {
		live = []runs.Run{}
	}
	return live
}

// RunsDir is where a factory's live runs are recorded.
func RunsDir(cfg *config.Config) string { return runs.Dir(cfg.Sandbox.Dir) }

// pipelineColumns are the names of the columns a card is in while the
// factory works on it or waits for the user.
func (s *Server) pipelineColumns(cfg *config.Config) []string {
	var keys []string
	for _, stage := range cfg.Pipeline.Stages {
		keys = append(keys, stage.Column)
	}
	keys = append(keys, cfg.Pipeline.NeedsYou.Column, cfg.Pipeline.Approved.Column)
	var names []string
	for _, key := range keys {
		if column := cfg.Column(key); column != nil && !slices.Contains(names, column.Name) {
			names = append(names, column.Name)
		}
	}
	return names
}

// readBoard returns the factory's cards, read again when the last reading is
// older than BoardCache or refresh is set. A failed reading keeps the last
// good cards and says why.
func (s *Server) readBoard(f *Factory, refresh bool) boardReading {
	s.mu.Lock()
	if s.boards == nil {
		s.boards = map[string]*boardReading{}
	}
	last := s.boards[f.Name]
	s.mu.Unlock()
	if last != nil && !refresh && !last.stale && s.now().Sub(last.readAt) < BoardCache {
		return *last
	}

	cards, err := s.readCards(f)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		failed := boardReading{err: err.Error()}
		if last != nil {
			failed.cards, failed.readAt = last.cards, last.readAt
		}
		return failed
	}
	reading := &boardReading{cards: cards, readAt: s.now()}
	s.boards[f.Name] = reading
	return *reading
}

// readCards reads the board's issues of the factory's repositories and the
// comments of those in the pipeline, four at a time.
func (s *Server) readCards(f *Factory) ([]Card, error) {
	items, err := f.Board.Cards()
	if err != nil {
		return nil, err
	}
	cfg := f.Config
	var cards []Card
	var issues []config.Card
	for _, item := range items {
		var repo *config.Repo
		for i := range cfg.Repos {
			if strings.EqualFold(cfg.Repos[i].GitHub, item.Repo) {
				repo = &cfg.Repos[i]
			}
		}
		if repo == nil {
			continue
		}
		issue := config.Card{Repo: repo, Number: item.Number}
		cards = append(cards, Card{Ref: issue.Ref(), Title: item.Title, URL: item.URL, Column: item.Column, Repo: repo.Key, PullRequests: []string{}, branch: issue.Branch()})
		issues = append(issues, issue)
		if reason := needsYouReason(cfg, item); reason != "" {
			cards[len(cards)-1].NeedsYou = &NeedsYou{Reason: reason}
		}
	}

	columns := s.pipelineColumns(cfg)
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	for i := range cards {
		if !slices.Contains(columns, cards[i].Column) {
			continue
		}
		wg.Add(1)
		go func(card *Card, issue config.Card) {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			comments, err := f.Board.Comments(issue)
			if err != nil {
				card.Error = err.Error()
				return
			}
			describe(cfg, card, comments)
		}(&cards[i], issues[i])
	}
	wg.Wait()
	return cards, nil
}

// needsYouReason is the key of the needs-you label the card carries.
func needsYouReason(cfg *config.Config, item board.Item) string {
	for _, reason := range slices.Sorted(maps.Keys(cfg.Pipeline.NeedsYou.Labels)) {
		if slices.Contains(item.Labels, cfg.Pipeline.NeedsYou.Labels[reason]) {
			return reason
		}
	}
	return ""
}

var pullRequestURL = regexp.MustCompile(`https://github\.com/[^\s/]+/[^\s/]+/pull/\d+`)

// describe fills what the comments tell about a card: its last marker, its
// rejections, why it is in Needs You and its pull requests.
func describe(cfg *config.Config, card *Card, comments []board.Comment) {
	// The entry only matters for a card without factory comments, which has
	// nothing to describe.
	decision, _ := pipeline.Decide(cfg, comments, cfg.Pipeline.Entry("", nil))
	card.Rejections = decision.Rejections
	var lastNeedsYou, lastApproved *board.Comment
	for i := range comments {
		switch comments[i].Stage {
		case board.UserStage:
			continue
		case config.PipelineMarker:
			continue
		case cfg.Pipeline.NeedsYou.Marker:
			lastNeedsYou = &comments[i]
		case cfg.Pipeline.Approved.Marker:
			lastApproved = &comments[i]
		default:
			// A gate's question waits for the user like Needs You.
			if name, ok := strings.CutPrefix(comments[i].Stage, "gate:"); ok && !strings.Contains(name, ":") {
				lastNeedsYou = &comments[i]
			}
		}
		card.LastMarker = comments[i].Stage
	}
	if column := cfg.Column(cfg.Pipeline.NeedsYou.Column); column != nil && card.Column == column.Name {
		if card.NeedsYou == nil {
			card.NeedsYou = &NeedsYou{}
		}
		card.NeedsYou.Waiting = decision.Waiting
		if lastNeedsYou != nil {
			card.NeedsYou.Excerpt = excerpt(lastNeedsYou.Body)
			card.NeedsYou.Question = strings.TrimSpace(lastNeedsYou.Body)
			card.NeedsYou.Since, card.NeedsYou.URL = lastNeedsYou.CreatedAt, lastNeedsYou.URL
		}
		if name, ok := strings.CutPrefix(card.LastMarker, "gate:"); ok && !strings.Contains(name, ":") {
			card.NeedsYou.Gate = name
			if card.NeedsYou.Reason == "" {
				card.NeedsYou.Reason = pipeline.ReasonApproval
			}
		}
	} else {
		card.NeedsYou = nil
	}
	if lastApproved != nil {
		card.PullRequests = pullRequestURL.FindAllString(lastApproved.Body, -1)
		if card.PullRequests == nil {
			card.PullRequests = []string{}
		}
	}
}

// excerpt is the first lines of a comment, without its heading.
func excerpt(body string) string {
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines = append(lines, line)
		if len(lines) == 3 {
			break
		}
	}
	text := strings.Join(lines, "\n")
	if runes := []rune(text); len(runes) > 400 {
		text = string(runes[:400]) + "…"
	}
	return text
}

func (s *Server) history(w http.ResponseWriter, r *http.Request, f *Factory) {
	card, err := f.Config.ParseCard(r.PathValue("card"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	history, err := ReadHistory(f.Config, card.Branch())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, history)
}

func (s *Server) job(w http.ResponseWriter, r *http.Request) {
	job, ok := s.Launcher.Job(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "no such action")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// action reads the card and the options of a POST, refusing a card that is
// already busy with an action of the dashboard or a live run.
func (s *Server) action(w http.ResponseWriter, r *http.Request, f *Factory) (config.Card, []string, bool, bool) {
	var body struct {
		Options []string `json:"options"`
		DryRun  bool     `json:"dryRun"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "the body must be JSON: "+err.Error())
			return config.Card{}, nil, false, false
		}
	}
	card, err := f.Config.ParseCard(r.PathValue("card"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return config.Card{}, nil, false, false
	}
	for _, option := range body.Options {
		if _, ok := f.Config.Sandbox.Options[option]; !ok {
			writeError(w, http.StatusBadRequest, "unknown option --"+option)
			return config.Card{}, nil, false, false
		}
	}
	if s.Launcher.Busy(f.Name, card.Ref()) {
		writeError(w, http.StatusConflict, card.Ref()+" already has an action running")
		return config.Card{}, nil, false, false
	}
	if _, alive := runs.Find(RunsDir(f.Config), card.Branch()); alive {
		writeError(w, http.StatusConflict, card.Ref()+" already has a factory run going")
		return config.Card{}, nil, false, false
	}
	return card, body.Options, body.DryRun, true
}

func (s *Server) up(w http.ResponseWriter, r *http.Request, f *Factory) {
	card, options, _, ok := s.action(w, r, f)
	if !ok {
		return
	}
	args := []string{"sandbox", "up", card.Ref()}
	for _, option := range options {
		args = append(args, "--"+option)
	}
	s.launch(w, f, card, "up", args)
}

func (s *Server) down(w http.ResponseWriter, r *http.Request, f *Factory) {
	card, _, _, ok := s.action(w, r, f)
	if !ok {
		return
	}
	dirty, err := f.Sandboxes.Dirty(card)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(dirty) > 0 {
		writeError(w, http.StatusConflict, fmt.Sprintf("%s has uncommitted changes; commit them or run factory sandbox down %s --force", dirty[0], card.Ref()))
		return
	}
	s.launch(w, f, card, "down", []string{"sandbox", "down", card.Ref()})
}

func (s *Server) run(w http.ResponseWriter, r *http.Request, f *Factory) {
	card, options, dryRun, ok := s.action(w, r, f)
	if !ok {
		return
	}
	args := []string{"run", card.Ref()}
	for _, option := range options {
		args = append(args, "--"+option)
	}
	action := "run"
	if dryRun {
		args = append(args, "--dry-run")
		action = "dry-run"
	}
	s.launch(w, f, card, action, args)
}

func (s *Server) launch(w http.ResponseWriter, f *Factory, card config.Card, action string, args []string) {
	job, err := s.Launcher.Launch(f.Config, card.Ref(), action, args)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"id": job.ID})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// Listen decides where the dashboard listens: the flag, the registry's
// dashboard.listen, or DefaultListen; a port alone keeps the host. Without
// a login (auth "none", the only one so far) it must be a loopback address.
func Listen(flagListen string, flagPort int, registryListen, auth string) (string, error) {
	listen := DefaultListen
	switch {
	case flagListen != "":
		listen = flagListen
	case registryListen != "":
		listen = registryListen
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("dashboard listen %q: %w", listen, err)
	}
	if flagPort != 0 {
		if flagPort < 1 || flagPort > 65535 {
			return "", fmt.Errorf("--port %d is not a port", flagPort)
		}
		port = fmt.Sprint(flagPort)
	}
	if auth != "" && auth != "none" {
		return "", fmt.Errorf("dashboard auth %q is not supported yet; use none", auth)
	}
	if !loopback(host) {
		return "", fmt.Errorf("the dashboard has no login, so it only listens on this machine (127.0.0.1, localhost or ::1), not %q", host)
	}
	return net.JoinHostPort(host, port), nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ErrNoFactories is returned when there is nothing to show.
var ErrNoFactories = errors.New("no factory to show: register one with factory factories add <dir>, or run the dashboard inside a repository with .factory/")
