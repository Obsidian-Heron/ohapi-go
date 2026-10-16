package ohapi_test

// Integration scenarios 1 to 8 of the A3 spec, driven from Go alone as far as they can be.
//
// SAFETY: these tests run only when OHAPI_SDK_INTEGRATION=1 is set AND OHAPI_API_URL names a
// loopback host (127.0.0.1, localhost or [::1]). A developer's real OHAPI_TOKEN in the
// environment must never reach a real server.
//
// The driver (`npm run verify:sdk-go`) supplies:
//
//	OHAPI_API_URL, OHAPI_TOKEN     required
//	OHAPI_PROJECT_ID               a project the token reaches, with environments development and production
//	OHAPI_DUAL_CONTROL_PROJECT_ID  a project whose organization has dual control on, with a production environment
//	OHAPI_FOREIGN_PROJECT_ID       a project in an organization the token cannot reach
//	OHAPI_VIEWER_TOKEN             a VIEWER key for the same project
//	OHAPI_REVOKED_TOKEN            a key that no longer exists
//	OHAPI_DC_APPROVE_KEY           secret key the harness approves after the second poll
//	OHAPI_DC_REJECT_KEY            secret key the harness rejects after the second poll
//	OHAPI_DC_429_KEY               secret key whose first poll answers 429 Retry-After: 2, then is approved
//
// The three key names are mapped by the driver to the harness hooks (SDK_DC_APPROVE, SDK_DC_REJECT,
// SDK_DC_429). A step whose variable is missing is skipped.
//
// Scenario 3's audit-row counts and scenario 8's wire comparison are asserted by the TypeScript
// driver, which owns the harness and the recorded requests.

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	ohapi "github.com/Obsidian-Heron/ohapi-go"
)

func integrationClient(t *testing.T, token string) *ohapi.Client {
	t.Helper()
	apiURL := os.Getenv("OHAPI_API_URL")
	if os.Getenv("OHAPI_SDK_INTEGRATION") != "1" {
		t.Skip("OHAPI_SDK_INTEGRATION=1 is not set")
	}
	if apiURL == "" || os.Getenv("OHAPI_TOKEN") == "" {
		t.Skip("OHAPI_API_URL and OHAPI_TOKEN are not set")
	}
	u, err := url.Parse(apiURL)
	if err != nil {
		t.Fatalf("OHAPI_API_URL: %v", err)
	}
	if h := strings.ToLower(u.Hostname()); h != "127.0.0.1" && h != "localhost" && h != "::1" {
		t.Skipf("OHAPI_API_URL host %q is not loopback: refusing to send a key to it", u.Hostname())
	}
	if token == "" {
		token = os.Getenv("OHAPI_TOKEN")
	}
	c, err := ohapi.New(ohapi.Options{Token: token, APIURL: apiURL})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func envOrSkip(t *testing.T, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Skipf("%s is not set", name)
	}
	return v
}

func TestIntegration1_MeAndProjects(t *testing.T) {
	c := integrationClient(t, "")
	ctx := context.Background()
	me, err := c.Me(ctx)
	if err != nil || me.ID == "" {
		t.Fatalf("me = %+v %v", me, err)
	}
	pid := envOrSkip(t, "OHAPI_PROJECT_ID")
	list, err := c.Projects.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range list {
		found = found || p.ID == pid
	}
	if !found {
		t.Fatalf("project %s not in %d projects", pid, len(list))
	}
	if other := os.Getenv("OHAPI_FOREIGN_PROJECT_ID"); other != "" {
		_, err := c.Projects.Get(ctx, other)
		wantCode(t, err, ohapi.CodeNotFound)
	}
}

func TestIntegration2to4_SecretLifecycle(t *testing.T) {
	c := integrationClient(t, "")
	ctx := context.Background()
	pid := envOrSkip(t, "OHAPI_PROJECT_ID")
	const env, key = "development", "GO_SDK_LIFECYCLE"
	t.Cleanup(func() { _, _ = c.Secrets.Delete(ctx, pid, env, key, ohapi.WriteOptions{}) })
	_, _ = c.Secrets.Delete(ctx, pid, env, key, ohapi.WriteOptions{})

	first, err := c.Secrets.Set(ctx, pid, env, key, ohapi.SecretWrite{Value: "one"}, ohapi.WriteOptions{})
	if err != nil || first.Pending || first.Value.Version != 1 || !first.Value.Created {
		t.Fatalf("first = %+v %v", first, err)
	}
	second, err := c.Secrets.Set(ctx, pid, env, key, ohapi.SecretWrite{Value: "two"}, ohapi.WriteOptions{})
	if err != nil || second.Pending || second.Value.Version != 2 || second.Value.Created {
		t.Fatalf("second = %+v %v", second, err)
	}
	meta, err := c.Secrets.Get(ctx, pid, env, key)
	if err != nil || meta.Version != 2 {
		t.Fatalf("get = %+v %v", meta, err)
	}
	if _, err := c.Secrets.Patch(ctx, pid, env, key, ohapi.SecretPatch{ExpiresAt: ohapi.Set(time.Now().Add(48 * time.Hour))}, ohapi.WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	meta, err = c.Secrets.Get(ctx, pid, env, key)
	if err != nil || meta.Version != 2 || meta.ExpiresAt == nil {
		t.Fatalf("after patch = %+v %v (the version must not move)", meta, err)
	}

	// Scenario 3: value and pull.
	v, err := c.Secrets.Value(ctx, pid, env, key)
	if err != nil || v.Value != "two" {
		t.Fatalf("value = %+v %v", v, err)
	}
	pulled, err := c.Secrets.Pull(ctx, pid, env)
	if err != nil || pulled[key] != "two" {
		t.Fatalf("pull = %v %v", pulled, err)
	}
	if _, err := c.Secrets.List(ctx, pid, env, ohapi.Page{}); err != nil {
		t.Fatal(err)
	}

	// Scenario 4: conflict, delete, delete again.
	_, err = c.Secrets.Create(ctx, pid, env, key, ohapi.SecretWrite{Value: "x"}, ohapi.WriteOptions{})
	wantCode(t, err, ohapi.CodeConflict)
	del, err := c.Secrets.Delete(ctx, pid, env, key, ohapi.WriteOptions{})
	if err != nil || del.Pending || !del.Value.Deleted {
		t.Fatalf("delete = %+v %v", del, err)
	}
	_, err = c.Secrets.Delete(ctx, pid, env, key, ohapi.WriteOptions{})
	wantCode(t, err, ohapi.CodeNotFound)
}

func TestIntegration5_DualControl(t *testing.T) {
	c := integrationClient(t, "")
	ctx := context.Background()
	pid := envOrSkip(t, "OHAPI_DUAL_CONTROL_PROJECT_ID")
	const env = "production"

	_, err := c.Secrets.Set(ctx, pid, env, "GO_SDK_DC_NOCONFIRM", ohapi.SecretWrite{Value: "v"}, ohapi.WriteOptions{})
	wantCode(t, err, ohapi.CodeUnprocessable)

	pend := func(key string) string {
		res, err := c.Secrets.Set(ctx, pid, env, key, ohapi.SecretWrite{Value: "v"}, ohapi.WriteOptions{ConfirmProduction: true})
		if err != nil || !res.Pending || res.ChangeRequestID == "" {
			t.Fatalf("pending = %+v %v", res, err)
		}
		return res.ChangeRequestID
	}
	fast := ohapi.WaitOptions{Interval: 200 * time.Millisecond, Timeout: 30 * time.Second}

	// Nobody resolves this one: Get shows PENDING, a 1 s timeout and a cancelled context both give CodeTimeout.
	id := pend("GO_SDK_DC_TIMEOUT")
	cr, err := c.ChangeRequests.Get(ctx, id)
	if err != nil || cr.Status != ohapi.StatusPending {
		t.Fatalf("get = %+v %v", cr, err)
	}
	_, err = c.ChangeRequests.Wait(ctx, id, ohapi.WaitOptions{Interval: 200 * time.Millisecond, Timeout: time.Second})
	wantCode(t, err, ohapi.CodeTimeout)
	cctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	_, err = c.ChangeRequests.Wait(cctx, id, ohapi.WaitOptions{Interval: 100 * time.Millisecond, Timeout: time.Minute})
	wantCode(t, err, ohapi.CodeTimeout)

	if key := os.Getenv("OHAPI_DC_APPROVE_KEY"); key != "" {
		applied, err := c.ChangeRequests.Wait(ctx, pend(key), fast)
		if err != nil || applied.Status != ohapi.StatusApplied {
			t.Fatalf("applied = %+v %v", applied, err)
		}
	}
	if key := os.Getenv("OHAPI_DC_REJECT_KEY"); key != "" {
		_, err := c.ChangeRequests.Wait(ctx, pend(key), fast)
		oe := wantCode(t, err, ohapi.CodeRejected)
		if oe.ChangeRequest == nil || oe.ChangeRequest.Status != ohapi.StatusRejected {
			t.Fatalf("rejected request = %+v", oe.ChangeRequest)
		}
	}
	if key := os.Getenv("OHAPI_DC_429_KEY"); key != "" {
		// The first poll answers 429 Retry-After: 2, so the whole wait takes at least 2 s.
		id := pend(key)
		start := time.Now()
		if _, err := c.ChangeRequests.Wait(ctx, id, ohapi.WaitOptions{Interval: 100 * time.Millisecond, Timeout: 30 * time.Second}); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took < 2*time.Second {
			t.Fatalf("wait took %v after a 429 with Retry-After: 2", took)
		}
	}
}

func TestIntegration6_KeysAndRoles(t *testing.T) {
	pid := envOrSkip(t, "OHAPI_PROJECT_ID")
	ctx := context.Background()
	if tok := os.Getenv("OHAPI_VIEWER_TOKEN"); tok != "" {
		_, err := integrationClient(t, tok).Secrets.Set(ctx, pid, "development", "GO_SDK_VIEWER", ohapi.SecretWrite{Value: "v"}, ohapi.WriteOptions{})
		wantCode(t, err, ohapi.CodeForbidden)
	}
	if tok := os.Getenv("OHAPI_REVOKED_TOKEN"); tok != "" {
		_, err := integrationClient(t, tok).Me(ctx)
		wantCode(t, err, ohapi.CodeUnauthenticated)
	}
	// The 429 Retry-After spacing is driven in scenario 5 (OHAPI_DC_429_KEY) and against a stub in TestWaitHonoursRetryAfter.
}

func TestIntegration7_Pagination(t *testing.T) {
	c := integrationClient(t, "")
	ctx := context.Background()
	pid := envOrSkip(t, "OHAPI_PROJECT_ID")
	const env = "development"
	keys := []string{"GO_SDK_PAGE_A", "GO_SDK_PAGE_B", "GO_SDK_PAGE_C", "GO_SDK_PAGE_D", "GO_SDK_PAGE_E"}
	t.Cleanup(func() {
		for _, k := range keys {
			_, _ = c.Secrets.Delete(ctx, pid, env, k, ohapi.WriteOptions{})
		}
	})
	for _, k := range keys {
		if _, err := c.Secrets.Set(ctx, pid, env, k, ohapi.SecretWrite{Value: "v"}, ohapi.WriteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]int{}
	var order []string
	for m, err := range c.Secrets.Iterate(ctx, pid, env, 2) {
		if err != nil {
			t.Fatal(err)
		}
		seen[m.Key]++
		order = append(order, m.Key)
	}
	for _, k := range keys {
		if seen[k] != 1 {
			t.Fatalf("%s seen %d times in %v", k, seen[k], order)
		}
	}
}
