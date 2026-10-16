package ohapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ohapi "github.com/Obsidian-Heron/ohapi-go"
)

func newClient(t *testing.T, s *stub, mutate ...func(*ohapi.Options)) *ohapi.Client {
	t.Helper()
	o := ohapi.Options{Token: testToken, APIURL: s.URL}
	for _, m := range mutate {
		m(&o)
	}
	c, err := ohapi.New(o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func wantCode(t *testing.T, err error, code ohapi.ErrorCode) *ohapi.OhapiError {
	t.Helper()
	var oe *ohapi.OhapiError
	if !errors.As(err, &oe) {
		t.Fatalf("want OhapiError %q, got %v", code, err)
	}
	if oe.Code != code {
		t.Fatalf("want code %q, got %q (%s)", code, oe.Code, oe.Message)
	}
	return oe
}

func TestNewRefusals(t *testing.T) {
	cases := map[string]ohapi.Options{
		"empty token":     {Token: ""},
		"newline token":   {Token: "a\nb"},
		"cr token":        {Token: "a\rb"},
		"nul token":       {Token: "a\x00b"},
		"plain http":      {Token: "t", APIURL: "http://example.com"},
		"userinfo":        {Token: "t", APIURL: "https://u:p@example.com"},
		"not a url":       {Token: "t", APIURL: "::nope"},
		"loopback suffix": {Token: "t", APIURL: "http://127.0.0.1.evil.example"},
		"no scheme":       {Token: "t", APIURL: "example.com"},
	}
	for name, o := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ohapi.New(o)
			wantCode(t, err, ohapi.CodeInvalid)
			if err != nil && strings.Contains(err.Error(), "a\nb") {
				t.Fatal("message must not echo the token")
			}
		})
	}
}

func TestNewNormalizesURL(t *testing.T) {
	ok := map[string]string{
		"https://ohapi.dev":              "ohapi.dev",
		"https://ohapi.dev///":           "ohapi.dev",
		"http://127.0.0.1:3000/":         "127.0.0.1:3000",
		"http://localhost:3000":          "localhost:3000",
		"http://[::1]:3000":              "[::1]:3000",
		"http://LOCALHOST:3000":          "LOCALHOST:3000",
		"http://127.0.0.1:3000":          "127.0.0.1:3000",
		"https://example.com/sub/path//": "example.com/sub/path",
	}
	for raw, host := range ok {
		c, err := ohapi.New(ohapi.Options{Token: "t", APIURL: raw})
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if !strings.HasSuffix(c.APIURL(), host) || strings.HasSuffix(c.APIURL(), "/") {
			t.Fatalf("%s -> %s", raw, c.APIURL())
		}
	}
	c, _ := ohapi.New(ohapi.Options{Token: "t"})
	if !strings.HasPrefix(c.String(), "ohapi.Client{") || c.APIURL() != "https://ohapi.dev" {
		t.Fatalf("default = %s", c.APIURL())
	}
}

func TestWireShapes(t *testing.T) {
	s := newStub(t, func(r recorded, w http.ResponseWriter) {
		switch {
		case r.Method == "GET" && r.Path == "/api/v1/secrets":
			writeJSON(w, 200, map[string]string{"A": "1"})
		case r.Method == "PATCH":
			writeJSON(w, 200, map[string]any{"key": "K", "updated": true})
		case r.Method == "DELETE":
			writeJSON(w, 200, map[string]any{"key": "K", "deleted": true})
		default:
			writeJSON(w, 200, map[string]any{"key": "K", "version": 3, "created": false})
		}
	})
	c := newClient(t, s)
	ctx := context.Background()

	if _, err := c.Secrets.Set(ctx, projectID, productionE, "K", ohapi.SecretWrite{Value: "v"}, ohapi.WriteOptions{ConfirmProduction: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Secrets.Create(ctx, projectID, "development", "K", ohapi.SecretWrite{Value: "v"}, ohapi.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	exp := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	if _, err := c.Secrets.Patch(ctx, projectID, "development", "K", ohapi.SecretPatch{ExpiresAt: ohapi.Set(exp), Note: ohapi.Clear[string]()}, ohapi.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Secrets.Delete(ctx, projectID, productionE, "K", ohapi.WriteOptions{ConfirmProduction: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Secrets.Pull(ctx, projectID, "development"); err != nil {
		t.Fatal(err)
	}
	r := s.requests()
	if len(r) != 5 {
		t.Fatalf("requests = %d", len(r))
	}
	set := r[0]
	if set.Method != "PUT" || set.Path != "/api/v1/secrets" || set.Header.Get("authorization") != "Bearer "+testToken ||
		set.Header.Get("x-project-id") != projectID || set.Header.Get("x-environment") != productionE ||
		set.Header.Get("x-confirm-production") != "true" || set.Header.Get("content-type") != "application/json" ||
		set.Header.Get("user-agent") != "ohapi-sdk-go/"+ohapi.Version || set.Body != `{"key":"K","value":"v"}` {
		t.Fatalf("set = %+v", set)
	}
	if r[1].Method != "POST" || r[1].Header.Get("x-confirm-production") != "" {
		t.Fatalf("create = %+v", r[1])
	}
	if r[2].Method != "PATCH" || r[2].Path != "/api/v1/projects/"+projectID+"/environments/development/secrets/K" ||
		r[2].Body != `{"expiresAt":"2027-01-02T03:04:05Z","note":null}` {
		t.Fatalf("patch = %+v", r[2])
	}
	if r[3].Method != "DELETE" || r[3].Path != "/api/v1/secrets" || r[3].Body != `{"key":"K"}` || r[3].Header.Get("x-confirm-production") != "true" {
		t.Fatalf("delete = %+v", r[3])
	}
	if r[4].Method != "GET" || r[4].Body != "" || r[4].Header.Get("content-type") != "" || r[4].Header.Get("x-environment") != "development" {
		t.Fatalf("pull = %+v", r[4])
	}
}

func TestReadEndpoints(t *testing.T) {
	s := newStub(t, func(r recorded, w http.ResponseWriter) {
		switch {
		case strings.HasSuffix(r.Path, "/value"):
			writeJSON(w, 200, map[string]any{"key": "K", "value": "secretv", "isReference": false, "resolved": true, "valueType": "STRING", "expiresAt": nil})
		case r.Path == "/api/v1/me":
			writeJSON(w, 200, map[string]any{"id": "u1", "email": "a@b.c", "name": nil, "isServiceAccount": false,
				"apiKey": map[string]any{"id": "k1", "name": "n", "expiresAt": nil, "oidcTrustId": nil}, "scope": nil})
		case r.Path == "/api/v1/projects":
			writeJSON(w, 200, map[string]any{"projects": []map[string]any{{"id": projectID, "name": "P", "slug": "p", "role": "ADMIN"}}})
		case strings.Contains(r.Path, "/secrets/"):
			writeJSON(w, 200, map[string]any{"id": "s1", "key": "K", "version": 2, "valueType": "STRING", "environment": "development", "projectId": projectID})
		default:
			writeJSON(w, 200, map[string]any{"id": projectID, "name": "P", "slug": "p", "organizationId": "o", "role": "ADMIN"})
		}
	})
	c := newClient(t, s)
	ctx := context.Background()
	me, err := c.Me(ctx)
	if err != nil || me.ID != "u1" || me.Scope != nil || me.APIKey.ID != "k1" {
		t.Fatalf("me = %+v %v", me, err)
	}
	ps, err := c.Projects.List(ctx)
	if err != nil || len(ps) != 1 || ps[0].ID != projectID {
		t.Fatalf("projects = %+v %v", ps, err)
	}
	p, err := c.Projects.Get(ctx, projectID)
	if err != nil || p.Slug != "p" {
		t.Fatalf("project = %+v %v", p, err)
	}
	m, err := c.Secrets.Get(ctx, projectID, "development", "K")
	if err != nil || m.Version != 2 {
		t.Fatalf("get = %+v %v", m, err)
	}
	v, err := c.Secrets.Value(ctx, projectID, "development", "K")
	if err != nil || v.Value != "secretv" || !v.Resolved {
		t.Fatalf("value = %+v %v", v, err)
	}
	last := s.requests()[len(s.requests())-1]
	if last.Path != "/api/v1/projects/"+projectID+"/environments/development/secrets/K/value" {
		t.Fatalf("value path = %s", last.Path)
	}
}

func TestValidationRefusesBeforeAnyRequest(t *testing.T) {
	s := newStub(t, fixed(200, map[string]any{}))
	c := newClient(t, s)
	ctx := context.Background()
	big := strings.Repeat("x", 65537)
	secretVal := "PRIVATE-CANARY"
	calls := map[string]func() error{
		"project id": func() error { _, err := c.Projects.Get(ctx, "../x"); return err },
		"env dotdot": func() error { _, err := c.Secrets.Get(ctx, projectID, "..", "K"); return err },
		"env upper":  func() error { _, err := c.Secrets.List(ctx, projectID, "Prod", ohapi.Page{}); return err },
		"env long":   func() error { _, err := c.Environments.Get(ctx, projectID, strings.Repeat("a", 65)); return err },
		"key slash":  func() error { _, err := c.Secrets.Value(ctx, projectID, "development", "A/B"); return err },
		"key empty": func() error {
			_, err := c.Secrets.Delete(ctx, projectID, "development", "", ohapi.WriteOptions{})
			return err
		},
		"key long": func() error {
			_, err := c.Secrets.Get(ctx, projectID, "development", "A"+strings.Repeat("b", 255))
			return err
		},
		"value too big": func() error {
			_, err := c.Secrets.Set(ctx, projectID, "development", "K", ohapi.SecretWrite{Value: big}, ohapi.WriteOptions{})
			return err
		},
		"create too big": func() error {
			_, err := c.Secrets.Create(ctx, projectID, "development", "K", ohapi.SecretWrite{Value: big}, ohapi.WriteOptions{})
			return err
		},
		"pull env":       func() error { _, err := c.Secrets.Pull(ctx, projectID, "a b"); return err },
		"change request": func() error { _, err := c.ChangeRequests.Get(ctx, "x/y"); return err },
		"wait bad id":    func() error { _, err := c.ChangeRequests.Wait(ctx, "..", ohapi.WaitOptions{}); return err },
		"canary in key": func() error {
			_, err := c.Secrets.Set(ctx, projectID, "development", secretVal, ohapi.SecretWrite{Value: "v"}, ohapi.WriteOptions{})
			return err
		},
	}
	for name, call := range calls {
		err := call()
		oe := wantCode(t, err, ohapi.CodeInvalid)
		if name == "value too big" && strings.Contains(oe.Message, "xxxx") {
			t.Fatal("message echoes the value")
		}
		if name == "canary in key" && strings.Contains(oe.Message, secretVal) {
			t.Fatal("message echoes the offending key")
		}
	}
	if s.count() != 0 {
		t.Fatalf("server saw %d requests", s.count())
	}
	// Boundary: exactly 64 KiB is allowed.
	if _, err := c.Secrets.Set(ctx, projectID, "development", "K", ohapi.SecretWrite{Value: strings.Repeat("x", 65536)}, ohapi.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestErrorMapping(t *testing.T) {
	table := map[int]ohapi.ErrorCode{
		400: ohapi.CodeInvalid, 401: ohapi.CodeUnauthenticated, 403: ohapi.CodeForbidden, 404: ohapi.CodeNotFound,
		409: ohapi.CodeConflict, 422: ohapi.CodeUnprocessable, 429: ohapi.CodeRateLimited, 418: ohapi.CodeInvalid,
		500: ohapi.CodeServer, 502: ohapi.CodeServer, 302: ohapi.CodeServer,
	}
	for status, code := range table {
		s := newStub(t, func(_ recorded, w http.ResponseWriter) {
			if status == 429 {
				w.Header().Set("retry-after", "7")
			}
			writeJSON(w, status, map[string]string{"error": "boom text"})
		})
		c := newClient(t, s)
		_, err := c.Me(context.Background())
		oe := wantCode(t, err, code)
		if oe.Status != status {
			t.Fatalf("%d: status %d", status, oe.Status)
		}
		if status >= 400 && status < 500 && oe.Message != "boom text" {
			t.Fatalf("%d: message %q", status, oe.Message)
		}
		if status == 302 && oe.Message != "HTTP 302" {
			t.Fatalf("302 message %q", oe.Message)
		}
		if status == 429 && (oe.RetryAfterSeconds == nil || *oe.RetryAfterSeconds != 7) {
			t.Fatalf("retry-after %v", oe.RetryAfterSeconds)
		}
		if status != 429 && oe.RetryAfterSeconds != nil {
			t.Fatalf("%d: unexpected retry-after", status)
		}
	}
	// A non-JSON 5xx body is "HTTP n"; a negative Retry-After is ignored.
	s := newStub(t, func(_ recorded, w http.ResponseWriter) {
		w.Header().Set("retry-after", "-3")
		w.WriteHeader(503)
		_, _ = w.Write([]byte("<html>upstream down</html>"))
	})
	_, err := newClient(t, s).Me(context.Background())
	oe := wantCode(t, err, ohapi.CodeServer)
	if oe.Message != "HTTP 503" || oe.RetryAfterSeconds != nil {
		t.Fatalf("%+v", oe)
	}
}

func TestNetworkError(t *testing.T) {
	s := newStub(t, fixed(200, map[string]any{}))
	c := newClient(t, s)
	s.Close()
	_, err := c.Me(context.Background())
	oe := wantCode(t, err, ohapi.CodeNetwork)
	if strings.Contains(err.Error(), testToken) || (oe.Unwrap() != nil && strings.Contains(oe.Unwrap().Error(), testToken)) {
		t.Fatal("error carries the token")
	}
}

func TestPendingIsDetectedByStatus(t *testing.T) {
	s := newStub(t, fixed(202, map[string]any{"changeRequestId": otherCuid, "status": "PENDING"}))
	c := newClient(t, s)
	ctx := context.Background()
	set, err := c.Secrets.Set(ctx, projectID, productionE, "K", ohapi.SecretWrite{Value: "v"}, ohapi.WriteOptions{ConfirmProduction: true})
	if err != nil || !set.Pending || set.ChangeRequestID != otherCuid || set.Key != "K" || set.Value.Version != 0 {
		t.Fatalf("%+v %v", set, err)
	}
	patch, err := c.Secrets.Patch(ctx, projectID, productionE, "K", ohapi.SecretPatch{Note: ohapi.Set("n")}, ohapi.WriteOptions{ConfirmProduction: true})
	if err != nil || !patch.Pending {
		t.Fatalf("%+v %v", patch, err)
	}
	del, err := c.Secrets.Delete(ctx, projectID, productionE, "K", ohapi.WriteOptions{ConfirmProduction: true})
	if err != nil || !del.Pending {
		t.Fatalf("%+v %v", del, err)
	}
	// A real write is not pending.
	s2 := newStub(t, fixed(200, map[string]any{"key": "K", "version": 2, "created": true, "id": "s1"}))
	ok, err := newClient(t, s2).Secrets.Set(ctx, projectID, "development", "K", ohapi.SecretWrite{Value: "v"}, ohapi.WriteOptions{})
	if err != nil || ok.Pending || ok.Value.Version != 2 || !ok.Value.Created || ok.Value.ID != "s1" {
		t.Fatalf("%+v %v", ok, err)
	}
}

func TestIteratePaginates(t *testing.T) {
	s := newStub(t, func(r recorded, w http.ResponseWriter) {
		page := map[string]int{"1": 0, "2": 2, "3": 4}[strings.TrimPrefix(strings.Split(r.Query, "&")[0], "page=")]
		keys := []string{"A", "B", "C", "D", "E"}
		end := page + 2
		if end > 5 {
			end = 5
		}
		data := []map[string]any{}
		for _, k := range keys[page:end] {
			data = append(data, map[string]any{"key": k})
		}
		writeJSON(w, 200, map[string]any{"data": data, "page": 1, "pageSize": 2, "total": 5, "totalPages": 3})
	})
	c := newClient(t, s)
	var got []string
	for m, err := range c.Secrets.Iterate(context.Background(), projectID, "development", 2) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, m.Key)
	}
	if strings.Join(got, "") != "ABCDE" || s.count() != 3 {
		t.Fatalf("got %v in %d requests", got, s.count())
	}
	if q := s.requests()[0].Query; q != "page=1&pageSize=2" {
		t.Fatalf("query = %s", q)
	}
	// A response with no page count must stop, not spin.
	bad := newStub(t, fixed(200, map[string]any{"data": []any{map[string]any{"id": "x"}}}))
	n := 0
	var last error
	for _, err := range newClient(t, bad).Environments.Iterate(context.Background(), projectID, 2) {
		n++
		last = err
		if n > 3 {
			t.Fatal("iterate spun")
		}
	}
	wantCode(t, last, ohapi.CodeServer)
}

func crReply(statuses ...string) func(recorded, http.ResponseWriter) {
	var n atomic.Int32
	return func(_ recorded, w http.ResponseWriter) {
		i := int(n.Add(1)) - 1
		if i >= len(statuses) {
			i = len(statuses) - 1
		}
		writeJSON(w, 200, map[string]any{"id": otherCuid, "status": statuses[i], "action": "UPDATE", "secretKey": "K"})
	}
}

func TestWait(t *testing.T) {
	fast := ohapi.WaitOptions{Interval: 5 * time.Millisecond, Timeout: 5 * time.Second}
	ctx := context.Background()

	s := newStub(t, crReply("PENDING", "PENDING", "APPLIED"))
	got, err := newClient(t, s).ChangeRequests.Wait(ctx, otherCuid, fast)
	if err != nil || got.Status != "APPLIED" || s.count() != 3 {
		t.Fatalf("%+v %v (%d polls)", got, err, s.count())
	}

	for _, terminal := range []string{"REJECTED", "CANCELLED"} {
		s := newStub(t, crReply("PENDING", terminal))
		_, err := newClient(t, s).ChangeRequests.Wait(ctx, otherCuid, fast)
		oe := wantCode(t, err, ohapi.CodeRejected)
		if oe.ChangeRequest == nil || string(oe.ChangeRequest.Status) != terminal {
			t.Fatalf("%s: %+v", terminal, oe.ChangeRequest)
		}
	}

	s = newStub(t, crReply("PENDING"))
	start := time.Now()
	_, err = newClient(t, s).ChangeRequests.Wait(ctx, otherCuid, ohapi.WaitOptions{Interval: 50 * time.Millisecond, Timeout: 300 * time.Millisecond})
	wantCode(t, err, ohapi.CodeTimeout)
	if time.Since(start) > 2*time.Second {
		t.Fatal("wait overran its timeout")
	}

	cctx, cancel := context.WithCancel(ctx)
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	_, err = newClient(t, s).ChangeRequests.Wait(cctx, otherCuid, ohapi.WaitOptions{Interval: time.Hour, Timeout: time.Hour})
	wantCode(t, err, ohapi.CodeTimeout)

	// Another error ends the wait at once.
	s = newStub(t, fixed(404, map[string]string{"error": "gone"}))
	_, err = newClient(t, s).ChangeRequests.Wait(ctx, otherCuid, fast)
	wantCode(t, err, ohapi.CodeNotFound)
	if s.count() != 1 {
		t.Fatalf("polled %d times", s.count())
	}
}

func TestWaitHonoursRetryAfter(t *testing.T) {
	var n atomic.Int32
	var stamps [3]time.Time
	s := newStub(t, func(_ recorded, w http.ResponseWriter) {
		i := n.Add(1) - 1
		if i < 3 {
			stamps[i] = time.Now()
		}
		if i == 0 {
			w.Header().Set("retry-after", "1")
			writeJSON(w, 429, map[string]string{"error": "slow down"})
			return
		}
		writeJSON(w, 200, map[string]any{"id": otherCuid, "status": "APPLIED"})
	})
	_, err := newClient(t, s).ChangeRequests.Wait(context.Background(), otherCuid, ohapi.WaitOptions{Interval: 10 * time.Millisecond, Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if gap := stamps[1].Sub(stamps[0]); gap < time.Second {
		t.Fatalf("next poll after %v, want >= 1s", gap)
	}
}

func TestRequestTimeout(t *testing.T) {
	release := make(chan struct{})
	s := newStub(t, func(_ recorded, _ http.ResponseWriter) { <-release })
	t.Cleanup(func() { close(release) })
	c := newClient(t, s, func(o *ohapi.Options) { o.Timeout = 100 * time.Millisecond })
	_, err := c.Me(context.Background())
	wantCode(t, err, ohapi.CodeTimeout)
}

func TestTokenNeverPrinted(t *testing.T) {
	c, _ := ohapi.New(ohapi.Options{Token: testToken})
	out := []string{
		c.String(), c.GoString(),
		strings.Join([]string{}, ""),
	}
	for _, f := range []string{"%v", "%+v", "%#v", "%s"} {
		out = append(out, sprintf(f, c), sprintf(f, *c), sprintf(f, struct{ c *ohapi.Client }{c}), sprintf(f, struct{ c ohapi.Client }{*c}))
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, string(b))
	b, _ = json.Marshal(map[string]any{"client": c})
	out = append(out, string(b))
	for _, s := range out {
		if strings.Contains(s, testToken) {
			t.Fatalf("token leaked: %s", s)
		}
	}
	if !strings.Contains(c.String(), "ohapi.Client{apiURL: https://ohapi.dev}") {
		t.Fatalf("String() = %s", c.String())
	}
}

func TestOhapiErrorUnwrap(t *testing.T) {
	s := newStub(t, fixed(404, map[string]string{"error": "no"}))
	_, err := newClient(t, s).Projects.Get(context.Background(), projectID)
	var oe *ohapi.OhapiError
	if !errors.As(err, &oe) || oe.Status != 404 {
		t.Fatalf("%v", err)
	}
}

func TestValueLimitCountsUTF16Units(t *testing.T) {
	s := newStub(t, fixed(200, map[string]any{"key": "K", "version": 1, "created": true}))
	c := newClient(t, s)
	ctx := context.Background()
	set := func(v string) error {
		_, err := c.Secrets.Set(ctx, projectID, "development", "K", ohapi.SecretWrite{Value: v}, ohapi.WriteOptions{})
		return err
	}
	// 30,000 CJK characters are 90,000 bytes but 30,000 UTF-16 units: the server accepts them.
	if err := set(strings.Repeat("\u4e16", 30000)); err != nil {
		t.Fatalf("30,000 CJK characters refused: %v", err)
	}
	// 32,768 astral characters are 65,536 units: accepted; one more is 65,538: refused.
	if err := set(strings.Repeat("\U0001F600", 32768)); err != nil {
		t.Fatalf("65,536 units refused: %v", err)
	}
	wantCode(t, set(strings.Repeat("\U0001F600", 32769)), ohapi.CodeInvalid)
	// Invalid UTF-8 is refused: JSON encoding would turn it into U+FFFD and store a different secret.
	before := s.count()
	err := set("a\xffb")
	oe := wantCode(t, err, ohapi.CodeInvalid)
	if strings.Contains(oe.Message, "a") && strings.Contains(oe.Message, "\xff") {
		t.Fatal("message echoes the value")
	}
	if s.count() != before {
		t.Fatal("a request was sent")
	}
}

func TestHTTPClientTimeoutIsClassifiedAsTimeout(t *testing.T) {
	release := make(chan struct{})
	s := newStub(t, func(_ recorded, _ http.ResponseWriter) { <-release })
	t.Cleanup(func() { close(release) })
	c := newClient(t, s, func(o *ohapi.Options) { o.HTTPClient = &http.Client{Timeout: 100 * time.Millisecond} })
	_, err := c.Me(context.Background())
	wantCode(t, err, ohapi.CodeTimeout)
}

func TestPageValuesSentWhenSet(t *testing.T) {
	s := newStub(t, fixed(200, map[string]any{"data": []any{}, "totalPages": 0}))
	c := newClient(t, s)
	_, _ = c.Secrets.List(context.Background(), projectID, "development", ohapi.Page{Page: -1, PageSize: -5})
	if q := s.requests()[0].Query; q != "page=-1&pageSize=-5" {
		t.Fatalf("query = %q", q)
	}
}

func TestHugeRetryAfterDoesNotOverflow(t *testing.T) {
	s := newStub(t, func(_ recorded, w http.ResponseWriter) {
		w.Header().Set("retry-after", "9000000000000")
		writeJSON(w, 429, map[string]string{"error": "slow"})
	})
	start := time.Now()
	_, err := newClient(t, s).ChangeRequests.Wait(context.Background(), otherCuid, ohapi.WaitOptions{Interval: 10 * time.Millisecond, Timeout: 300 * time.Millisecond})
	wantCode(t, err, ohapi.CodeTimeout)
	if time.Since(start) > 2*time.Second {
		t.Fatal("overran the wait timeout")
	}
}
