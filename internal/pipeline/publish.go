package pipeline

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
)

// PullRequest is one of a card's pull requests.
type PullRequest struct {
	Repo   string
	Number int
	URL    string
	// State is OPEN, MERGED or CLOSED.
	State string
	Draft bool
	// Feedback are its reviews and comments, oldest first.
	Feedback []Feedback
}

// Feedback is a review or a comment on a pull request.
type Feedback struct {
	Author string
	Body   string
	// State is a review's (APPROVED, CHANGES_REQUESTED, COMMENTED), empty
	// for a comment.
	State string
	At    string
	URL   string
}

// Publisher is what the pipeline needs of the code host.
type Publisher interface {
	// Publish pushes the card's worktrees and opens their pull requests,
	// as drafts when draft is set; a later Publish without draft marks
	// them ready. It returns their URLs.
	Publish(card config.Card, issue board.Issue, worktrees map[string]string, comments []board.Comment, draft bool) ([]string, error)
	// PullRequests reads the card's pull requests, open or not.
	PullRequests(card config.Card) ([]PullRequest, error)
	// Review posts the body as a review comment on the card's open pull
	// requests and says on how many.
	Review(card config.Card, body string) (int, error)
}

// ReviewMarker starts every review the factory posts on a pull request, so
// it is not read back as the user's.
const ReviewMarker = "<!-- factory:review -->"

// GitHub publishes with git and gh.
type GitHub struct {
	Config *config.Config
}

// Publish pushes every worktree of the card that has commits ahead of its
// base and opens (or reuses) a pull request for it.
func (g *GitHub) Publish(card config.Card, issue board.Issue, worktrees map[string]string, comments []board.Comment, draft bool) ([]string, error) {
	cfg := g.Config
	var urls []string
	for _, key := range slices.Sorted(maps.Keys(worktrees)) {
		repo := cfg.Repo(key)
		dir := worktrees[key]
		branch := card.Branch()
		if _, err := run(dir, "git", "fetch", "--quiet", "origin", repo.Base); err != nil {
			return urls, err
		}
		ahead, err := run(dir, "git", "rev-list", "--count", "origin/"+repo.Base+"..HEAD")
		if err != nil {
			return urls, err
		}
		if strings.TrimSpace(ahead) == "0" {
			continue
		}
		if _, err := run(dir, "git", "push", "--quiet", "-u", "origin", "HEAD:refs/heads/"+branch); err != nil {
			return urls, err
		}
		existing, err := board.GH("", "pr", "list", "--repo", repo.GitHub, "--head", branch, "--state", "open", "--json", "url,isDraft", "--jq", ".[0] | [.url, .isDraft] | @tsv")
		if err != nil {
			return urls, err
		}
		url, wasDraft, _ := strings.Cut(strings.TrimSpace(string(existing)), "\t")
		if url == "" {
			args := []string{"pr", "create", "--repo", repo.GitHub, "--base", repo.Base, "--head", branch,
				"--title", issue.Title, "--body", PullRequestBody(card, repo, comments), "--label", cfg.FactoryLabel()}
			if draft {
				args = append(args, "--draft")
			}
			out, err := board.GH("", args...)
			if err != nil {
				return urls, err
			}
			url = strings.TrimSpace(string(out))
		} else if wasDraft == "true" && !draft {
			if _, err := board.GH("", "pr", "ready", url); err != nil {
				return urls, err
			}
		}
		if !draft {
			args := []string{"pr", "edit", url, "--add-label", strings.Join(append([]string{cfg.FactoryLabel()}, cfg.Publish.Labels...), ",")}
			if len(cfg.Publish.Reviewers) > 0 {
				args = append(args, "--add-reviewer", strings.Join(cfg.Publish.Reviewers, ","))
			}
			if _, err := board.GH("", args...); err != nil {
				return urls, err
			}
		}
		urls = append(urls, url)
	}
	return urls, nil
}

// PullRequests reads the pull requests whose head is the card's branch, in
// every repository of the factory.
func (g *GitHub) PullRequests(card config.Card) ([]PullRequest, error) {
	var all []PullRequest
	for _, repo := range g.Config.Repos {
		out, err := board.GH("", "pr", "list", "--repo", repo.GitHub, "--head", card.Branch(), "--state", "all",
			"--json", "number,url,state,isDraft,reviews,comments")
		if err != nil {
			return nil, err
		}
		found, err := ParsePullRequests(repo.GitHub, out)
		if err != nil {
			return nil, err
		}
		all = append(all, found...)
	}
	return all, nil
}

// ParsePullRequests reads the JSON of gh pr list.
func ParsePullRequests(repo string, data []byte) ([]PullRequest, error) {
	type author struct {
		Login string `json:"login"`
	}
	var raw []struct {
		Number  int    `json:"number"`
		URL     string `json:"url"`
		State   string `json:"state"`
		IsDraft bool   `json:"isDraft"`
		Reviews []struct {
			Author      author `json:"author"`
			Body        string `json:"body"`
			State       string `json:"state"`
			SubmittedAt string `json:"submittedAt"`
		} `json:"reviews"`
		Comments []struct {
			Author    author `json:"author"`
			Body      string `json:"body"`
			CreatedAt string `json:"createdAt"`
			URL       string `json:"url"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	var prs []PullRequest
	for _, r := range raw {
		pr := PullRequest{Repo: repo, Number: r.Number, URL: r.URL, State: r.State, Draft: r.IsDraft}
		for _, review := range r.Reviews {
			pr.Feedback = append(pr.Feedback, Feedback{Author: review.Author.Login, Body: review.Body, State: review.State, At: review.SubmittedAt, URL: r.URL})
		}
		for _, comment := range r.Comments {
			pr.Feedback = append(pr.Feedback, Feedback{Author: comment.Author.Login, Body: comment.Body, At: comment.CreatedAt, URL: comment.URL})
		}
		slices.SortStableFunc(pr.Feedback, func(a, b Feedback) int { return strings.Compare(a.At, b.At) })
		prs = append(prs, pr)
	}
	return prs, nil
}

// Review posts the body on every open pull request of the card.
func (g *GitHub) Review(card config.Card, body string) (int, error) {
	prs, err := g.PullRequests(card)
	if err != nil {
		return 0, err
	}
	posted := 0
	for _, pr := range prs {
		if pr.State != "OPEN" {
			continue
		}
		if _, err := board.GH(ReviewMarker+"\n"+body, "pr", "review", strconv.Itoa(pr.Number), "--repo", pr.Repo, "--comment", "--body-file", "-"); err != nil {
			return posted, err
		}
		posted++
	}
	return posted, nil
}

// ChangesAsked returns the requests for changes on the pull requests after
// a moment: a review that requests changes, or a review or comment that
// starts with /mudar. What the factory posted itself does not count.
func ChangesAsked(prs []PullRequest, after string) []Feedback {
	var asked []Feedback
	for _, pr := range prs {
		for _, feedback := range pr.Feedback {
			if feedback.At <= after || strings.Contains(feedback.Body, "<!-- factory:") {
				continue
			}
			if feedback.State == "CHANGES_REQUESTED" || command(feedback.Body) == "/mudar" {
				asked = append(asked, feedback)
			}
		}
	}
	return asked
}

// PullRequestBody closes the card and links the stage comments.
func PullRequestBody(card config.Card, repo *config.Repo, comments []board.Comment) string {
	closes := fmt.Sprintf("#%d", card.Number)
	if repo.GitHub != card.Repo.GitHub {
		closes = card.Issue()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Closes %s\n\nFeito pela fábrica. O que cada etapa deixou no card:\n\n", closes)
	latest := map[string]board.Comment{}
	var order []string
	for _, comment := range comments {
		if comment.Stage == board.UserStage {
			continue
		}
		if _, seen := latest[comment.Stage]; !seen {
			order = append(order, comment.Stage)
		}
		latest[comment.Stage] = comment
	}
	for _, stage := range order {
		fmt.Fprintf(&b, "- `%s`: %s\n", stage, latest[stage].URL)
	}
	b.WriteString("\n🤖 Generated with [Claude Code](https://claude.com/claude-code)\n")
	return b.String()
}

func run(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
