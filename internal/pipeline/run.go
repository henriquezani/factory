package pipeline

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/sandbox"
	"github.com/henriquezani/factory/internal/skills"
)

// Board is what the pipeline needs of the GitHub board.
type Board interface {
	Issue(config.Card) (board.Issue, error)
	Move(config.Card, string) (string, string, error)
	Comment(config.Card, string, string) (string, error)
	Comments(config.Card) ([]board.Comment, error)
	Label(config.Card, bool, string) error
	Labels(config.Card) ([]string, error)
}

// Sandbox is what the pipeline needs of the sandboxes.
type Sandbox interface {
	// Prepare checks out the card's worktrees without a slot; Up brings the
	// whole sandbox up (or starts it).
	Prepare(config.Card, []string) error
	Up(config.Card, []string) error
	Down(config.Card, bool) error
	Worktrees(config.Card) (map[string]string, error)
	Checks(config.Card) ([]sandbox.CheckResult, error)
}

// AgentRun is one agent session for a stage.
type AgentRun struct {
	Card      config.Card
	Stage     config.Stage
	Prompt    string
	Worktree  string
	Worktrees map[string]string
	// Checks are the results of the card's checks (sandbox.checks and
	// repos[].checks) the factory ran for the stage, already in the prompt.
	Checks []sandbox.CheckResult
	// Skills are the skills the stage's agent gets.
	Skills []skills.Skill
}

// Executor runs the agent session of a stage. The Runner decides which stage
// runs; the executor only runs it, so where a session runs (this machine
// today, a remote worker later) does not touch the pipeline.
type Executor interface {
	Run(AgentRun) (AgentResult, error)
}

// ExecutorFunc lets a function be an Executor.
type ExecutorFunc func(AgentRun) (AgentResult, error)

// Run calls the function.
func (f ExecutorFunc) Run(run AgentRun) (AgentResult, error) { return f(run) }

// AgentResult is what the session returned.
type AgentResult struct {
	Text    string
	Cost    float64
	Elapsed time.Duration
	Log     string
}

// Runner drives cards through the pipeline.
type Runner struct {
	Config  *config.Config
	Board   Board
	Sandbox Sandbox
	// Executor runs a stage's agent and returns its final message.
	Executor Executor
	// Publisher pushes the card's worktrees, opens their pull requests and
	// reads them back.
	Publisher Publisher
	// Notify tells the user that a card needs them.
	Notify func(title, message string)
	// Skills, when set, returns the skills an agent gets.
	Skills func(agent string) ([]skills.Skill, error)
	// Track, when set, hears each stage the run enters and, with a nil
	// stage, that the run ended (approved, Needs You or an error). A dry run
	// does not call it.
	Track func(card config.Card, stage *config.Stage)
	Out   io.Writer
	// Settle is how long to wait before checking that the board's own
	// workflows did not move an approved card.
	Settle time.Duration
	Sleep  func(time.Duration)
}

// Options of one run.
type Options struct {
	// SandboxOptions are passed to sandbox up (agent → --agent).
	SandboxOptions []string
	// From forces the stage to start from.
	From string
	// DryRun only prints the decision and the next agent's prompt.
	DryRun bool
	// AcceptNewPipeline goes on with the current pipeline when the card
	// started with another one.
	AcceptNewPipeline bool
}

func (r *Runner) printf(format string, args ...any) { fmt.Fprintf(r.Out, format, args...) }

// Run takes the card as far as it can go: to Approved, to Needs You, or to
// the sandbox's removal when its issue is closed.
func (r *Runner) Run(card config.Card, opts Options) error {
	issue, err := r.Board.Issue(card)
	if err != nil {
		return err
	}
	r.printf("%s · %s\n  column: %s\n", card.Issue(), issue.Title, orNone(issue.Column))

	if issue.State == "CLOSED" {
		return r.finish(card, issue, opts.DryRun, "closed")
	}

	comments, err := r.Board.Comments(card)
	if err != nil {
		return err
	}
	labels, err := r.Board.Labels(card)
	if err != nil {
		return err
	}
	entry := r.Config.Pipeline.Entry(card.Repo.Key, labels)
	decision, err := r.decide(comments, opts.From, entry)
	if errors.Is(err, ErrNoEntry) {
		message := fmt.Sprintf("Nenhuma regra de entrada da esteira (`pipeline.start`) aceita este card, com os rótulos %s. Ponha o rótulo que leva à etapa certa e rode `factory run %s` de novo, ou rode `factory run %s --from <etapa>`.", orNone(strings.Join(labels, ", ")), card.Ref(), card.Ref())
		if opts.DryRun {
			r.printf("  %s\n", ErrNoEntry)
			return nil
		}
		return r.needsYou(card, issue, "decisão", message)
	}
	if err != nil {
		return err
	}
	r.printf("  %s\n", decision.Why)
	switch {
	case decision.Done:
		resumed, err := r.afterApproval(card, issue, comments, opts.DryRun)
		if err != nil || !resumed {
			return err
		}
		if comments, err = r.Board.Comments(card); err != nil {
			return err
		}
		if decision, err = r.decide(comments, "", entry); err != nil {
			return err
		}
		r.printf("  %s; next: %s\n", decision.Why, decision.Next)
	case decision.Waiting:
		r.printf("  answer on %s and run factory run %s again\n", issue.URL, card.Ref())
		return nil
	}
	r.printf("  next: %s (rejections since Needs You: %d)\n", decision.Next, decision.Rejections)

	current := r.Config.Pipeline.Hash()
	if decision.Pipeline != "" && decision.Pipeline != current && !opts.AcceptNewPipeline {
		changed := fmt.Errorf("the pipeline changed since %s started (%s, now %s): check it with factory pipeline show, then run factory run %s --accept-new-pipeline to go on with the current one", card.Ref(), decision.Pipeline, current, card.Ref())
		if opts.DryRun {
			r.printf("  warning: %v\n", changed)
		} else {
			return changed
		}
	}

	if opts.DryRun {
		return r.dryRun(card, issue, decision)
	}
	if r.Track != nil {
		defer r.Track(card, nil)
	}

	if err := r.clearNeedsYouLabels(card); err != nil {
		return err
	}
	if !slices.Contains(labels, r.Config.FactoryLabel()) {
		if err := r.Board.Label(card, true, r.Config.FactoryLabel()); err != nil {
			return err
		}
	}
	if decision.Pipeline != current {
		if _, err := r.Board.Comment(card, config.PipelineMarker, PipelineComment(r.Config)); err != nil {
			return err
		}
	}
	// Each stage gets the sandbox it needs: a worktree-only stage does not
	// start the project's services; the first full stage of the run brings
	// them up (or starts them again).
	full := false
	prepare := func(stage *config.Stage) error {
		if stage.Needs() == config.SandboxWorktree {
			return r.Sandbox.Prepare(card, opts.SandboxOptions)
		}
		if full {
			return nil
		}
		full = true
		return r.Sandbox.Up(card, opts.SandboxOptions)
	}

	next, passes := decision.Next, maps.Clone(decision.Passes)
	if passes == nil {
		passes = map[string]int{}
	}
	for {
		if next == config.TargetApproved {
			return r.approve(card, issue)
		}
		if reason, ok := strings.CutPrefix(next, config.TargetNeedsYou); ok {
			return r.needsYou(card, issue, reason, needsYouMessage(reason))
		}
		stage := r.Config.Stage(next)
		if _, _, err := r.Board.Move(card, stage.Column); err != nil {
			return err
		}
		r.printf("→ %s: %s in %s\n", stage.Name, stage.Agent, r.Config.Column(stage.Column).Name)
		if r.Track != nil {
			r.Track(card, stage)
		}
		if err := prepare(stage); err != nil {
			return r.needsYou(card, issue, "erro", "O sandbox não subiu.\n\n```\n"+trim(err.Error())+"\n```")
		}
		worktrees, err := r.Sandbox.Worktrees(card)
		if err != nil {
			return err
		}
		var checks []sandbox.CheckResult
		if stage.RunsChecks() {
			if checks, err = r.Sandbox.Checks(card); err != nil {
				return r.needsYou(card, issue, "erro", "As verificações do sandbox não rodaram.\n\n```\n"+trim(err.Error())+"\n```")
			}
			r.printf("  checks: %s\n", summary(checks))
		}
		available, err := r.skillsFor(stage.Agent)
		if err != nil {
			return r.needsYou(card, issue, "erro", fmt.Sprintf("As skills do agente %s não carregaram.\n\n```\n%s\n```", stage.Agent, trim(err.Error())))
		}
		result, err := r.Executor.Run(AgentRun{
			Card: card, Stage: *stage, Worktree: worktrees[card.Repo.Key], Worktrees: worktrees, Checks: checks, Skills: available,
			Prompt: Prompt(r.Config, card, issue, *stage, worktrees, checks, available),
		})
		if err != nil {
			return r.needsYou(card, issue, "erro", fmt.Sprintf("O agente %s falhou na etapa %s.\n\n```\n%s\n```\n\nLog: `%s`", stage.Agent, stage.Name, trim(err.Error()), result.Log))
		}
		outcome, found := ParseResult(result.Text)
		r.printf("← %s (%s, US$ %.2f)\n", orNone(outcome), result.Elapsed.Round(time.Second), result.Cost)
		if !found {
			return r.needsYou(card, issue, "erro", fmt.Sprintf("O agente %s terminou a etapa %s sem a linha RESULT.\n\nÚltima mensagem:\n\n> %s\n\nLog: `%s`", stage.Agent, stage.Name, strings.ReplaceAll(trim(result.Text), "\n", "\n> "), result.Log))
		}

		if reason, ok := strings.CutPrefix(outcome, "needs-you"); ok {
			reason = strings.TrimSpace(reason)
			if r.Config.Pipeline.NeedsYou.Labels[reason] == "" {
				reason = "decisão"
			}
			message := ""
			if !r.lastMarkerIs(card, r.Config.Pipeline.NeedsYou.Marker) {
				message = fmt.Sprintf("O agente %s parou na etapa %s sem explicar o motivo.\n\n> %s", stage.Agent, stage.Name, strings.ReplaceAll(trim(result.Text), "\n", "\n> "))
			}
			return r.needsYou(card, issue, reason, message)
		}

		target, ok := stage.Next[outcome]
		if !ok {
			return r.needsYou(card, issue, "erro", fmt.Sprintf("O agente %s devolveu `RESULT: %s`, que a etapa %s não conhece (espera %s).", stage.Agent, outcome, stage.Name, strings.Join(slices.Sorted(maps.Keys(stage.Next)), ", ")))
		}
		if !r.lastMarkerIs(card, Marker(outcome)) {
			return r.needsYou(card, issue, "erro", fmt.Sprintf("O agente %s devolveu `RESULT: %s` mas não publicou o comentário `%s` na issue.", stage.Agent, outcome, Marker(outcome)))
		}
		passes[Marker(outcome)]++
		if limit := r.Config.Pipeline.Limit(stage, outcome); limit > 0 && passes[Marker(outcome)] >= limit {
			message := fmt.Sprintf("O card passou %d vezes por `%s` desde a última vez em Needs You, o limite desse caminho. Leia os comentários acima e diga como seguir.", passes[Marker(outcome)], outcome)
			if strings.HasSuffix(Marker(outcome), ":rejected") {
				message = fmt.Sprintf("O card foi rejeitado %d vezes em %s. Leia as rejeições acima e diga como seguir.", passes[Marker(outcome)], stage.Name)
			}
			return r.needsYou(card, issue, "erro", message)
		}
		if stage.PostsOnPR() {
			r.postOnPR(card, stage, Marker(outcome))
		}
		if r.Config.Publish.Open == stage.Name && !strings.HasPrefix(target.To, config.TargetNeedsYou) {
			urls, err := r.Publisher.Publish(card, issue, worktrees, r.comments(card), true)
			if err != nil {
				return r.needsYou(card, issue, "erro", "Não consegui abrir o pull request em rascunho.\n\n```\n"+trim(err.Error())+"\n```")
			}
			r.printf("  draft pull requests: %s\n", orNone(strings.Join(urls, " ")))
		}
		if len(stage.Gates) > 0 && !strings.HasPrefix(target.To, config.TargetNeedsYou) {
			return r.askGate(card, issue, stage, target.To)
		}
		next = target.To
	}
}

func (r *Runner) decide(comments []board.Comment, from, entry string) (Decision, error) {
	if from == "" {
		return Decide(r.Config, comments, entry)
	}
	if r.Config.Stage(from) == nil && from != config.TargetApproved {
		return Decision{}, fmt.Errorf("unknown stage %q", from)
	}
	decision, err := Decide(r.Config, comments, entry)
	if err != nil {
		decision = Decision{}
	}
	return Decision{Next: from, Rejections: decision.Rejections, Passes: decision.Passes, Pipeline: decision.Pipeline, Why: "starting from " + from + " (--from)"}, nil
}

// askGate posts the stage's gate question and parks the card in Needs You
// until the user answers /aprovar or /mudar on the issue.
func (r *Runner) askGate(card config.Card, issue board.Issue, stage *config.Stage, target string) error {
	name := slices.Sorted(maps.Keys(stage.Gates))[0]
	gate := stage.Gates[name]
	approved, changes := gate.Approved, gate.Changes
	if approved == "" {
		approved = target
	}
	if changes == "" {
		changes = stage.Name
	}
	body := fmt.Sprintf("## Aprovação: %s\n\n%s\n\nResponda aqui com `/aprovar` para seguir para **%s**, ou com `/mudar <o que mudar>` para voltar para **%s**. Depois rode `factory run %s`.",
		name, strings.TrimSpace(gate.Ask), approved, changes, card.Ref())
	if _, err := r.Board.Comment(card, config.GateMarker(name), body); err != nil {
		return err
	}
	if _, _, err := r.Board.Move(card, r.Config.Pipeline.NeedsYou.Column); err != nil {
		return err
	}
	if label := r.Config.Pipeline.NeedsYou.Labels[ReasonApproval]; label != "" {
		if err := r.Board.Label(card, true, label); err != nil {
			return err
		}
	}
	r.printf("■ %s waits at gate %s: answer /aprovar or /mudar on %s\n", card.Ref(), name, issue.URL)
	if r.Notify != nil {
		r.Notify(fmt.Sprintf("%s precisa de você (%s)", card.Ref(), ReasonApproval), issue.Title)
	}
	return nil
}

// comments reads the card's comments, none when they cannot be read: for a
// pull request's body, which can do without them.
func (r *Runner) comments(card config.Card) []board.Comment {
	comments, _ := r.Board.Comments(card)
	return comments
}

// postOnPR copies the stage's latest comment with the marker to the card's
// open pull requests. A failure only warns: the comment on the card is the
// stage's record.
func (r *Runner) postOnPR(card config.Card, stage *config.Stage, marker string) {
	comments := r.comments(card)
	body := ""
	for _, comment := range comments {
		if comment.Stage == marker {
			body = comment.Body
		}
	}
	if body == "" {
		return
	}
	posted, err := r.Publisher.Review(card, fmt.Sprintf("**Fábrica, etapa %s** (`%s`):\n\n%s", stage.Name, marker, body))
	switch {
	case err != nil:
		r.printf("  warning: the %s comment did not go to the pull request: %v\n", stage.Name, err)
	case posted > 0:
		r.printf("  %s comment posted on %d pull request(s)\n", stage.Name, posted)
	}
}

// afterApproval handles a card already approved. When every pull request is
// merged, the card goes to Done and its sandbox down. When a pull request
// got a request for changes after the approval, it is brought to the card
// as a pr-changes comment and the run goes on (true).
func (r *Runner) afterApproval(card config.Card, issue board.Issue, comments []board.Comment, dryRun bool) (bool, error) {
	prs, err := r.Publisher.PullRequests(card)
	if err != nil {
		return false, err
	}
	if len(prs) > 0 && !slices.ContainsFunc(prs, func(pr PullRequest) bool { return pr.State != "MERGED" }) {
		return false, r.finish(card, issue, dryRun, "merged")
	}
	approvedAt := ""
	for _, comment := range comments {
		if comment.Stage == r.Config.Pipeline.Approved.Marker {
			approvedAt = comment.CreatedAt
		}
	}
	asked := ChangesAsked(prs, approvedAt)
	if len(asked) == 0 {
		r.printf("  already approved: merge its pull request, then run factory run %s again to move it to Done and remove the sandbox\n", card.Ref())
		return false, nil
	}
	if dryRun {
		r.printf("  changes asked on the pull request: would bring them to the card and go back to %s\n", r.Config.Publish.Changes)
		return false, nil
	}
	var b strings.Builder
	b.WriteString("## Mudanças pedidas no pull request\n\nO card volta para a etapa **" + r.Config.Publish.Changes + "** com o que foi pedido:\n")
	for _, feedback := range asked {
		fmt.Fprintf(&b, "\n### %s, %s (%s)\n\n%s\n", feedback.Author, feedback.At, feedback.URL, strings.TrimSpace(feedback.Body))
	}
	if _, err := r.Board.Comment(card, config.PRChangesMarker, b.String()); err != nil {
		return false, err
	}
	r.printf("  changes asked on the pull request: back to %s\n", r.Config.Publish.Changes)
	return true, nil
}

// finish ends a card that is closed or whose pull requests are merged: it
// goes to Done and its sandbox goes down. A sandbox with uncommitted work
// stays.
func (r *Runner) finish(card config.Card, issue board.Issue, dryRun bool, why string) error {
	done := ""
	if column := r.Config.Column(r.Config.Pipeline.Done.Column); column != nil && issue.Column != column.Name {
		done = column.Name
	}
	if dryRun {
		if done != "" {
			r.printf("  %s: would move it to %s and remove its sandbox\n", why, done)
		} else {
			r.printf("  %s: would remove its sandbox\n", why)
		}
		return nil
	}
	if done != "" {
		if _, _, err := r.Board.Move(card, done); err != nil {
			return err
		}
		r.printf("  %s: moved to %s\n", why, done)
	}
	r.printf("  %s: removing its sandbox\n", why)
	if err := r.Sandbox.Down(card, false); err != nil && !strings.Contains(err.Error(), "has no sandbox") {
		r.printf("  kept the sandbox: %v\n", err)
	}
	return nil
}

// ReasonApproval is the needs-you reason of a card waiting at a gate; its
// label is pipeline.needsYou.labels.aprovação.
const ReasonApproval = "aprovação"

// skillsFor returns the skills of the agent, none without Skills.
func (r *Runner) skillsFor(agent string) ([]skills.Skill, error) {
	if r.Skills == nil {
		return nil, nil
	}
	return r.Skills(agent)
}

func (r *Runner) dryRun(card config.Card, issue board.Issue, decision Decision) error {
	stage := r.Config.Stage(decision.Next)
	if stage == nil {
		r.printf("  would %s\n", decision.Next)
		return nil
	}
	worktrees := map[string]string{card.Repo.Key: "<sandbox worktree>"}
	if sandbox, ok := r.Sandbox.(interface {
		Worktree(config.Card) string
	}); ok {
		worktrees[card.Repo.Key] = sandbox.Worktree(card)
	}
	available, err := r.skillsFor(stage.Agent)
	if err != nil {
		return err
	}
	session := r.Config.Claude.Plugin + ":" + stage.Agent
	prompt := Prompt(r.Config, card, issue, *stage, worktrees, nil, available)
	if r.Config.Executor.Provider == config.ProviderCodex {
		session = stage.Agent + " with codex exec"
		if prompt, err = codexPrompt(r.Config, stage.Agent, prompt, available); err != nil {
			return err
		}
	}
	r.printf("  would move the card to %s and run %s with this prompt:\n\n%s\n", r.Config.Column(stage.Column).Name, session, prompt)
	return nil
}

func (r *Runner) lastMarkerIs(card config.Card, marker string) bool {
	comments, err := r.Board.Comments(card)
	if err != nil {
		return false
	}
	for i := len(comments) - 1; i >= 0; i-- {
		if comments[i].Stage != board.UserStage && comments[i].Stage != config.PipelineMarker {
			return comments[i].Stage == marker
		}
	}
	return false
}

func (r *Runner) clearNeedsYouLabels(card config.Card) error {
	labels, err := r.Board.Labels(card)
	if err != nil {
		return err
	}
	for _, label := range r.Config.Pipeline.NeedsYou.Labels {
		if slices.Contains(labels, label) {
			if err := r.Board.Label(card, false, label); err != nil {
				return err
			}
		}
	}
	return nil
}

func needsYouMessage(reason string) string {
	if reason == "teste" {
		return "Os testes passaram e falta o teste manual (hardware real ou conferência à mão) descrito no comentário dos testes. Responda aqui com o resultado e rode `factory run` de novo: se passou, a fábrica abre o PR; se falhou, diga o que aconteceu e rode `factory run <card> --from implementation`."
	}
	return ""
}

// ReasonTag is the line a needs-you comment of the factory ends with, so its
// reason outlives the label: the dashboard's metrics read it.
func ReasonTag(reason string) string { return "<!-- reason:" + reason + " -->" }

var reasonTag = regexp.MustCompile(`<!-- reason:([^ ]+) -->`)

// CommentReason is the reason a needs-you comment records, "" when it has
// none (the agent posted it, or it is older than ReasonTag).
func CommentReason(body string) string {
	if match := reasonTag.FindStringSubmatch(body); match != nil {
		return match[1]
	}
	return ""
}

// needsYou parks the card for the user. With a message, the factory posts
// the needs-you comment itself; without one, the agent already did.
func (r *Runner) needsYou(card config.Card, issue board.Issue, reason, message string) error {
	if message != "" {
		if _, err := r.Board.Comment(card, r.Config.Pipeline.NeedsYou.Marker, "## Precisa de você\n\n"+message+"\n\n"+ReasonTag(reason)); err != nil {
			return err
		}
	}
	if _, _, err := r.Board.Move(card, r.Config.Pipeline.NeedsYou.Column); err != nil {
		return err
	}
	if label := r.Config.Pipeline.NeedsYou.Labels[reason]; label != "" {
		if err := r.Board.Label(card, true, label); err != nil {
			return err
		}
	}
	if reason == "erro" && r.Config.Sandbox.KeepOnFailure != nil && !*r.Config.Sandbox.KeepOnFailure {
		// keepOnFailure: false takes the sandbox down; one with uncommitted
		// work stays, so nothing is lost.
		if err := r.Sandbox.Down(card, false); err != nil && !strings.Contains(err.Error(), "has no sandbox") {
			r.printf("  kept the sandbox: %v\n", err)
		} else if err == nil {
			r.printf("  took the sandbox down (keepOnFailure: false)\n")
		}
	}
	r.printf("■ %s needs you (%s): %s\n", card.Ref(), reason, issue.URL)
	if r.Notify != nil {
		r.Notify(fmt.Sprintf("%s precisa de você (%s)", card.Ref(), reason), issue.Title)
	}
	return nil
}

func (r *Runner) approve(card config.Card, issue board.Issue) error {
	comments, err := r.Board.Comments(card)
	if err != nil {
		return err
	}
	worktrees, err := r.Sandbox.Worktrees(card)
	if err != nil {
		return err
	}
	urls, err := r.Publisher.Publish(card, issue, worktrees, comments, false)
	if err != nil {
		return r.needsYou(card, issue, "erro", "Não consegui abrir o pull request.\n\n```\n"+trim(err.Error())+"\n```")
	}
	if len(urls) == 0 {
		return r.needsYou(card, issue, "erro", "A esteira aprovou o card, mas nenhuma branch tem commits além da base: não há o que abrir como pull request.")
	}
	body := "## Aprovado\n\nPull request pronto para o merge:\n"
	for _, url := range urls {
		body += "\n- " + url
	}
	if _, err := r.Board.Comment(card, r.Config.Pipeline.Approved.Marker, body); err != nil {
		return err
	}
	approved := r.Config.Column(r.Config.Pipeline.Approved.Column).Name
	if _, _, err := r.Board.Move(card, approved); err != nil {
		return err
	}
	// The board's "pull request linked" workflow may move the card back
	// right after the pull request opens: check and move it again.
	if r.Sleep != nil && r.Settle > 0 {
		r.Sleep(r.Settle)
		if current, err := r.Board.Issue(card); err == nil && current.Column != approved {
			if _, _, err := r.Board.Move(card, approved); err != nil {
				return err
			}
		}
	}
	r.printf("✓ %s approved: %s\n", card.Ref(), strings.Join(urls, " "))
	if r.Notify != nil {
		r.Notify(card.Ref()+" aprovado", issue.Title)
	}
	return nil
}

// summary is one line about the checks: each name with ✓ or ✗.
func summary(checks []sandbox.CheckResult) string {
	if len(checks) == 0 {
		return "none declared"
	}
	var parts []string
	for _, check := range checks {
		mark := "✓"
		if !check.Passed {
			mark = "✗"
		}
		parts = append(parts, check.Name+" "+mark)
	}
	return strings.Join(parts, ", ")
}

func orNone(text string) string {
	if text == "" {
		return "(none)"
	}
	return text
}

func trim(text string) string {
	text = strings.TrimSpace(text)
	if len(text) > 3000 {
		return "…" + text[len(text)-3000:]
	}
	return text
}
