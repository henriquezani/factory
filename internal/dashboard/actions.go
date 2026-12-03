package dashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/henriquezani/factory/internal/board"
	"github.com/henriquezani/factory/internal/config"
	"github.com/henriquezani/factory/internal/pipeline"
	"github.com/henriquezani/factory/internal/runs"
)

// readBody decodes a POST's JSON body into into.
func readBody(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		writeError(w, http.StatusBadRequest, "the body must be JSON: "+err.Error())
		return false
	}
	return true
}

// idleCard parses the card of the path, refusing one that an action of the
// dashboard or a live run is already working on.
func (s *Server) idleCard(w http.ResponseWriter, r *http.Request, f *Factory) (config.Card, bool) {
	card, err := f.Config.ParseCard(r.PathValue("card"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return config.Card{}, false
	}
	if s.Launcher.Busy(f.Name, card.Ref()) {
		writeError(w, http.StatusConflict, card.Ref()+" already has an action running")
		return config.Card{}, false
	}
	if _, alive := runs.Find(RunsDir(f.Config), card.Branch()); alive {
		writeError(w, http.StatusConflict, card.Ref()+" already has a factory run going")
		return config.Card{}, false
	}
	return card, true
}

// lastMarker reads the card's comments now, not from the cached board, and
// returns them with the marker of the last factory comment.
func lastMarker(f *Factory, card config.Card) ([]board.Comment, string, error) {
	comments, err := f.Board.Comments(card)
	if err != nil {
		return nil, "", err
	}
	last := ""
	for _, comment := range comments {
		if comment.Stage != board.UserStage && comment.Stage != config.PipelineMarker {
			last = comment.Stage
		}
	}
	return comments, last, nil
}

// answer posts the user's answer to a card in Needs You as their own
// comment, as if written on the issue, and resumes the card. Without text it
// only resumes a card already answered on the issue.
func (s *Server) answer(w http.ResponseWriter, r *http.Request, f *Factory) {
	var body struct {
		Text string `json:"text"`
	}
	if !readBody(w, r, &body) {
		return
	}
	card, ok := s.idleCard(w, r, f)
	if !ok {
		return
	}
	comments, last, err := lastMarker(f, card)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if last != f.Config.Pipeline.NeedsYou.Marker {
		writeError(w, http.StatusConflict, fmt.Sprintf("%s is not in Needs You (its last comment is %s)", card.Ref(), orNone(last)))
		return
	}
	text := strings.TrimSpace(body.Text)
	if text == "" {
		decision, _ := pipeline.Decide(f.Config, comments, f.Config.Pipeline.Entry("", nil))
		if decision.Waiting {
			writeError(w, http.StatusBadRequest, "write the answer: "+card.Ref()+" has none yet")
			return
		}
	} else if _, err := f.Board.Answer(card, text); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.forget(f)
	s.launch(w, f, card, "run", []string{"run", card.Ref()})
}

// gate answers the gate a card waits at, with the answer marker the
// pipeline reads (gate:<name>:approved or :changes), and resumes the card.
// A request for changes says what to change.
func (s *Server) gate(w http.ResponseWriter, r *http.Request, f *Factory) {
	var body struct {
		Answer string `json:"answer"`
		Text   string `json:"text"`
	}
	if !readBody(w, r, &body) {
		return
	}
	text := strings.TrimSpace(body.Text)
	var heading string
	switch body.Answer {
	case "approved":
		heading = "## Aprovado no painel"
	case "changes":
		if text == "" {
			writeError(w, http.StatusBadRequest, "say what to change")
			return
		}
		heading = "## Mudanças pedidas no painel"
	default:
		writeError(w, http.StatusBadRequest, `answer is "approved" or "changes"`)
		return
	}
	card, ok := s.idleCard(w, r, f)
	if !ok {
		return
	}
	_, last, err := lastMarker(f, card)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	name, ok := strings.CutPrefix(last, "gate:")
	if !ok || strings.Contains(name, ":") {
		writeError(w, http.StatusConflict, fmt.Sprintf("%s does not wait at a gate (its last comment is %s)", card.Ref(), orNone(last)))
		return
	}
	comment := heading
	if text != "" {
		comment += "\n\n" + text
	}
	if _, err := f.Board.Comment(card, config.GateMarker(name)+":"+body.Answer, comment); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.forget(f)
	s.launch(w, f, card, "run", []string{"run", card.Ref()})
}

// newIssue opens a card on the board, as factory issue new does, and with
// run starts it.
func (s *Server) newIssue(w http.ResponseWriter, r *http.Request, f *Factory) {
	var body struct {
		Title  string   `json:"title"`
		Body   string   `json:"body"`
		Repo   string   `json:"repo"`
		Parent string   `json:"parent"`
		Labels []string `json:"labels"`
		Column string   `json:"column"`
		Run    bool     `json:"run"`
	}
	if !readBody(w, r, &body) {
		return
	}
	created, err := board.OpenIssue(f.Config, f.Board, board.NewIssue{Title: body.Title, Body: body.Body, Repo: body.Repo,
		Parent: body.Parent, Labels: body.Labels, Column: body.Column})
	if err != nil {
		status := http.StatusBadRequest
		if created.URL != "" {
			status = http.StatusBadGateway
		}
		writeError(w, status, err.Error())
		return
	}
	s.forget(f)
	result := map[string]string{"card": created.Card.Ref(), "url": created.URL}
	if body.Run {
		job, err := s.Launcher.Launch(f.Config, created.Card.Ref(), "run", []string{"run", created.Card.Ref()})
		if err != nil {
			result["error"] = "opened, but the run did not start: " + err.Error()
		} else {
			result["id"] = job.ID
		}
	}
	writeJSON(w, http.StatusCreated, result)
}

// forget drops the factory's board reading, so the next one sees what an
// action changed.
func (s *Server) forget(f *Factory) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reading := s.boards[f.Name]; reading != nil {
		reading.stale = true
	}
}

func orNone(marker string) string {
	if marker == "" {
		return "none"
	}
	return marker
}

// named is the factory of the name, nil when there is none.
func (s *Server) named(name string) *Factory {
	for _, f := range s.Factories {
		if f.Name == name {
			return f
		}
	}
	return nil
}
