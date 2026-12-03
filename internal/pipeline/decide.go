// Package pipeline drives a card through the stages of factory.yaml: it
// reads where the card stopped from the marked comments, runs each stage's
// agent, follows its RESULT and ends in a pull request or in Needs You.
package pipeline

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
)

// Decision is where a card resumes.
type Decision struct {
	// Next is a stage name, config.TargetApproved or needs-you:<reason>.
	Next string
	// Rejections since the card last left Needs You.
	Rejections int
	// Passes counts each marker since the card last left Needs You, for the
	// limits of the pipeline's ways.
	Passes map[string]int
	// Waiting is set when the card is in Needs You, or at a gate, and the
	// user has not answered yet.
	Waiting bool
	// Done is set when the card was already approved.
	Done bool
	// Pipeline is the hash the card's last pipeline comment recorded, ""
	// when it has none.
	Pipeline string
	// Why explains the decision for people.
	Why string
}

// ErrNoEntry is returned for a new card that no start rule takes.
var ErrNoEntry = errors.New("no start rule of the pipeline takes this card")

// Decide reads the marked comments and returns where the card resumes. The
// comments are the only state: nothing is kept outside GitHub. entry is the
// stage a new card enters (Pipeline.Entry), "" when no start rule takes it.
func Decide(cfg *config.Config, comments []board.Comment, entry string) (Decision, error) {
	if len(cfg.Pipeline.Stages) == 0 {
		return Decision{}, fmt.Errorf("the pipeline has no stages")
	}
	needsYou := cfg.Pipeline.NeedsYou.Marker
	decision := Decision{Passes: map[string]int{}}

	last, lastNeedsYou := -1, -1
	for i, comment := range comments {
		switch comment.Stage {
		case board.UserStage:
			continue
		case config.PipelineMarker:
			decision.Pipeline = pipelineHash(comment.Body)
			continue
		case needsYou:
			lastNeedsYou = i
		}
		last = i
	}
	for _, comment := range comments[lastNeedsYou+1:] {
		if comment.Stage == board.UserStage || comment.Stage == config.PipelineMarker {
			continue
		}
		decision.Passes[comment.Stage]++
		if strings.HasSuffix(comment.Stage, ":rejected") {
			decision.Rejections++
		}
	}

	begin := func(why string) (Decision, error) {
		if entry == "" {
			return Decision{}, ErrNoEntry
		}
		decision.Next, decision.Why = entry, why
		return decision, nil
	}
	if last == -1 {
		return begin("no factory comment yet")
	}
	marker := comments[last].Stage
	answered := func() bool {
		for _, comment := range comments[last+1:] {
			if comment.Stage == board.UserStage {
				return true
			}
		}
		return false
	}

	switch {
	case marker == cfg.Pipeline.Approved.Marker:
		decision.Done = true
		decision.Why = "already approved"
		return decision, nil
	case marker == needsYou:
		if !answered() {
			decision.Waiting = true
			decision.Why = "waiting for your answer on the issue"
			return decision, nil
		}
		// Resume after the last stage that finished before Needs You.
		previous := previousMarker(comments, last, needsYou)
		if previous == "" {
			return begin("you answered; no stage had finished")
		}
		marker = previous
		decision.Why = fmt.Sprintf("you answered; resuming after %s", previous)
	case strings.HasPrefix(marker, "gate:"):
		return decideGate(cfg, comments, last, decision)
	case marker == config.PRChangesMarker:
		decision.Next = cfg.Publish.Changes
		decision.Why = "changes asked on the pull request"
		return decision, nil
	default:
		decision.Why = fmt.Sprintf("last stage comment is %s", marker)
	}

	if target, ok := nextOf(cfg, marker); ok {
		decision.Next = target
		return decision, nil
	}
	return Decision{}, fmt.Errorf("no stage leads anywhere from the marker %q; pass --from <stage>", marker)
}

// decideGate reads a gate: its question waits for /aprovar or /mudar in a
// user comment after it; an answer marker (gate:<name>:approved or
// :changes) is the same answer given elsewhere, such as the dashboard.
func decideGate(cfg *config.Config, comments []board.Comment, last int, decision Decision) (Decision, error) {
	marker := comments[last].Stage
	name, answer, _ := strings.Cut(strings.TrimPrefix(marker, "gate:"), ":")
	stage, gate, ok := cfg.Pipeline.Gate(name)
	if !ok {
		return Decision{}, fmt.Errorf("the card waits at gate %q, which the pipeline no longer has; pass --from <stage>", name)
	}
	question := last
	if answer == "" {
		for _, comment := range comments[last+1:] {
			if comment.Stage != board.UserStage {
				continue
			}
			switch command(comment.Body) {
			case "/aprovar":
				answer = "approved"
			case "/mudar":
				answer = "changes"
			}
		}
	} else {
		for question = last - 1; question >= 0 && comments[question].Stage != config.GateMarker(name); question-- {
		}
	}

	switch answer {
	case "approved":
		target := gate.Approved
		if target == "" {
			previous := previousMarker(comments, question, "")
			target = stage.Next[previous].To
			if target == "" {
				return Decision{}, fmt.Errorf("gate %s was approved, but no result of %s before it says where to go; pass --from <stage>", name, stage.Name)
			}
		}
		decision.Next = target
		decision.Why = fmt.Sprintf("gate %s approved", name)
	case "changes":
		decision.Next = stage.Name
		if gate.Changes != "" {
			decision.Next = gate.Changes
		}
		decision.Why = fmt.Sprintf("gate %s: changes asked", name)
	default:
		decision.Waiting = true
		decision.Why = fmt.Sprintf("waiting at gate %s: answer /aprovar or /mudar <what> on the issue", name)
	}
	return decision, nil
}

// previousMarker is the marker of the last factory comment before index,
// leaving out the pipeline comment and the skip marker.
func previousMarker(comments []board.Comment, index int, skip string) string {
	for i := index - 1; i >= 0; i-- {
		if stage := comments[i].Stage; stage != board.UserStage && stage != config.PipelineMarker && stage != skip {
			return stage
		}
	}
	return ""
}

// nextOf finds where a stage's marker sends the card.
func nextOf(cfg *config.Config, marker string) (string, bool) {
	for _, stage := range cfg.Pipeline.Stages {
		if target, ok := stage.Next[marker]; ok {
			return target.To, true
		}
	}
	return "", false
}

// command is the slash command a comment starts with, lowercased.
func command(body string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(body), "\n")
	word, _, _ := strings.Cut(strings.TrimSpace(first), " ")
	return strings.ToLower(strings.TrimRight(word, ",.;:!"))
}

var hashLine = regexp.MustCompile(`<!-- pipeline:([0-9a-f]+) -->`)

// pipelineHash reads the hash a pipeline comment records.
func pipelineHash(body string) string {
	if match := hashLine.FindStringSubmatch(body); match != nil {
		return match[1]
	}
	return ""
}

// PipelineComment is the body of the comment that records the pipeline a
// card's run follows.
func PipelineComment(cfg *config.Config) string {
	var stages []string
	for _, stage := range cfg.Pipeline.Stages {
		stages = append(stages, stage.Name)
	}
	return fmt.Sprintf("## Esteira\n\nEste card segue a esteira `%s`: %s. Se ela mudar no meio do caminho, `factory run` para e pede `--accept-new-pipeline`.\n\n<!-- pipeline:%s -->\n",
		cfg.Pipeline.Hash(), strings.Join(stages, " → "), cfg.Pipeline.Hash())
}

var resultLine = regexp.MustCompile(`(?m)^\s*RESULT:\s*(.+?)\s*$`)

// ParseResult returns the last RESULT line of an agent's final message.
func ParseResult(text string) (string, bool) {
	matches := resultLine.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return "", false
	}
	return strings.Trim(matches[len(matches)-1][1], "`"), true
}

// Marker is the comment marker a RESULT leaves (its first word).
func Marker(result string) string {
	marker, _, _ := strings.Cut(result, " ")
	return marker
}
