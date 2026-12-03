package dashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/henriquezani/factory/internal/watch"
)

// EventsEvery is how often the events stream looks for changes.
var EventsEvery = 2 * time.Second

// events streams Server-Sent Events: a change event whenever what the
// dashboard shows changed (the board, read with its cache, the sandboxes,
// the live runs, the watch's queue or the actions), after which the page
// reads what it shows again. Keeping the stream open keeps the board read.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "this server cannot stream events")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	fmt.Fprint(w, "retry: 3000\n\n")
	flusher.Flush()

	ticker := time.NewTicker(EventsEvery)
	defer ticker.Stop()
	last, sent, quiet := "", 0, 0
	for {
		if print := s.fingerprint(); print != last {
			last = print
			sent++
			fmt.Fprintf(w, "event: change\ndata: %d\n\n", sent)
			flusher.Flush()
			quiet = 0
		} else if quiet++; quiet*int(EventsEvery/time.Millisecond) >= 20000 {
			// A comment now and then keeps proxies from closing the stream.
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
			quiet = 0
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

// fingerprint sums up what the page shows, cheaply: the board's cards, the
// taken slots (not their status commands), the live runs, the watch's queue
// and the actions' states.
func (s *Server) fingerprint() string {
	type factoryState struct {
		Cards  []Card
		Error  string
		Slots  any
		Runs   any
		Queue  watch.Queue
		Failed string
	}
	states := make([]factoryState, len(s.Factories))
	s.eachFactory(func(i int, f *Factory) {
		reading := s.readBoard(f, false)
		state := factoryState{Cards: reading.cards, Error: reading.err, Runs: s.running(f)}
		if f.Config.Sandbox.Repo != "" {
			slots, err := f.Sandboxes.Slots()
			state.Slots = slots
			if err != nil {
				state.Failed = err.Error()
			}
		}
		state.Queue, _ = watch.ReadQueue(f.Config)
		states[i] = state
	})
	type job struct{ ID, State string }
	var jobs []job
	for _, j := range s.Launcher.Jobs() {
		jobs = append(jobs, job{j.ID, j.State})
	}
	data, _ := json.Marshal(struct {
		Factories []factoryState
		Jobs      []job
	}{states, jobs})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}
