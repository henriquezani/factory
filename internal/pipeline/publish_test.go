package pipeline

import (
	"strings"
	"testing"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
)

func yes() *bool { v := true; return &v }

func TestTheCardGetsTheFactoryLabel(t *testing.T) {
	b := &fakeBoard{labels: []string{"bug"}}
	runner, _, _ := newRunner(t, b, "needs-you decisão")
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(b.labels, ",") != "bug,factory:shop,precisa: decisão" {
		t.Fatalf("labels %v", b.labels)
	}
}

func TestADraftOpensAfterItsStageAndTheReviewGoesToIt(t *testing.T) {
	b := &fakeBoard{}
	runner, _, _ := newRunner(t, b, "spec", "implementation", "review:approved", "test:approved")
	runner.Config.Publish.Open = "implementation"
	runner.Config.Stage("review").PostOnPR = yes()
	publisher := runner.Publisher.(*fakePublisher)
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(publisher.published, ",") != "draft,ready" {
		t.Fatalf("published %v", publisher.published)
	}
	if len(publisher.reviews) != 1 || !strings.Contains(publisher.reviews[0], "Fábrica, etapa review") || !strings.Contains(publisher.reviews[0], "`review:approved`") {
		t.Fatalf("reviews %v", publisher.reviews)
	}
}

func approvedAt(at string) []board.Comment {
	list := comments("spec", "implementation", "review:approved", "test:approved")
	return append(list, board.Comment{Stage: "approved", Body: "## Aprovado", CreatedAt: at})
}

func TestAMergedCardGoesToDone(t *testing.T) {
	b := &fakeBoard{column: "Approved", comments: approvedAt("2026-12-02T10:00:00Z")}
	runner, stages, _ := newRunner(t, b)
	runner.Publisher.(*fakePublisher).prs = []PullRequest{{State: "MERGED"}, {State: "MERGED"}}
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if b.column != "Done" || runner.Sandbox.(*fakeSandbox).down != 1 || len(*stages) != 0 {
		t.Fatalf("column %s down %d stages %v", b.column, runner.Sandbox.(*fakeSandbox).down, *stages)
	}

	// One pull request still open: nothing happens.
	b = &fakeBoard{column: "Approved", comments: approvedAt("2026-12-02T10:00:00Z")}
	runner, _, _ = newRunner(t, b)
	runner.Publisher.(*fakePublisher).prs = []PullRequest{{State: "MERGED"}, {State: "OPEN"}}
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if b.column != "Approved" || runner.Sandbox.(*fakeSandbox).down != 0 {
		t.Fatalf("column %s", b.column)
	}
}

func TestAClosedCardGoesToDone(t *testing.T) {
	b := &fakeBoard{state: "CLOSED", column: "Approved"}
	runner, _, _ := newRunner(t, b)
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if b.column != "Done" || runner.Sandbox.(*fakeSandbox).down != 1 {
		t.Fatalf("column %s", b.column)
	}
}

func TestChangesAskedOnThePullRequestSendTheCardBack(t *testing.T) {
	b := &fakeBoard{column: "Approved", comments: approvedAt("2026-12-02T10:00:00Z")}
	runner, stages, _ := newRunner(t, b, "implementation", "review:approved", "test:approved")
	runner.Publisher.(*fakePublisher).prs = []PullRequest{{State: "OPEN", Feedback: []Feedback{
		{Author: "alice", Body: "/mudar ainda dá pra simplificar", At: "2026-12-02T09:00:00Z"},
		{Author: "alice", Body: "/mudar use a fila que já existe", At: "2026-12-02T11:00:00Z", URL: "https://github.com/pr/1#c1"},
		{Author: "alice", Body: ReviewMarker + "\n/mudar não sou eu", At: "2026-12-02T12:00:00Z"},
		{Author: "outra", State: "CHANGES_REQUESTED", Body: "Falta teste.", At: "2026-12-02T13:00:00Z"},
		{Author: "alice", Body: "ficou bom", At: "2026-12-02T14:00:00Z"},
	}}}
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	var brought *board.Comment
	for i := range b.comments {
		if b.comments[i].Stage == config.PRChangesMarker {
			brought = &b.comments[i]
		}
	}
	if brought == nil || !strings.Contains(brought.Body, "use a fila que já existe") || !strings.Contains(brought.Body, "Falta teste.") ||
		strings.Contains(brought.Body, "simplificar") || strings.Contains(brought.Body, "não sou eu") || strings.Contains(brought.Body, "ficou bom") {
		t.Fatalf("brought %+v", brought)
	}
	if strings.Join(*stages, ",") != "implementation,review,test" || b.column != "Approved" {
		t.Fatalf("stages %v column %s", *stages, b.column)
	}

	// Approved again: the same requests are older than the new approval.
	runner, stages, _ = newRunner(t, b)
	runner.Publisher.(*fakePublisher).prs = []PullRequest{{State: "OPEN", Feedback: []Feedback{{Body: "/mudar use a fila que já existe", At: "2026-12-02T11:00:00Z"}}}}
	b.comments[len(b.comments)-1].CreatedAt = "2026-12-02T15:00:00Z"
	if err := runner.Run(card(t, runner.Config), Options{}); err != nil {
		t.Fatal(err)
	}
	if len(*stages) != 0 {
		t.Fatalf("old requests ran again: %v", *stages)
	}
}

func TestParsePullRequestsAndPostReviews(t *testing.T) {
	data := `[{"number": 9, "url": "https://github.com/o/r/pull/9", "state": "OPEN", "isDraft": true,
		"reviews": [{"author": {"login": "a"}, "body": "review", "state": "COMMENTED", "submittedAt": "2026-12-02T12:00:00Z"}],
		"comments": [{"author": {"login": "b"}, "body": "comment", "createdAt": "2026-12-02T11:00:00Z", "url": "u"}]},
		{"number": 3, "url": "https://github.com/o/r/pull/3", "state": "MERGED", "isDraft": false, "reviews": [], "comments": []}]`
	prs, err := ParsePullRequests("o/r", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 2 || !prs[0].Draft || prs[0].Feedback[0].Body != "comment" || prs[0].Feedback[1].State != "COMMENTED" || prs[1].State != "MERGED" {
		t.Fatalf("prs %+v", prs)
	}

	cfg := loadConfig(t)
	var calls []string
	original := board.GH
	t.Cleanup(func() { board.GH = original })
	board.GH = func(stdin string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " ")+" <"+stdin)
		if args[0] == "pr" && args[1] == "list" {
			if strings.Contains(strings.Join(args, " "), "acme/shop ") {
				return []byte(data), nil
			}
			return []byte("[]"), nil
		}
		return nil, nil
	}
	posted, err := (&GitHub{Config: cfg}).Review(card(t, cfg), "Achados.")
	if err != nil || posted != 1 {
		t.Fatalf("posted %d %v", posted, err)
	}
	last := calls[len(calls)-1]
	if !strings.HasPrefix(last, "pr review 9 --repo acme/shop --comment --body-file - <"+ReviewMarker+"\nAchados.") {
		t.Fatalf("review call %q", last)
	}
}
