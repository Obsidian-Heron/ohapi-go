package ohapi

import (
	"encoding/json"
	"time"
)

// Response types mirror `sdk/src/types.ts` and the bodies in `src/lib/api/*`. A field the server
// adds later is ignored, which is the additive contract. Timestamps stay strings, as on the wire.

type Role string
type ValueType string
type ChangeRequestStatus string

const (
	StatusPending   ChangeRequestStatus = "PENDING"
	StatusApplied   ChangeRequestStatus = "APPLIED"
	StatusRejected  ChangeRequestStatus = "REJECTED"
	StatusCancelled ChangeRequestStatus = "CANCELLED"
)

type Scope struct {
	ProjectID    *string  `json:"projectId"`
	Environments []string `json:"environments"`
	Access       string   `json:"access"`
}

type APIKeyInfo struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	ExpiresAt   *string `json:"expiresAt"`
	OidcTrustID *string `json:"oidcTrustId"`
}

type Me struct {
	ID               string     `json:"id"`
	Email            *string    `json:"email"`
	Name             *string    `json:"name"`
	IsServiceAccount bool       `json:"isServiceAccount"`
	APIKey           APIKeyInfo `json:"apiKey"`
	Scope            *Scope     `json:"scope"`
}

type Collection[T any] struct {
	Data       []T `json:"data"`
	Page       int `json:"page"`
	PageSize   int `json:"pageSize"`
	Total      int `json:"total"`
	TotalPages int `json:"totalPages"`
}

// Page selects one page of a collection. Zero values are left to the server defaults.
type Page struct {
	Page     int
	PageSize int
}

type NamedID struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Organization struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// ProjectSummary is one row of `GET /api/v1/projects` (the frozen shape, unwrapped).
type ProjectSummary struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Slug         string       `json:"slug"`
	Organization Organization `json:"organization"`
	Role         Role         `json:"role"`
	CreatedAt    string       `json:"createdAt"`
	Environments []NamedID    `json:"environments"`
}

type Project struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Slug           string    `json:"slug"`
	OrganizationID string    `json:"organizationId"`
	Role           Role      `json:"role"`
	Environments   []NamedID `json:"environments"`
	CreatedAt      string    `json:"createdAt"`
	UpdatedAt      string    `json:"updatedAt"`
}

type EnvironmentSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	SecretCount int    `json:"secretCount"`
	CreatedAt   string `json:"createdAt"`
}

type Environment struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ProjectID   string `json:"projectId"`
	SecretCount int    `json:"secretCount"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

// SecretMetadata has no value, and reading it writes no audit row.
type SecretMetadata struct {
	ID  string `json:"id"`
	Key string `json:"key"`
	// Version bumps once per value change and never for a metadata change: the drift signal.
	Version       int       `json:"version"`
	ValueType     ValueType `json:"valueType"`
	FormatRegex   *string   `json:"formatRegex"`
	RotationDueAt *string   `json:"rotationDueAt"`
	ExpiresAt     *string   `json:"expiresAt"`
	IsReference   bool      `json:"isReference"`
	UpdatedAt     string    `json:"updatedAt"`
	UpdatedByID   *string   `json:"updatedById"`
	Environment   string    `json:"environment"`
	ProjectID     string    `json:"projectId"`
}

type SecretValue struct {
	Key         string    `json:"key"`
	Value       string    `json:"value"`
	IsReference bool      `json:"isReference"`
	Resolved    bool      `json:"resolved"`
	ValueType   ValueType `json:"valueType"`
	ExpiresAt   *string   `json:"expiresAt"`
}

// Nullable separates an omitted field from an explicit null. A nil *Nullable is omitted (the
// column is left alone); Clear() sends null (the column is cleared); Set(v) sends v.
type Nullable[T any] struct{ value *T }

// Set sends v.
func Set[T any](v T) *Nullable[T] { return &Nullable[T]{value: &v} }

// Clear sends an explicit null.
func Clear[T any]() *Nullable[T] { return &Nullable[T]{} }

func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if n.value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(*n.value)
}

// SecretWrite is the body of Set and Create. Value is required.
type SecretWrite struct {
	Value         string               `json:"value"`
	FormatRegex   *Nullable[string]    `json:"formatRegex,omitempty"`
	RotationDueAt *Nullable[time.Time] `json:"rotationDueAt,omitempty"`
	ExpiresAt     *Nullable[time.Time] `json:"expiresAt,omitempty"`
	ValueType     ValueType            `json:"valueType,omitempty"`
	Note          *Nullable[string]    `json:"note,omitempty"`
}

// SecretPatch changes dates and the format regex. A nil field is left alone; Clear() clears it.
type SecretPatch struct {
	RotationDueAt *Nullable[time.Time] `json:"rotationDueAt,omitempty"`
	ExpiresAt     *Nullable[time.Time] `json:"expiresAt,omitempty"`
	FormatRegex   *Nullable[string]    `json:"formatRegex,omitempty"`
	Note          *Nullable[string]    `json:"note,omitempty"`
}

type SecretWritten struct {
	Key     string `json:"key"`
	Version int    `json:"version"`
	Created bool   `json:"created"`
	ID      string `json:"id,omitempty"`
}

type SecretPatched struct {
	Key     string `json:"key"`
	Updated bool   `json:"updated"`
}

type SecretDeleted struct {
	Key     string `json:"key"`
	Deleted bool   `json:"deleted"`
}

type WriteOptions struct {
	// ConfirmProduction sends x-confirm-production: true. The server requires it on production.
	ConfirmProduction bool
}

// WriteResult is the answer to a write. When Pending is true, dual control holds the change:
// nothing was written, Value is the zero value, and ChangeRequestID names the request to wait on.
// Check Pending before you read Value.
type WriteResult[T any] struct {
	Pending         bool
	ChangeRequestID string
	Key             string
	Value           T
}

type ChangeRequest struct {
	ID                string              `json:"id"`
	Status            ChangeRequestStatus `json:"status"`
	Action            string              `json:"action"`
	SecretKey         string              `json:"secretKey"`
	EnvironmentName   string              `json:"environmentName"`
	ProjectID         string              `json:"projectId"`
	RequiredApprovals int                 `json:"requiredApprovals"`
	Approvals         int                 `json:"approvals"`
	CreatedAt         string              `json:"createdAt"`
	ResolvedAt        *string             `json:"resolvedAt"`
	Note              *string             `json:"note"`
}

// WaitOptions: Interval defaults to 5 s and Timeout to 10 minutes. Cancel with the context.
type WaitOptions struct {
	Interval time.Duration
	Timeout  time.Duration
}
