package ohapi

import (
	"context"
	"iter"
	"net/http"
)

type SecretsService struct{ c *Client }

func confirmHeader(h map[string]string, o WriteOptions) map[string]string {
	if o.ConfirmProduction {
		h["x-confirm-production"] = "true"
	}
	return h
}

// List returns metadata only. It writes no audit row.
func (s *SecretsService) List(ctx context.Context, projectID, environment string, page Page) (*Collection[SecretMetadata], error) {
	p, err := envPath(projectID, environment)
	if err != nil {
		return nil, err
	}
	var col Collection[SecretMetadata]
	if err := s.c.get(ctx, p+"/secrets", pageQuery(page), &col); err != nil {
		return nil, err
	}
	return &col, nil
}

// Iterate yields the metadata of every secret, page by page. The first error ends the sequence.
func (s *SecretsService) Iterate(ctx context.Context, projectID, environment string, pageSize int) iter.Seq2[SecretMetadata, error] {
	return walk(func(page int) (*Collection[SecretMetadata], error) {
		return s.List(ctx, projectID, environment, Page{Page: page, PageSize: pageSize})
	})
}

// Get returns one secret's metadata. It has no value and writes no audit row. Version is the
// drift signal.
func (s *SecretsService) Get(ctx context.Context, projectID, environment, key string) (*SecretMetadata, error) {
	p, err := secretPath(projectID, environment, key)
	if err != nil {
		return nil, err
	}
	var m SecretMetadata
	if err := s.c.get(ctx, p, nil, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// Value returns the plaintext value. It writes a READ audit row that names the key, on every
// call. Prefer Get when you only need to know that the secret exists or changed.
func (s *SecretsService) Value(ctx context.Context, projectID, environment, key string) (*SecretValue, error) {
	p, err := secretPath(projectID, environment, key)
	if err != nil {
		return nil, err
	}
	var v SecretValue
	if err := s.c.get(ctx, p+"/value", nil, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// Set creates or updates a secret (PUT). Check Pending before you read Value.
func (s *SecretsService) Set(ctx context.Context, projectID, environment, key string, body SecretWrite, opts WriteOptions) (WriteResult[SecretWritten], error) {
	return s.write(ctx, http.MethodPut, projectID, environment, key, body, opts)
}

// Create creates a secret (POST). An existing key is CodeConflict.
func (s *SecretsService) Create(ctx context.Context, projectID, environment, key string, body SecretWrite, opts WriteOptions) (WriteResult[SecretWritten], error) {
	return s.write(ctx, http.MethodPost, projectID, environment, key, body, opts)
}

func (s *SecretsService) write(ctx context.Context, method, projectID, environment, key string, body SecretWrite, opts WriteOptions) (WriteResult[SecretWritten], error) {
	var none WriteResult[SecretWritten]
	h, err := targetHeaders(projectID, environment)
	if err != nil {
		return none, err
	}
	if err := checkKey(key); err != nil {
		return none, err
	}
	if err := checkValue(body.Value); err != nil {
		return none, err
	}
	// The key is a path argument, not a field of SecretWrite, so a body cannot replace it.
	payload := struct {
		Key string `json:"key"`
		SecretWrite
	}{Key: key, SecretWrite: body}
	status, raw, err := s.c.do(ctx, requestInput{method: method, path: "/api/v1/secrets", headers: confirmHeader(h, opts), body: payload})
	if err != nil {
		return none, err
	}
	return written[SecretWritten](status, raw, key)
}

// Patch changes dates and the format regex. It never appends a version.
func (s *SecretsService) Patch(ctx context.Context, projectID, environment, key string, body SecretPatch, opts WriteOptions) (WriteResult[SecretPatched], error) {
	var none WriteResult[SecretPatched]
	p, err := secretPath(projectID, environment, key)
	if err != nil {
		return none, err
	}
	status, raw, err := s.c.do(ctx, requestInput{method: http.MethodPatch, path: p, headers: confirmHeader(map[string]string{}, opts), body: body})
	if err != nil {
		return none, err
	}
	return written[SecretPatched](status, raw, key)
}

// Delete removes a secret. A key that does not exist is CodeNotFound.
func (s *SecretsService) Delete(ctx context.Context, projectID, environment, key string, opts WriteOptions) (WriteResult[SecretDeleted], error) {
	var none WriteResult[SecretDeleted]
	h, err := targetHeaders(projectID, environment)
	if err != nil {
		return none, err
	}
	if err := checkKey(key); err != nil {
		return none, err
	}
	status, raw, err := s.c.do(ctx, requestInput{method: http.MethodDelete, path: "/api/v1/secrets", headers: confirmHeader(h, opts), body: map[string]string{"key": key}})
	if err != nil {
		return none, err
	}
	return written[SecretDeleted](status, raw, key)
}

// Pull returns the whole environment as {KEY: VALUE}, expired keys omitted. It writes one READ
// audit row for the environment. Use it at boot; do not call it to check a key.
func (s *SecretsService) Pull(ctx context.Context, projectID, environment string) (map[string]string, error) {
	h, err := targetHeaders(projectID, environment)
	if err != nil {
		return nil, err
	}
	_, raw, err := s.c.do(ctx, requestInput{method: http.MethodGet, path: "/api/v1/secrets", headers: h})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if err := decode(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}
