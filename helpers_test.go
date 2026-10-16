package ohapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

const (
	testToken   = "tok_unit_secret_value_123"
	projectID   = "cproject00000001"
	otherCuid   = "cchangereq000001"
	productionE = "production"
)

type recorded struct {
	Method string
	URI    string
	Path   string
	Query  string
	Header http.Header
	Body   string
}

// stub is an httptest server that records every request and answers from reply.
type stub struct {
	*httptest.Server
	mu    sync.Mutex
	reqs  []recorded
	reply func(r recorded, w http.ResponseWriter)
}

func newStub(t *testing.T, reply func(r recorded, w http.ResponseWriter)) *stub {
	t.Helper()
	s := &stub{reply: reply}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rec := recorded{Method: r.Method, URI: r.RequestURI, Path: r.URL.Path, Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: string(b)}
		s.mu.Lock()
		s.reqs = append(s.reqs, rec)
		s.mu.Unlock()
		s.reply(rec, w)
	}))
	t.Cleanup(s.Server.Close)
	return s
}

func (s *stub) requests() []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recorded(nil), s.reqs...)
}

func (s *stub) count() int { return len(s.requests()) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fixed(status int, v any) func(recorded, http.ResponseWriter) {
	return func(_ recorded, w http.ResponseWriter) { writeJSON(w, status, v) }
}
