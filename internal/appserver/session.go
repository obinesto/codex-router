package appserver

import (
	"encoding/json"

	"codex-router/internal/routing"
)

const sessionLimit = 128

type threadSession struct {
	routing       routing.Session
	provider      string
	serviceTier   string
	requested     route // Last requested selection, not proof of execution.
	nativeControl bool
	active        string
	queued        string
	touched       uint64
	context       string
	resumed       bool
	composer      route
}

type sessionRequest struct {
	method        string
	thread        string
	nativeControl bool
	term          turnIntent
}

type turnIntent struct {
	selected   route
	pin        *route // A pointer to the zero route clears a pin.
	next       *routing.Classification
	escalation int
	context    string
}

// All state is owned by a single App Server connection and protected by adapter.mu.
type sessionStore struct {
	threads  map[string]*threadSession
	requests map[string]sessionRequest
	turns    map[string]turnIntent // At most one acknowledged routed turn per retained thread.
	clock    uint64
}

func (s *sessionStore) thread(id string) *threadSession {
	if id == "" || len(id) > 256 {
		return nil
	}
	if s.threads == nil {
		s.threads = make(map[string]*threadSession)
	}
	entry := s.threads[id]
	if entry == nil {
		if len(s.threads) >= sessionLimit {
			var oldest string
			for key, value := range s.threads {
				if oldest == "" || value.touched < s.threads[oldest].touched {
					oldest = key
				}
			}
			delete(s.turns, oldest)
			delete(s.requests, s.threads[oldest].queued)
			delete(s.threads, oldest)
		}
		entry = &threadSession{}
		s.threads[id] = entry
	}
	s.clock++
	entry.touched = s.clock
	return entry
}

func (s *sessionStore) remember(id string, req sessionRequest) bool {
	if len(id) > 260 || len(s.requests) >= sessionLimit {
		return false
	}
	if s.requests == nil {
		s.requests = make(map[string]sessionRequest)
	}
	if _, exists := s.requests[id]; exists {
		return false
	}
	s.requests[id] = req
	return true
}

func (a *adapter) session(id string) threadSession {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.sessions.threads[id]; s != nil {
		return *s
	}
	return threadSession{}
}

// Steering invalidates task context retained for the next routing decision.
func (a *adapter) discardContext(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions.threads[id]
	if s == nil {
		return
	}
	s.context, s.resumed = "", true
	if intent, ok := a.sessions.turns[id]; ok {
		intent.context = ""
		a.sessions.turns[id] = intent
	}
	if req, ok := a.sessions.requests[s.queued]; ok {
		req.term.context = ""
		a.sessions.requests[s.queued] = req
	}
}

func (a *adapter) trackThreadRequest(header envelope, line []byte) {
	switch header.Method {
	case "thread/start", "thread/resume", "thread/fork", "thread/settings/update":
	default:
		return
	}
	var frame struct{ Params object }
	if json.Unmarshal(line, &frame) != nil {
		return
	}
	req := sessionRequest{method: header.Method, thread: stringValue(frame.Params["threadId"]),
		nativeControl: turnNativeSelection(frame.Params)}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sessions.remember(string(header.ID), req)
}

func turnNativeSelection(params object) bool {
	top, nested := nativeSelections(params)
	return top != (route{}) || nested != (route{})
}

// A partial model or effort selection still counts as a native control.
func nativeSelections(params object) (route, route) {
	top := route{Model: stringValue(params["model"]), Effort: stringValue(params["effort"])}
	var mode struct {
		Settings struct {
			Model  string
			Effort string `json:"reasoning_effort"`
		}
	}
	if json.Unmarshal(params["collaborationMode"], &mode) != nil {
		return top, route{}
	}
	return top, route{Model: mode.Settings.Model, Effort: mode.Settings.Effort}
}

func (a *adapter) trackTurn(id, requestID string, intent turnIntent) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions.thread(id)
	if s == nil || s.queued != "" || s.active != "" {
		return false
	}
	if !a.sessions.remember(requestID, sessionRequest{method: "turn/start", thread: id, term: intent}) {
		return false
	}
	s.queued = requestID
	return true
}

type protocolSettings struct {
	Model     string
	Provider  string `json:"modelProvider"`
	Effort    string
	Reasoning string `json:"reasoningEffort"`
	Tier      string `json:"serviceTier"`
}

func (s *threadSession) observe(settings protocolSettings) {
	if settings.Provider != "" && settings.Provider != s.provider {
		s.routing = routing.Session{}
		s.requested, s.serviceTier = route{}, ""
		s.nativeControl = false
		s.context, s.composer = "", route{}
		s.provider = settings.Provider
	}
	s.serviceTier = settings.Tier
	effort := settings.Effort
	if effort == "" {
		effort = settings.Reasoning
	}
	current := route{Model: settings.Model, Effort: effort}
	if current.Valid() {
		s.routing.Current = current
	}
}

func (a *adapter) observeSession(line []byte) {
	var header envelope
	if json.Unmarshal(line, &header) != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if header.Method == "" {
		a.sessions.observeReply(string(header.ID), line)
		return
	}
	switch header.Method {
	case "thread/settings/updated", "thread/closed", "turn/started", "turn/completed":
	default:
		return
	}
	var frame struct {
		Params struct {
			ThreadID       string
			ThreadSettings protocolSettings
			Turn           struct{ ID, Status string }
		}
	}
	if json.Unmarshal(line, &frame) != nil {
		return
	}
	p := frame.Params
	s := a.sessions.threads[p.ThreadID]
	if s == nil {
		return
	}
	switch header.Method {
	case "thread/settings/updated":
		s.observe(p.ThreadSettings)
	case "thread/closed":
		delete(a.sessions.requests, s.queued)
		delete(a.sessions.turns, p.ThreadID)
		delete(a.sessions.threads, p.ThreadID)
	case "turn/started":
		if s.active == "" {
			s.active = p.Turn.ID
		}
	case "turn/completed":
		if s.active != p.Turn.ID || p.Turn.ID == "" {
			return
		}
		intent, exists := a.sessions.turns[p.ThreadID]
		if !exists && s.queued != "" {
			// A very short turn can finish before its RPC response is delivered.
			intent = a.sessions.requests[s.queued].term
			a.sessions.acceptTurn(s, intent)
			delete(a.sessions.requests, s.queued)
			s.queued = ""
		}
		if p.Turn.Status == "completed" && intent.next != nil {
			s.routing.Previous = intent.next
			s.routing.Escalation = intent.escalation
		}
		s.context = ""
		if p.Turn.Status == "completed" {
			s.context = intent.context
		}
		s.resumed = s.context == ""
		delete(a.sessions.turns, p.ThreadID)
		s.active = ""
	}
}

func (s *sessionStore) observeReply(id string, line []byte) {
	req, ok := s.requests[id]
	if !ok {
		return
	}
	delete(s.requests, id)
	var frame struct {
		Result *struct {
			protocolSettings
			Thread struct{ ID string }
			Turn   struct{ ID string }
		}
	}
	if json.Unmarshal(line, &frame) != nil {
		return
	}
	if req.method == "turn/start" {
		thread := s.threads[req.thread]
		if thread == nil || thread.queued != id {
			return
		}
		thread.queued = ""
		if frame.Result != nil && frame.Result.Turn.ID != "" {
			thread.active = frame.Result.Turn.ID
			s.acceptTurn(thread, req.term)
			if s.turns == nil {
				s.turns = make(map[string]turnIntent)
			}
			s.turns[req.thread] = req.term
		}
		return
	}
	if frame.Result == nil {
		return
	}
	if req.method == "thread/settings/update" {
		if thread := s.threads[req.thread]; thread != nil && req.nativeControl {
			thread.nativeControl = true
		}
		return
	}
	if thread := s.thread(frame.Result.Thread.ID); thread != nil {
		thread.observe(frame.Result.protocolSettings)
		thread.nativeControl = thread.nativeControl || req.nativeControl
		if req.method != "thread/start" {
			thread.context = ""
			thread.resumed = true
		}
		thread.composer = thread.routing.Current
	}
}

func (s *sessionStore) acceptTurn(thread *threadSession, intent turnIntent) {
	thread.requested = intent.selected
	if intent.pin != nil {
		thread.routing.Pin = *intent.pin
	}
}
