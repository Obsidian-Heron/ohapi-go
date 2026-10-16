# ohapi-go

A typed Go client for the ohapi machine API. It uses only `net/http`. It has no dependencies.

Module: `github.com/Obsidian-Heron/ohapi-go`. Go 1.27 or later.

```go
c, err := ohapi.New(ohapi.Options{Token: os.Getenv("OHAPI_TOKEN")})
if err != nil {
	log.Fatal(err)
}

res, err := c.Secrets.Set(ctx, projectID, "production", "API_URL",
	ohapi.SecretWrite{Value: value}, ohapi.WriteOptions{ConfirmProduction: true})
if err != nil {
	log.Fatal(err)
}
if res.Pending {
	// Dual control holds the change. Nothing is written until an admin approves.
	_, err = c.ChangeRequests.Wait(ctx, res.ChangeRequestID, ohapi.WaitOptions{})
	var oe *ohapi.OhapiError
	if errors.As(err, &oe) && oe.Code == ohapi.CodeRejected {
		// An admin rejected or cancelled the change.
	}
}
```

## Rules

- `Secrets.Value` and `Secrets.Pull` write a `READ` audit row. `Secrets.Get` and `Secrets.List` do not.
- A write returns `Pending: true` when dual control holds it. Check `Pending` before you read `Value`.
- `ChangeRequests.Wait` returns a result only for `APPLIED`. It returns `CodeRejected` for a rejected or cancelled request. The error carries the request in `ChangeRequest`.
- The client does not retry. It does not follow redirects. A redirect is a `CodeServer` error.
- Every call takes a `context.Context`. A request ends after `Options.Timeout` (default 30 s).
- The client refuses a bad project id, environment name, key, or value (more than 65536 UTF-16 code units, or not valid UTF-8) before it sends a request. The message names the field and the rule. It never contains the value.
- `Options.APIURL` must be `https://`. `http://` is allowed for `127.0.0.1`, `localhost`, and `[::1]` only.
- The client does not print the token. `%v`, `%+v`, `%#v`, and `json.Marshal` show the server URL only.
- A field of `SecretWrite` and `SecretPatch` that you leave `nil` is not sent. `ohapi.Clear[T]()` sends `null` and clears the column. `ohapi.Set(v)` sends a value.

The client reads projects and environments. It does not create, rename, or delete them. It does not wrap the organization endpoints.

## Errors

Every failure is an `*ohapi.OhapiError`. Use `errors.As`.

| Code | Cause |
| --- | --- |
| `CodeInvalid` | Bad input. The client refused it before any request, or the server answered `400`. |
| `CodeUnauthenticated` | `401`. The key is missing, wrong, or expired. |
| `CodeForbidden` | `403`. The key has a read-only role, or its scope does not cover the target. |
| `CodeNotFound` | `404`. The thing does not exist, or the key cannot reach it. |
| `CodeConflict` | `409`. `Create` found the key already there. |
| `CodeUnprocessable` | `422`. The server refused the value. |
| `CodeRateLimited` | `429`. `RetryAfterSeconds` holds the wait. |
| `CodeServer` | Any other HTTP failure, or a redirect. |
| `CodeNetwork` | No connection. |
| `CodeTimeout` | No answer in time, or the context ended. |
| `CodeRejected` | `Wait` found a rejected or cancelled change request. |

## Test

```bash
sdk-go/scripts/test.sh
```

The script runs `go vet`, `go test`, and `go mod tidy` in a `golang:1.27-bookworm` container. It needs Docker and no server. The integration tests run only when `OHAPI_SDK_INTEGRATION=1` is set and `OHAPI_API_URL` names a loopback host. They never send a key to another host.

## Licence

MIT.
