// Command parity performs a fixed script of SDK calls and prints nothing. The TypeScript driver
// (`verify:sdk-go`) records the requests that reach its harness and compares them with the Node
// SDK's and the CLI's for the same inputs. Every call's error is ignored on purpose: only the
// request on the wire matters, and a 404 or a conflict still has one.
//
// Env: OHAPI_API_URL, OHAPI_TOKEN, OHAPI_PROJECT_ID are required; OHAPI_ENVIRONMENT defaults to
// "development".
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	ohapi "github.com/Obsidian-Heron/ohapi-go"
)

const (
	key             = "PARITY_KEY"
	changeRequestID = "cparitychangereq000001"
)

func main() {
	url, token, project := os.Getenv("OHAPI_API_URL"), os.Getenv("OHAPI_TOKEN"), os.Getenv("OHAPI_PROJECT_ID")
	if url == "" || token == "" || project == "" {
		fmt.Fprintln(os.Stderr, "OHAPI_API_URL, OHAPI_TOKEN and OHAPI_PROJECT_ID are required")
		os.Exit(2)
	}
	env := os.Getenv("OHAPI_ENVIRONMENT")
	if env == "" {
		env = "development"
	}
	c, err := ohapi.New(ohapi.Options{Token: token, APIURL: url})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ctx := context.Background()
	confirm := ohapi.WriteOptions{ConfirmProduction: env == "production"}

	c.Me(ctx)
	c.Secrets.Set(ctx, project, env, key, ohapi.SecretWrite{Value: "parity-value"}, confirm)
	c.Secrets.Create(ctx, project, env, key, ohapi.SecretWrite{Value: "parity-value"}, confirm)
	c.Secrets.Patch(ctx, project, env, key, ohapi.SecretPatch{ExpiresAt: ohapi.Set(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))}, confirm)
	c.Secrets.Delete(ctx, project, env, key, confirm)
	c.Secrets.Pull(ctx, project, env)
	c.Secrets.Value(ctx, project, env, key)
	c.Secrets.Get(ctx, project, env, key)
	c.Secrets.List(ctx, project, env, ohapi.Page{Page: 1, PageSize: 2})
	c.ChangeRequests.Get(ctx, changeRequestID)
}
