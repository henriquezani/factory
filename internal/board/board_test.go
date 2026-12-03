package board

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/henriquezani/factory/internal/config"
)

func TestParseCommentsReadsMarkersAcrossPages(t *testing.T) {
	pages := `[
		[{"body": "<!-- factory:spec -->\n## Especificação", "created_at": "2026-12-01T10:00:00Z", "html_url": "u1", "user": {"login": "bot"}}],
		[{"body": "Pode usar a opção A", "created_at": "2026-12-01T11:00:00Z", "html_url": "u2", "user": {"login": "henrique"}},
		 {"body": "<!-- factory:review:rejected -->\nfalta teste", "created_at": "2026-12-01T12:00:00Z", "html_url": "u3", "user": {"login": "bot"}}]
	]`
	comments, err := ParseComments([]byte(pages))
	if err != nil {
		t.Fatal(err)
	}
	var stages []string
	for _, c := range comments {
		stages = append(stages, c.Stage)
	}
	if got := strings.Join(stages, ","); got != "spec,user,review:rejected" {
		t.Fatalf("stages %s", got)
	}
	if comments[0].Body != "## Especificação" || comments[2].Body != "falta teste" {
		t.Fatalf("markers not stripped: %q %q", comments[0].Body, comments[2].Body)
	}
}

func TestCommentRefusesUnknownMarkersAndEmptyBodies(t *testing.T) {
	cfg, err := config.Load("../../testdata/shop")
	if err != nil {
		t.Fatal(err)
	}
	card, _ := cfg.ParseCard("29")
	var calls [][]string
	GH = func(stdin string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{stdin}, args...))
		return []byte("https://github.com/x\n"), nil
	}
	b := New(cfg)
	if _, err := b.Comment(card, "testes", "x"); err == nil {
		t.Fatal("unknown marker accepted")
	}
	if _, err := b.Comment(card, "spec", " \n"); err == nil {
		t.Fatal("empty body accepted")
	}
	url, err := b.Comment(card, "review:approved", "ok\n\n")
	if err != nil || url != "https://github.com/x" {
		t.Fatalf("comment failed: %v %q", err, url)
	}
	if len(calls) != 1 || calls[0][0] != "<!-- factory:review:approved -->\nok\n" || calls[0][3] != "29" {
		t.Fatalf("unexpected gh call %q", calls)
	}
}

func TestCardsReadsEveryPageAndSkipsDrafts(t *testing.T) {
	cfg, err := config.Load("../../testdata/shop")
	if err != nil {
		t.Fatal(err)
	}
	pages := []string{
		`{"data": {"user": {"projectV2": {"items": {"pageInfo": {"hasNextPage": true, "endCursor": "C1"}, "nodes": [
			{"fieldValueByName": {"name": "Refinement"}, "content": {"__typename": "Issue", "number": 44, "title": "Painel",
				"url": "https://github.com/o/r/issues/44", "state": "OPEN", "repository": {"nameWithOwner": "o/r"},
				"labels": {"nodes": [{"name": "plano"}]}}},
			{"fieldValueByName": {"name": "Todo"}, "content": {"__typename": "DraftIssue"}},
			{"fieldValueByName": null, "content": {"__typename": "Issue", "number": 3, "title": "Sem coluna",
				"url": "u", "state": "CLOSED", "closedAt": "2026-12-01T20:00:00Z", "repository": {"nameWithOwner": "o/agent"}, "labels": {"nodes": []}}}]}}}}}`,
		`{"data": {"user": {"projectV2": {"items": {"pageInfo": {"hasNextPage": false, "endCursor": "C2"}, "nodes": [
			{"fieldValueByName": {"name": "Done"}, "content": {"__typename": "PullRequest", "number": 9}},
			{"fieldValueByName": {"name": "Needs You"}, "content": {"__typename": "Issue", "number": 17, "title": "Fila",
				"url": "v", "state": "OPEN", "repository": {"nameWithOwner": "o/r"}, "labels": {"nodes": [{"name": "precisa: erro"}]}}}]}}}}}`,
	}
	var afters []any
	GH = func(stdin string, args ...string) ([]byte, error) {
		var payload struct {
			Variables map[string]any `json:"variables"`
		}
		json.Unmarshal([]byte(stdin), &payload)
		afters = append(afters, payload.Variables["after"])
		page := pages[0]
		pages = pages[1:]
		return []byte(page), nil
	}
	items, err := New(cfg).Cards()
	if err != nil {
		t.Fatal(err)
	}
	if len(afters) != 2 || afters[0] != nil || afters[1] != "C1" {
		t.Fatalf("pagination: %v", afters)
	}
	if len(items) != 3 {
		t.Fatalf("items %+v", items)
	}
	first, last := items[0], items[2]
	if first.Repo != "o/r" || first.Number != 44 || first.Column != "Refinement" || first.State != "OPEN" || strings.Join(first.Labels, ",") != "plano" {
		t.Fatalf("first %+v", first)
	}
	if items[1].Column != "" || items[1].Repo != "o/agent" || items[1].ClosedAt != "2026-12-01T20:00:00Z" || first.ClosedAt != "" || last.Number != 17 || last.Labels[0] != "precisa: erro" {
		t.Fatalf("items %+v", items)
	}
}

func TestCreateIssueWithTheFactoryLabelAndASubIssue(t *testing.T) {
	cfg, err := config.Load("../../testdata/shop")
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	GH = func(stdin string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " ")+" <"+stdin)
		return []byte(`{"number": 61, "html_url": "https://github.com/acme/shop/issues/61", "id": 9001}`), nil
	}
	created, err := New(cfg).CreateIssue(cfg.Repo("shop"), "Dividir a fila", "Corpo", []string{"follow-up"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Card.Ref() != "shop-61" || created.ID != 9001 || created.URL == "" {
		t.Fatalf("created %+v", created)
	}
	if !strings.Contains(calls[0], "api -X POST repos/acme/shop/issues --input -") ||
		!strings.Contains(calls[0], `"labels":["factory:shop","follow-up"]`) || !strings.Contains(calls[0], `"title":"Dividir a fila"`) {
		t.Fatalf("call %s", calls[0])
	}
	parent, _ := cfg.ParseCard("46")
	if err := New(cfg).AddSubIssue(parent, created.ID); err != nil {
		t.Fatal(err)
	}
	if calls[1] != "api -X POST repos/acme/shop/issues/46/sub_issues -F sub_issue_id=9001 <" {
		t.Fatalf("call %s", calls[1])
	}
}

type fakeOpener struct{ calls []string }

func (o *fakeOpener) CreateIssue(repo *config.Repo, title, body string, labels []string) (Created, error) {
	o.calls = append(o.calls, fmt.Sprintf("create %s %q %q %v", repo.Key, title, body, labels))
	return Created{Card: config.Card{Repo: repo, Number: 70}, URL: "https://github.com/" + repo.GitHub + "/issues/70", ID: 7000}, nil
}

func (o *fakeOpener) AddSubIssue(parent config.Card, id int64) error {
	o.calls = append(o.calls, fmt.Sprintf("sub %s %d", parent.Ref(), id))
	return nil
}

func (o *fakeOpener) Move(card config.Card, column string) (string, string, error) {
	o.calls = append(o.calls, "move "+card.Ref()+" "+column)
	return "", column, nil
}

func TestOpenIssueChecksEverythingFirst(t *testing.T) {
	cfg, err := config.Load("../../testdata/shop")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []NewIssue{{Title: " "}, {Title: "X", Repo: "nope"}, {Title: "X", Column: "nope"}, {Title: "X", Parent: "nope-1"}} {
		opener := &fakeOpener{}
		if _, err := OpenIssue(cfg, opener, bad); err == nil || len(opener.calls) != 0 {
			t.Errorf("%+v: %v %v", bad, err, opener.calls)
		}
	}
	opener := &fakeOpener{}
	created, err := OpenIssue(cfg, opener, NewIssue{Title: " Fila ", Body: "Corpo", Repo: "agent", Parent: "46", Labels: []string{"factory:go"}, Column: "Refinement"})
	if err != nil || created.Card.Ref() != "agent-70" {
		t.Fatalf("%+v %v", created, err)
	}
	if strings.Join(opener.calls, "|") != `create agent "Fila" "Corpo" [factory:go]|sub shop-46 7000|move agent-70 Refinement` {
		t.Fatalf("calls %v", opener.calls)
	}
	// The dry run checks the same and resolves what OpenIssue would use.
	plan, err := PlanIssue(cfg, NewIssue{Title: "Fila", Repo: "agent", Parent: "46", Labels: []string{"factory:go"}, Column: "Refinement"})
	if err != nil || plan.Repo.Key != "agent" || plan.Parent.Ref() != "shop-46" || plan.Column != "refinement" || strings.Join(plan.Labels, ",") != "factory:shop,factory:go" {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if _, err := PlanIssue(cfg, NewIssue{Title: "X", Column: "nope"}); err == nil {
		t.Fatal("the plan took an unknown column")
	}
	opener = &fakeOpener{}
	OpenIssue(cfg, opener, NewIssue{Title: "Padrão"})
	if !strings.HasPrefix(opener.calls[0], "create shop ") || opener.calls[1] != "move shop-70 todo" {
		t.Fatalf("defaults %v", opener.calls)
	}
}
