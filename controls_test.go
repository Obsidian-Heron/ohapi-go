package ohapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ohapi "github.com/Obsidian-Heron/ohapi-go"
)

func sprintf(f string, a ...any) string { return fmt.Sprintf(f, a...) }

// Each control runs the naive implementation and asserts it breaks, so a green suite cannot be
// a suite that tests nothing.

// naiveClient treats any 2xx as success, concatenates paths, follows redirects, holds the token
// in a plain unexported string with no Stringer, and has no timeout.
type naiveClient struct {
	base  string
	token string
	hc    *http.Client
}

func (n naiveClient) do(method, url string, body any) (int, []byte, error) {
	var rdr *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("authorization", "Bearer "+n.token)
	resp, err := n.hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.Bytes(), nil
}

func (n naiveClient) set(key string) (ohapi.SecretWritten, int) {
	status, b, _ := n.do("PUT", n.base+"/api/v1/secrets", map[string]string{"key": key, "value": "v"})
	var w ohapi.SecretWritten
	_ = json.Unmarshal(b, &w)
	return w, status
}

// C-A3-1: a 202 read as a write.
func TestControlA3_1_PendingAsSuccess(t *testing.T) {
	s := newStub(t, fixed(202, map[string]any{"changeRequestId": otherCuid}))
	naive := naiveClient{base: s.URL, token: testToken, hc: &http.Client{}}
	w, status := naive.set("K")
	if status != 202 || w.Version != 0 || w.Key != "" {
		t.Fatalf("control did not model a swallowed 202: %+v status %d", w, status)
	}
	// The naive client reports a "written" result with no version; the real one says Pending.
	c := newClient(t, s)
	res, err := c.Secrets.Set(context.Background(), projectID, productionE, "K", ohapi.SecretWrite{Value: "v"}, ohapi.WriteOptions{ConfirmProduction: true})
	if err != nil || !res.Pending || res.ChangeRequestID != otherCuid {
		t.Fatalf("real client: %+v %v", res, err)
	}
}

// C-A3-2: path concatenation lets ".." address another endpoint. A ServeMux observes the misroute:
// it redirects the dot segment to the cleaned path, which the naive client follows.
func TestControlA3_2_PathConcatenation(t *testing.T) {
	var reached atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/projects/{id}/secrets", func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		writeJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 404, map[string]string{"error": "no"}) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	naive := naiveClient{base: srv.URL, token: testToken, hc: &http.Client{}}
	naive.do("GET", fmt.Sprintf("%s/api/v1/projects/%s/environments/%s/secrets", srv.URL, projectID, ".."), nil)
	if reached.Load() != 1 {
		t.Fatal("the naive request did not reach the project-level secrets endpoint")
	}
	reached.Store(0)
	c, _ := ohapi.New(ohapi.Options{Token: testToken, APIURL: srv.URL})
	_, err := c.Secrets.List(context.Background(), projectID, "..", ohapi.Page{})
	wantCode(t, err, ohapi.CodeInvalid)
	if reached.Load() != 0 {
		t.Fatal("the real client reached an endpoint for ..")
	}
}

// C-A3-6: plain JSON encoding replaces invalid UTF-8, so a stored secret would differ.
func TestControlA3_6_InvalidUTF8(t *testing.T) {
	b, _ := json.Marshal("a\xffb")
	if !strings.Contains(string(b), "\ufffd") {
		t.Fatalf("control: json.Marshal should replace the invalid byte: %s", b)
	}
}

// C-A3-3: a redirect followed with the bearer attached.
func TestControlA3_3_RedirectFollowed(t *testing.T) {
	second := newStub(t, fixed(200, map[string]any{}))
	first := newStub(t, func(_ recorded, w http.ResponseWriter) {
		w.Header().Set("location", second.URL+"/")
		w.WriteHeader(302)
	})
	naive := naiveClient{base: first.URL, token: testToken, hc: &http.Client{}}
	naive.do("GET", first.URL+"/api/v1/me", nil)
	r := second.requests()
	if len(r) != 1 || r[0].Header.Get("authorization") != "Bearer "+testToken {
		t.Fatalf("the naive client did not deliver the bearer to the second server: %+v", r)
	}

	second2 := newStub(t, fixed(200, map[string]any{}))
	first2 := newStub(t, func(_ recorded, w http.ResponseWriter) {
		w.Header().Set("location", second2.URL+"/")
		w.WriteHeader(302)
	})
	_, err := newClient(t, first2).Me(context.Background())
	oe := wantCode(t, err, ohapi.CodeServer)
	if oe.Message != "HTTP 302" {
		t.Fatalf("message %q", oe.Message)
	}
	if second2.count() != 0 {
		t.Fatal("the real client followed the redirect")
	}
}

type tokenHolder struct{ token string }

// C-A3-4: the token in fmt output.
func TestControlA3_4_TokenInFormat(t *testing.T) {
	naive := naiveClient{base: "https://ohapi.dev", token: testToken, hc: &http.Client{}}
	if !strings.Contains(sprintf("%+v", naive), testToken) {
		t.Fatal("control: the naive client printed with plus-v should show the token")
	}
	if !strings.Contains(sprintf("%+v", struct{ c naiveClient }{naive}), testToken) {
		t.Fatal("control: the naive client in an unexported field should show the token")
	}
	if !strings.Contains(sprintf("%+v", struct{ c *tokenHolder }{&tokenHolder{testToken}}), "0x") {
		// A bare pointer prints an address: this is why the real client hides behind one.
		t.Fatal("control: nested pointers print as addresses")
	}
	if !strings.Contains(sprintf("%+v", struct{ c tokenHolder }{tokenHolder{testToken}}), testToken) {
		t.Fatal("control: a nested value prints its fields")
	}

	// With a verb other than %v, fmt prints a nested pointer's struct in full. A pointer alone is
	// not enough, so the real client keeps the token in a closure.
	verbS := "%s"
	if !strings.Contains(sprintf(verbS, struct{ c *tokenHolder }{&tokenHolder{testToken}}), testToken) {
		t.Fatal("control: a pointer to a struct with a string field leaks under the s verb")
	}

	real, _ := ohapi.New(ohapi.Options{Token: testToken})
	for _, got := range []string{
		sprintf("%+v %#v %v", real, real, real),
		sprintf("%+v", struct{ c *ohapi.Client }{real}),
		sprintf("%+v", struct{ c ohapi.Client }{*real}),
		sprintf("%#v", struct{ c ohapi.Client }{*real}),
	} {
		if strings.Contains(got, testToken) {
			t.Fatalf("real client leaked the token: %s", got)
		}
	}
	for _, verb := range []string{"%s", "%x", "%q", "%d"} {
		for _, operand := range []any{struct{ c *ohapi.Client }{real}, struct{ c ohapi.Client }{*real}} {
			if got := sprintf(verb, operand); strings.Contains(got, testToken) {
				t.Fatalf("real client leaked the token under %s: %s", verb, got)
			}
		}
	}
	b, err := json.Marshal(real)
	if err != nil || strings.Contains(string(b), testToken) {
		t.Fatalf("json: %s %v", b, err)
	}
}

// C-A3-5: no timeout means blocked forever.
func TestControlA3_5_NoTimeout(t *testing.T) {
	release := make(chan struct{})
	s := newStub(t, func(_ recorded, _ http.ResponseWriter) { <-release })
	t.Cleanup(func() { close(release) })

	done := make(chan struct{})
	go func() {
		naiveClient{base: s.URL, token: testToken, hc: &http.Client{}}.do("GET", s.URL+"/api/v1/me", nil)
		close(done)
	}()

	c := newClient(t, s, func(o *ohapi.Options) { o.Timeout = 150 * time.Millisecond })
	_, err := c.Me(context.Background())
	wantCode(t, err, ohapi.CodeTimeout)
	select {
	case <-done:
		t.Fatal("the naive client returned; the control does not model a hang")
	default:
	}
}
