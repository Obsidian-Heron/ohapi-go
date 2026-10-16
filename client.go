// Package ohapi is a typed client for the ohapi machine API.
//
// It has no retries, no logging and no globals: a thin client does not decide retry policy.
// ChangeRequests.Wait is the one polling helper, and it is explicit.
package ohapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultAPIURL  = "https://ohapi.dev"
	defaultTimeout = 30 * time.Second
	// A defence against a hostile or broken server, not a product limit: far above any legitimate
	// pull (an environment of many 64 KB values).
	maxBodyBytes = 256 << 20
)

// ErrorCode names the class of a failure. It maps on the HTTP status, as the Node SDK does.
type ErrorCode string

const (
	CodeInvalid         ErrorCode = "invalid"
	CodeUnauthenticated ErrorCode = "unauthenticated"
	CodeForbidden       ErrorCode = "forbidden"
	CodeNotFound        ErrorCode = "not_found"
	CodeConflict        ErrorCode = "conflict"
	CodeUnprocessable   ErrorCode = "unprocessable"
	CodeRateLimited     ErrorCode = "rate_limited"
	CodeServer          ErrorCode = "server"
	CodeNetwork         ErrorCode = "network"
	CodeTimeout         ErrorCode = "timeout"
	CodeRejected        ErrorCode = "rejected"
)

// OhapiError is every error this package returns. Use errors.As to read it.
type OhapiError struct {
	Code    ErrorCode
	Message string
	// Status is the HTTP status, or 0 when no response was involved.
	Status int
	// RetryAfterSeconds is set when the server sent a valid Retry-After.
	RetryAfterSeconds *int
	// ChangeRequest is set on CodeRejected: the terminal request.
	ChangeRequest *ChangeRequest
	cause         error
}

func (e *OhapiError) Error() string { return "ohapi: " + string(e.Code) + ": " + e.Message }
func (e *OhapiError) Unwrap() error { return e.cause }

// Options configures New. Only Token is required.
type Options struct {
	Token string
	// APIURL defaults to https://ohapi.dev. Plain http:// is allowed for loopback only.
	APIURL string
	// HTTPClient is copied, and its CheckRedirect is replaced: a redirect is never followed.
	HTTPClient *http.Client
	// Timeout bounds one request. The default is 30 s.
	Timeout   time.Duration
	UserAgent string
}

// tokenBox holds the bearer. The Client keeps it behind a pointer so that fmt, which prints
// unexported fields of a struct that has no Stringer by reflection, shows an address and not the
// token for %v. The token is also held in a closure, not a string field: with a verb such as %s
// or %x, fmt reports a bad verb for the nested pointer and prints the pointed-to struct in full,
// and a func prints as an address only.
type tokenBox struct{ get func() string }

// Client talks to one ohapi server. It is safe for concurrent use.
type Client struct {
	apiURL    string
	secret    *tokenBox
	http      *http.Client
	timeout   time.Duration
	userAgent string

	Projects       *ProjectsService
	Environments   *EnvironmentsService
	Secrets        *SecretsService
	ChangeRequests *ChangeRequestsService
}

// New validates the options and returns a client.
func New(opts Options) (*Client, error) {
	if opts.Token == "" {
		return nil, invalid("token", "is required")
	}
	if strings.ContainsAny(opts.Token, "\r\n\x00") {
		return nil, invalid("token", "must not contain control characters")
	}
	raw := opts.APIURL
	if raw == "" {
		raw = defaultAPIURL
	}
	base, err := normalizeAPIURL(raw)
	if err != nil {
		return nil, err
	}
	hc := &http.Client{}
	if opts.HTTPClient != nil {
		copied := *opts.HTTPClient
		hc = &copied
	}
	// A 3xx is never followed: the bearer would go with it.
	// A client-level Timeout would surface as a network error. Fold it into the per-request
	// context deadline (the smaller wins) so it is classified as CodeTimeout.
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	if hc.Timeout > 0 && hc.Timeout < timeout {
		timeout = hc.Timeout
	}
	hc.Timeout = 0
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c := &Client{
		apiURL:    base,
		secret:    newTokenBox(opts.Token),
		http:      hc,
		timeout:   timeout,
		userAgent: opts.UserAgent,
	}
	if c.userAgent == "" {
		c.userAgent = "ohapi-sdk-go/" + Version
	}
	c.Projects = &ProjectsService{c}
	c.Environments = &EnvironmentsService{c}
	c.Secrets = &SecretsService{c}
	c.ChangeRequests = &ChangeRequestsService{c}
	return c, nil
}

func newTokenBox(token string) *tokenBox { return &tokenBox{get: func() string { return token }} }

// APIURL is the normalized server URL, without a trailing slash.
func (c *Client) APIURL() string { return c.apiURL }

// String, GoString and MarshalJSON never include the token. They have value receivers so a
// copied Client is covered too.
func (c Client) String() string   { return "ohapi.Client{apiURL: " + c.apiURL + "}" }
func (c Client) GoString() string { return c.String() }
func (c Client) MarshalJSON() ([]byte, error) {
	return json.Marshal(c.String())
}

// normalizeAPIURL keeps the origin and a sub-path. Plain http:// is for loopback only, and
// userinfo is refused: the same rule as the CLI's normalizeApiUrl.
func normalizeAPIURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", invalid("apiUrl", "is not a URL")
	}
	host := u.Hostname()
	host = strings.ToLower(host)
	loopback := host == "127.0.0.1" || host == "localhost" || host == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return "", invalid("apiUrl", "must be https:// (http:// is allowed only for loopback)")
	}
	if u.User != nil {
		return "", invalid("apiUrl", "must not carry credentials")
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(u.EscapedPath(), "/"), nil
}

func errorCodeFor(status int) ErrorCode {
	switch {
	case status == 401:
		return CodeUnauthenticated
	case status == 403:
		return CodeForbidden
	case status == 404:
		return CodeNotFound
	case status == 409:
		return CodeConflict
	case status == 422:
		return CodeUnprocessable
	case status == 429:
		return CodeRateLimited
	case status >= 400 && status < 500:
		return CodeInvalid
	}
	return CodeServer
}

type requestInput struct {
	method  string
	path    string
	query   url.Values
	headers map[string]string
	body    any
}

// do is the one place a request is made. A 202 is not an error: dual control answers a write
// with it, and the caller decides what that means. Everything else outside 2xx is an error.
func (c *Client) do(ctx context.Context, in requestInput) (int, json.RawMessage, error) {
	target := c.apiURL + in.path
	if len(in.query) > 0 {
		target += "?" + in.query.Encode()
	}
	var body io.Reader
	if in.body != nil {
		b, err := json.Marshal(in.body)
		if err != nil {
			return 0, nil, invalid("body", "cannot be encoded as JSON")
		}
		body = bytes.NewReader(b)
	}
	// The per-request timeout is a context, so a timeout and a caller cancel can be told apart.
	rctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	gaveUp := func() error {
		if ctx.Err() != nil {
			return &OhapiError{Code: CodeTimeout, Message: "Request was aborted", cause: ctx.Err()}
		}
		return &OhapiError{Code: CodeTimeout, Message: fmt.Sprintf("No response within %d ms", c.timeout.Milliseconds())}
	}

	req, err := http.NewRequestWithContext(rctx, in.method, target, body)
	if err != nil {
		return 0, nil, &OhapiError{Code: CodeInvalid, Message: "Could not build the request"}
	}
	req.Header.Set("authorization", "Bearer "+c.secret.get())
	req.Header.Set("user-agent", c.userAgent)
	req.Header.Set("accept", "application/json")
	if in.body != nil {
		req.Header.Set("content-type", "application/json")
	}
	for k, v := range in.headers {
		req.Header.Set(k, v)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		if rctx.Err() != nil {
			return 0, nil, gaveUp()
		}
		oe := &OhapiError{Code: CodeNetwork, Message: "Could not reach the ohapi server"}
		// A transport error can quote the request; do not carry one that quotes the token.
		if !strings.Contains(err.Error(), c.secret.get()) {
			oe.cause = err
		}
		return 0, nil, oe
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if readErr != nil && rctx.Err() != nil {
		return 0, nil, gaveUp()
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.StatusCode, raw, nil
	}
	// A 3xx is never followed and is never a JSON error: say the status and nothing else.
	text := "HTTP " + strconv.Itoa(resp.StatusCode)
	if resp.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			text = e.Error
		}
	}
	oe := &OhapiError{Code: errorCodeFor(resp.StatusCode), Message: text, Status: resp.StatusCode}
	if n, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("retry-after"))); err == nil && n >= 0 {
		oe.RetryAfterSeconds = &n
	}
	return resp.StatusCode, nil, oe
}

// get decodes a JSON body into out.
func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	_, raw, err := c.do(ctx, requestInput{method: "GET", path: path, query: query})
	if err != nil {
		return err
	}
	return decode(raw, out)
}

func decode(raw json.RawMessage, out any) error {
	if err := json.Unmarshal(raw, out); err != nil {
		return &OhapiError{Code: CodeServer, Message: "Response is not the expected JSON", cause: err}
	}
	return nil
}

// written builds a WriteResult by status, never by "ok": a 202 is a success status and nothing
// was written.
func written[T any](status int, raw json.RawMessage, key string) (WriteResult[T], error) {
	var res WriteResult[T]
	res.Key = key
	if status == http.StatusAccepted {
		var p struct {
			ChangeRequestID string `json:"changeRequestId"`
		}
		if err := decode(raw, &p); err != nil {
			return res, err
		}
		res.Pending = true
		res.ChangeRequestID = p.ChangeRequestID
		return res, nil
	}
	return res, decode(raw, &res.Value)
}

func pageQuery(p Page) url.Values {
	q := url.Values{}
	if p.Page != 0 {
		q.Set("page", strconv.Itoa(p.Page))
	}
	if p.PageSize != 0 {
		q.Set("pageSize", strconv.Itoa(p.PageSize))
	}
	return q
}

func isCode(err error, code ErrorCode) (*OhapiError, bool) {
	var oe *OhapiError
	if errors.As(err, &oe) && oe.Code == code {
		return oe, true
	}
	return nil, false
}

// Me reports who this key acts as. It writes no audit row.
func (c *Client) Me(ctx context.Context) (*Me, error) {
	var me Me
	if err := c.get(ctx, "/api/v1/me", nil, &me); err != nil {
		return nil, err
	}
	return &me, nil
}
