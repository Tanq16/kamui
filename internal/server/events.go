package server

import (
	"bytes"
	"cmp"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"
)

type Event struct {
	ID   string
	Name string
	Data []byte
}

type events struct {
	mu     sync.Mutex
	epoch  string
	seq    int64
	latest map[string][]byte
	subs   map[chan Event]struct{}
	closed bool
}

func newEvents() *events {
	return &events{epoch: strconv.FormatInt(time.Now().UnixMilli(), 36), latest: map[string][]byte{}, subs: map[chan Event]struct{}{}}
}

func (e *events) id() string { return e.epoch + "-" + strconv.FormatInt(e.seq, 10) }

func (e *events) snapshot() []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, name := range slices.Sorted(maps.Keys(e.latest)) {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"` + name + `":`)
		b.Write(e.latest[name])
	}
	b.WriteByte('}')
	return b.Bytes()
}

func (e *events) Publish(name string, data []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if bytes.Equal(e.latest[name], data) {
		return
	}
	e.seq++
	e.latest[name] = data
	ev := Event{ID: e.id(), Name: name, Data: data}
	for ch := range e.subs {
		select {
		case ch <- ev:
		default:
			close(ch)
			delete(e.subs, ch)
		}
	}
}

func (e *events) Subscribe(after string) ([]Event, <-chan Event, func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ch := make(chan Event, 16)
	if e.closed {
		close(ch)
		return nil, ch, func() {}
	}
	e.subs[ch] = struct{}{}
	var backlog []Event
	if after != e.id() {
		backlog = []Event{{ID: e.id(), Name: "reset", Data: e.snapshot()}}
	}
	stop := func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if _, ok := e.subs[ch]; ok {
			delete(e.subs, ch)
			close(ch)
		}
	}
	return backlog, ch, stop
}

func (e *events) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	for ch := range e.subs {
		close(ch)
		delete(e.subs, ch)
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	after := cmp.Or(r.Header.Get("Last-Event-ID"), r.URL.Query().Get("after"))
	backlog, live, stop := s.events.Subscribe(after)
	defer stop()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	rc := http.NewResponseController(w)
	write := func(ev Event) {
		fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", ev.ID, ev.Name, ev.Data)
	}
	for _, ev := range backlog {
		write(ev)
	}
	if rc.Flush() != nil {
		return
	}

	heartbeat := time.Tick(15 * time.Second)
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat:
			fmt.Fprint(w, ": ping\n\n")
		case ev, ok := <-live:
			if !ok {
				return
			}
			write(ev)
		}
		if rc.Flush() != nil {
			return
		}
	}
}

func (s *Server) publish(name string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		slog.Error("failed to encode event", "event", name, "err", err)
		return
	}
	s.events.Publish(name, data)
}

func (s *Server) RunEvents() {
	tick := time.Tick(time.Second)
	n := 0
	for {
		s.publish("status", s.status())
		s.publish("log", map[string]int64{"head": s.d.Store.Head()})
		if n%5 == 0 {
			s.publish("stats", s.stats())
		}
		n++
		select {
		case <-s.ctx.Done():
			return
		case <-tick:
		case <-s.kick:
			n = 0
		}
	}
}

func (s *Server) PublishState() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}
