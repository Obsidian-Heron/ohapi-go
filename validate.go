package ohapi

import (
	"regexp"
	"unicode/utf16"
	"unicode/utf8"
)

// The same three patterns as `src/lib/api/paths.ts` and `sdk/src/index.ts`, pasted: this module has
// no dependencies. A name that fails is refused before a URL is composed, because an unvalidated
// ".." addresses a different endpoint. The cuid pattern is as lax as the server, never stricter.
var (
	cuidRe        = regexp.MustCompile(`^[cC][0-9a-z]{6,}$`)
	environmentRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	keyRe         = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

const (
	maxEnvironmentLen = 64
	maxKeyLen         = 255
	maxValueUnits     = 64 * 1024 // UTF-16 code units, as the server (z.string().max(65536)) counts
)

// invalid names the field and the rule, never the offending value.
func invalid(field, rule string) error {
	return &OhapiError{Code: CodeInvalid, Message: field + ": " + rule}
}

func checkProjectID(v string) error {
	if !cuidRe.MatchString(v) {
		return invalid("projectId", "must be a project id")
	}
	return nil
}

func checkChangeRequestID(v string) error {
	if !cuidRe.MatchString(v) {
		return invalid("changeRequestId", "must be a change request id")
	}
	return nil
}

func checkEnvironment(v string) error {
	if len(v) > maxEnvironmentLen || !environmentRe.MatchString(v) {
		return invalid("environment", "use lowercase letters, numbers, dashes and underscores, at most 64")
	}
	return nil
}

func checkKey(v string) error {
	if len(v) > maxKeyLen || !keyRe.MatchString(v) {
		return invalid("key", "must look like an env var, e.g. DATABASE_URL")
	}
	return nil
}

// checkValue refuses invalid UTF-8 (JSON encoding would silently replace it with U+FFFD and store a
// different secret) and counts UTF-16 code units, not bytes, because the server's limit is a
// JavaScript string length. Overrides spec D3's "bytes".
func checkValue(v string) error {
	if !utf8.ValidString(v) {
		return invalid("value", "must be valid UTF-8")
	}
	units := 0
	for _, r := range v {
		units += utf16.RuneLen(r)
		if units > maxValueUnits {
			return invalid("value", "must be at most 64 KB (65536 UTF-16 code units)")
		}
	}
	return nil
}

func envPath(projectID, environment string) (string, error) {
	if err := checkProjectID(projectID); err != nil {
		return "", err
	}
	if err := checkEnvironment(environment); err != nil {
		return "", err
	}
	return "/api/v1/projects/" + projectID + "/environments/" + environment, nil
}

func secretPath(projectID, environment, key string) (string, error) {
	p, err := envPath(projectID, environment)
	if err != nil {
		return "", err
	}
	if err := checkKey(key); err != nil {
		return "", err
	}
	return p + "/secrets/" + key, nil
}

func targetHeaders(projectID, environment string) (map[string]string, error) {
	if err := checkProjectID(projectID); err != nil {
		return nil, err
	}
	if err := checkEnvironment(environment); err != nil {
		return nil, err
	}
	return map[string]string{"x-project-id": projectID, "x-environment": environment}, nil
}
