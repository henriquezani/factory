// Package board is the factory's hands on the GitHub board: columns, marked
// comments and labels, through the gh CLI.
package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/henriquezani/factory/internal/config"
)

// GH runs the gh CLI with stdin and returns its output. Tests replace it.
var GH = func(stdin string, args ...string) ([]byte, error) {
	cmd := exec.Command("gh", args...)
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Board talks to the board of one factory.
type Board struct {
	cfg *config.Config
}

// New returns the board of the factory.
func New(cfg *config.Config) *Board { return &Board{cfg: cfg} }

func (b *Board) graphql(query string, variables map[string]any, result any) error {
	payload, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	out, err := GH(string(payload), "api", "graphql", "--input", "-")
	if err != nil {
		return err
	}
	var envelope struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(out, &envelope); err != nil {
		return err
	}
	if len(envelope.Errors) > 0 {
		return fmt.Errorf("graphql: %s", envelope.Errors[0].Message)
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(envelope.Data, result)
}

type option struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type statusField struct {
	ID      string   `json:"id"`
	Options []option `json:"options"`
}

func (b *Board) projectQuery(inner string) string {
	return `query($owner: String!, $number: Int!) {
		user(login: $owner) { projectV2(number: $number) { ` + inner + ` } } }`
}

func (b *Board) projectVariables() map[string]any {
	return map[string]any{"owner": b.cfg.Board.Owner, "number": b.cfg.Board.Project}
}

func (b *Board) projectID() (string, error) {
	var result struct {
		User struct {
			ProjectV2 struct {
				ID string `json:"id"`
			} `json:"projectV2"`
		} `json:"user"`
	}
	err := b.graphql(b.projectQuery("id"), b.projectVariables(), &result)
	return result.User.ProjectV2.ID, err
}

func (b *Board) statusField() (statusField, error) {
	var result struct {
		User struct {
			ProjectV2 struct {
				Field statusField `json:"field"`
			} `json:"projectV2"`
		} `json:"user"`
	}
	query := b.projectQuery(fmt.Sprintf(`field(name: %q) { ... on ProjectV2SingleSelectField { id options { id name } } }`, b.cfg.Board.StatusField))
	err := b.graphql(query, b.projectVariables(), &result)
	if err == nil && result.User.ProjectV2.Field.ID == "" {
		err = fmt.Errorf("the board has no single select field %q", b.cfg.Board.StatusField)
	}
	return result.User.ProjectV2.Field, err
}

// Setup creates the board's columns and the labels in every repository. It
// keeps the ids of existing columns and refuses to drop a column it does not
// know.
func (b *Board) Setup() ([]string, error) {
	field, err := b.statusField()
	if err != nil {
		return nil, err
	}
	var options []map[string]string
	var wanted []string
	for _, column := range b.cfg.Board.Columns {
		entry := map[string]string{"name": column.Name, "color": column.Color, "description": column.Description}
		for _, existing := range field.Options {
			if existing.Name == column.Name {
				entry["id"] = existing.ID
			}
		}
		options = append(options, entry)
		wanted = append(wanted, column.Name)
	}
	var extra []string
	for _, existing := range field.Options {
		if !slices.Contains(wanted, existing.Name) {
			extra = append(extra, existing.Name)
		}
	}
	if len(extra) > 0 {
		return nil, fmt.Errorf("the board has columns the factory does not know (%s); add them to board.columns or remove them on the board", strings.Join(extra, ", "))
	}
	err = b.graphql(`mutation($input: UpdateProjectV2FieldInput!) {
		updateProjectV2Field(input: $input) { projectV2Field { ... on ProjectV2SingleSelectField { id } } } }`,
		map[string]any{"input": map[string]any{"fieldId": field.ID, "singleSelectOptions": options}}, nil)
	if err != nil {
		return nil, err
	}
	report := []string{"Columns: " + strings.Join(wanted, " → ")}
	labels := append(slices.Clone(b.cfg.Board.Labels), config.Label{Name: b.cfg.FactoryLabel(), Color: "5319e7", Description: "Issue or pull request of the " + b.cfg.Name + " factory"})
	for _, repo := range b.cfg.Repos {
		for _, label := range labels {
			if _, err := GH("", "label", "create", label.Name, "--repo", repo.GitHub, "--color", label.Color, "--description", label.Description, "--force"); err != nil {
				return nil, err
			}
		}
	}
	var names []string
	for _, label := range labels {
		names = append(names, fmt.Sprintf("%q", label.Name))
	}
	report = append(report, "Labels in every repository: "+strings.Join(names, " "))
	return report, nil
}

// Issue is what the factory needs of a card's issue.
type Issue struct {
	ID     string
	Title  string
	State  string
	URL    string
	Item   string
	Column string
}

// Issue reads the card's issue and its item on the board (empty Item when
// the card is not on the board).
func (b *Board) Issue(card config.Card) (Issue, error) {
	owner, name, _ := strings.Cut(card.Repo.GitHub, "/")
	var result struct {
		Repository struct {
			Issue *struct {
				ID           string `json:"id"`
				Title        string `json:"title"`
				State        string `json:"state"`
				URL          string `json:"url"`
				ProjectItems struct {
					Nodes []struct {
						ID      string `json:"id"`
						Project struct {
							Number int `json:"number"`
						} `json:"project"`
						Status *struct {
							Name string `json:"name"`
						} `json:"fieldValueByName"`
					} `json:"nodes"`
				} `json:"projectItems"`
			} `json:"issue"`
		} `json:"repository"`
	}
	err := b.graphql(fmt.Sprintf(`query($owner: String!, $repo: String!, $number: Int!) {
		repository(owner: $owner, name: $repo) { issue(number: $number) {
			id title state url
			projectItems(first: 20) { nodes { id project { number }
				fieldValueByName(name: %q) { ... on ProjectV2ItemFieldSingleSelectValue { name } } } }
		} } }`, b.cfg.Board.StatusField),
		map[string]any{"owner": owner, "repo": name, "number": card.Number}, &result)
	if err != nil {
		return Issue{}, err
	}
	found := result.Repository.Issue
	if found == nil {
		return Issue{}, fmt.Errorf("%s does not exist", card.Issue())
	}
	issue := Issue{ID: found.ID, Title: found.Title, State: found.State, URL: found.URL}
	for _, item := range found.ProjectItems.Nodes {
		if item.Project.Number == b.cfg.Board.Project {
			issue.Item = item.ID
			if item.Status != nil {
				issue.Column = item.Status.Name
			}
		}
	}
	return issue, nil
}

// Move puts the card in the column, adding it to the board when needed, and
// returns the column it was in.
func (b *Board) Move(card config.Card, keyOrName string) (string, string, error) {
	column := b.cfg.Column(keyOrName)
	if column == nil {
		var keys []string
		for _, c := range b.cfg.Board.Columns {
			keys = append(keys, c.Key)
		}
		return "", "", fmt.Errorf("unknown column %q; use one of: %s", keyOrName, strings.Join(keys, ", "))
	}
	field, err := b.statusField()
	if err != nil {
		return "", "", err
	}
	optionID := ""
	for _, existing := range field.Options {
		if existing.Name == column.Name {
			optionID = existing.ID
		}
	}
	if optionID == "" {
		return "", "", fmt.Errorf("the board has no column %q; run factory board setup", column.Name)
	}
	project, err := b.projectID()
	if err != nil {
		return "", "", err
	}
	issue, err := b.Issue(card)
	if err != nil {
		return "", "", err
	}
	if issue.Item == "" {
		var added struct {
			Add struct {
				Item struct {
					ID string `json:"id"`
				} `json:"item"`
			} `json:"addProjectV2ItemById"`
		}
		err := b.graphql(`mutation($project: ID!, $content: ID!) {
			addProjectV2ItemById(input: {projectId: $project, contentId: $content}) { item { id } } }`,
			map[string]any{"project": project, "content": issue.ID}, &added)
		if err != nil {
			return "", "", err
		}
		issue.Item = added.Add.Item.ID
	}
	err = b.graphql(`mutation($project: ID!, $item: ID!, $field: ID!, $option: String!) {
		updateProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field,
			value: {singleSelectOptionId: $option}}) { projectV2Item { id } } }`,
		map[string]any{"project": project, "item": issue.Item, "field": field.ID, "option": optionID}, nil)
	return issue.Column, column.Name, err
}

// Comment posts body on the card's issue with the marker
// <!-- factory:<marker> --> and returns the comment's URL.
func (b *Board) Comment(card config.Card, marker, body string) (string, error) {
	if markers := b.cfg.Markers(); !slices.Contains(markers, marker) {
		return "", fmt.Errorf("unknown marker %q; use one of: %s", marker, strings.Join(markers, ", "))
	}
	if strings.TrimSpace(body) == "" {
		return "", fmt.Errorf("the comment body is empty")
	}
	text := fmt.Sprintf("<!-- factory:%s -->\n%s\n", marker, strings.TrimRight(body, "\n"))
	out, err := GH(text, "issue", "comment", fmt.Sprint(card.Number), "--repo", card.Repo.GitHub, "--body-file", "-")
	return strings.TrimSpace(string(out)), err
}

// Answer posts body on the card's issue as the user's own comment, without a
// marker: the answer to a Needs You, as if written on the issue.
func (b *Board) Answer(card config.Card, body string) (string, error) {
	if strings.TrimSpace(body) == "" {
		return "", fmt.Errorf("the answer is empty")
	}
	out, err := GH(strings.TrimRight(body, "\n")+"\n", "issue", "comment", fmt.Sprint(card.Number), "--repo", card.Repo.GitHub, "--body-file", "-")
	return strings.TrimSpace(string(out)), err
}

// Comment is a comment on the card, with its marker or "user".
type Comment struct {
	Stage     string `json:"stage"`
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
	URL       string `json:"url"`
	Body      string `json:"body"`
}

// UserStage marks a comment without a factory marker.
const UserStage = "user"

var markerPattern = regexp.MustCompile(`^<!-- factory:([a-z:-]+) -->\n?`)

// Comments returns every comment of the card in order.
func (b *Board) Comments(card config.Card) ([]Comment, error) {
	out, err := GH("", "api", "--paginate", "--slurp", fmt.Sprintf("repos/%s/issues/%d/comments", card.Repo.GitHub, card.Number))
	if err != nil {
		return nil, err
	}
	return ParseComments(out)
}

// ParseComments reads the pages of the GitHub comments API.
func ParseComments(pages []byte) ([]Comment, error) {
	var raw [][]struct {
		Body      string `json:"body"`
		CreatedAt string `json:"created_at"`
		URL       string `json:"html_url"`
		User      struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	if err := json.Unmarshal(pages, &raw); err != nil {
		return nil, err
	}
	comments := []Comment{}
	for _, page := range raw {
		for _, c := range page {
			comment := Comment{Stage: UserStage, Author: c.User.Login, CreatedAt: c.CreatedAt, URL: c.URL, Body: c.Body}
			if match := markerPattern.FindStringSubmatch(c.Body); match != nil {
				comment.Stage = match[1]
				comment.Body = c.Body[len(match[0]):]
			}
			comments = append(comments, comment)
		}
	}
	return comments, nil
}

// Label adds or removes a label of the card's issue.
func (b *Board) Label(card config.Card, add bool, name string) error {
	flag := "--remove-label"
	if add {
		flag = "--add-label"
	}
	_, err := GH("", "issue", "edit", fmt.Sprint(card.Number), "--repo", card.Repo.GitHub, flag, name)
	return err
}

// Labels returns the names of the issue's labels.
func (b *Board) Labels(card config.Card) ([]string, error) {
	out, err := GH("", "issue", "view", fmt.Sprint(card.Number), "--repo", card.Repo.GitHub, "--json", "labels", "--jq", ".labels[].name")
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.SplitSeq(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}

// Item is a card of the board: an issue with its column and labels.
type Item struct {
	// Repo is owner/name.
	Repo   string
	Number int
	Title  string
	URL    string
	State  string
	Column string
	Labels []string
	// ClosedAt is when the issue was closed (RFC 3339), "" while open.
	ClosedAt string
}

// Cards reads every issue on the board, 100 at a time. Draft items and pull
// requests are left out.
func (b *Board) Cards() ([]Item, error) {
	query := b.projectQuery(fmt.Sprintf(`items(first: 100, after: $after) {
		pageInfo { hasNextPage endCursor }
		nodes {
			fieldValueByName(name: %q) { ... on ProjectV2ItemFieldSingleSelectValue { name } }
			content { __typename ... on Issue { number title url state closedAt
				repository { nameWithOwner } labels(first: 30) { nodes { name } } } }
		} }`, b.cfg.Board.StatusField))
	query = strings.Replace(query, "$number: Int!)", "$number: Int!, $after: String)", 1)
	var items []Item
	var after any
	for {
		variables := b.projectVariables()
		variables["after"] = after
		var page json.RawMessage
		if err := b.graphql(query, variables, &page); err != nil {
			return nil, err
		}
		found, next, err := ParseItems(page)
		if err != nil {
			return nil, err
		}
		items = append(items, found...)
		if next == "" {
			return items, nil
		}
		after = next
	}
}

// ParseItems reads one page of the board's items (the data of the GraphQL
// answer) and returns its issues and the cursor of the next page, empty on
// the last one.
func ParseItems(data []byte) ([]Item, string, error) {
	var result struct {
		User struct {
			ProjectV2 struct {
				Items struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []struct {
						Status *struct {
							Name string `json:"name"`
						} `json:"fieldValueByName"`
						Content *struct {
							Type       string `json:"__typename"`
							Number     int    `json:"number"`
							Title      string `json:"title"`
							URL        string `json:"url"`
							State      string `json:"state"`
							ClosedAt   string `json:"closedAt"`
							Repository struct {
								NameWithOwner string `json:"nameWithOwner"`
							} `json:"repository"`
							Labels struct {
								Nodes []struct {
									Name string `json:"name"`
								} `json:"nodes"`
							} `json:"labels"`
						} `json:"content"`
					} `json:"nodes"`
				} `json:"items"`
			} `json:"projectV2"`
		} `json:"user"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, "", err
	}
	page := result.User.ProjectV2.Items
	var items []Item
	for _, node := range page.Nodes {
		if node.Content == nil || node.Content.Type != "Issue" {
			continue
		}
		item := Item{Repo: node.Content.Repository.NameWithOwner, Number: node.Content.Number, Title: node.Content.Title,
			URL: node.Content.URL, State: node.Content.State, ClosedAt: node.Content.ClosedAt, Labels: []string{}}
		if node.Status != nil {
			item.Column = node.Status.Name
		}
		for _, label := range node.Content.Labels.Nodes {
			item.Labels = append(item.Labels, label.Name)
		}
		items = append(items, item)
	}
	next := ""
	if page.PageInfo.HasNextPage {
		next = page.PageInfo.EndCursor
	}
	return items, next, nil
}

// Created is an issue the factory opened.
type Created struct {
	Card config.Card
	URL  string
	// ID is the issue's database id, which the sub-issues API takes.
	ID int64
}

// CreateIssue opens an issue in the repository with the factory's label and
// the given ones.
func (b *Board) CreateIssue(repo *config.Repo, title, body string, labels []string) (Created, error) {
	labels = append([]string{b.cfg.FactoryLabel()}, labels...)
	payload, err := json.Marshal(map[string]any{"title": title, "body": body, "labels": labels})
	if err != nil {
		return Created{}, err
	}
	out, err := GH(string(payload), "api", "-X", "POST", "repos/"+repo.GitHub+"/issues", "--input", "-")
	if err != nil {
		return Created{}, err
	}
	var issue struct {
		Number int    `json:"number"`
		URL    string `json:"html_url"`
		ID     int64  `json:"id"`
	}
	if err := json.Unmarshal(out, &issue); err != nil {
		return Created{}, err
	}
	return Created{Card: config.Card{Repo: repo, Number: issue.Number}, URL: issue.URL, ID: issue.ID}, nil
}

// AddSubIssue makes the issue with the database id a sub-issue of the card.
func (b *Board) AddSubIssue(parent config.Card, id int64) error {
	_, err := GH("", "api", "-X", "POST", fmt.Sprintf("repos/%s/issues/%d/sub_issues", parent.Repo.GitHub, parent.Number), "-F", fmt.Sprintf("sub_issue_id=%d", id))
	return err
}

// NewIssue is an issue for OpenIssue to open.
type NewIssue struct {
	Title string
	Body  string
	// Repo is a key of repos; the default repository when empty.
	Repo string
	// Parent is a card the issue becomes a sub-issue of.
	Parent string
	Labels []string
	// Column is a column's key or name; the board's first when empty.
	Column string
}

// Opener is what OpenIssue needs of a board.
type Opener interface {
	CreateIssue(repo *config.Repo, title, body string, labels []string) (Created, error)
	AddSubIssue(parent config.Card, id int64) error
	Move(card config.Card, keyOrName string) (string, string, error)
}

// IssuePlan is where OpenIssue would open an issue, checked against the
// factory: factory issue new --dry-run prints it.
type IssuePlan struct {
	Repo   *config.Repo
	Parent *config.Card
	// Column is the key of the column the issue goes to.
	Column string
	// Labels are the ones the issue gets, the factory's label first.
	Labels []string
}

// PlanIssue checks the issue against the factory without touching GitHub.
func PlanIssue(cfg *config.Config, issue NewIssue) (IssuePlan, error) {
	if strings.TrimSpace(issue.Title) == "" {
		return IssuePlan{}, errors.New("the issue needs a title")
	}
	var plan IssuePlan
	for i := range cfg.Repos {
		if (issue.Repo == "" && cfg.Repos[i].Default) || cfg.Repos[i].Key == issue.Repo {
			plan.Repo = &cfg.Repos[i]
		}
	}
	if plan.Repo == nil {
		return IssuePlan{}, fmt.Errorf("no repository %q (or no default one): use a key of repos", issue.Repo)
	}
	if issue.Parent != "" {
		card, err := cfg.ParseCard(issue.Parent)
		if err != nil {
			return IssuePlan{}, err
		}
		plan.Parent = &card
	}
	column := issue.Column
	if column == "" && len(cfg.Board.Columns) > 0 {
		column = cfg.Board.Columns[0].Key
	}
	col := cfg.Column(column)
	if col == nil {
		return IssuePlan{}, fmt.Errorf("unknown column %q", column)
	}
	plan.Column = col.Key
	plan.Labels = append([]string{cfg.FactoryLabel()}, issue.Labels...)
	return plan, nil
}

// OpenIssue opens the issue with the factory's label, makes it a sub-issue
// of its parent and puts it in its column. Everything is checked before the
// issue is opened.
func OpenIssue(cfg *config.Config, b Opener, issue NewIssue) (Created, error) {
	plan, err := PlanIssue(cfg, issue)
	if err != nil {
		return Created{}, err
	}
	repo, parent, column := plan.Repo, plan.Parent, issue.Column
	if column == "" {
		column = plan.Column
	}
	created, err := b.CreateIssue(repo, strings.TrimSpace(issue.Title), issue.Body, issue.Labels)
	if err != nil {
		return Created{}, err
	}
	if parent != nil {
		if err := b.AddSubIssue(*parent, created.ID); err != nil {
			return created, fmt.Errorf("%s was opened but is not a sub-issue of %s: %w", created.URL, parent.Ref(), err)
		}
	}
	if _, _, err := b.Move(created.Card, column); err != nil {
		return created, fmt.Errorf("%s was opened but is not on the board: %w", created.URL, err)
	}
	return created, nil
}
