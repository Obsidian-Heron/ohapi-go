package ohapi

import (
	"context"
	"strings"
	"time"
)

// The Node timer cap (2^31-1 ms) in seconds.
const maxRetryAfterSeconds = 2147483

type ChangeRequestsService struct{ c *Client }

// Get reads a change request. Another organization's id is CodeNotFound.
func (s *ChangeRequestsService) Get(ctx context.Context, id string) (*ChangeRequest, error) {
	if err := checkChangeRequestID(id); err != nil {
		return nil, err
	}
	var cr ChangeRequest
	if err := s.c.get(ctx, "/api/v1/change-requests/"+id, nil, &cr); err != nil {
		return nil, err
	}
	return &cr, nil
}

// Wait polls until the request is APPLIED. A REJECTED or CANCELLED request returns CodeRejected
// with the terminal request on ChangeRequest: returning it as a success would let a caller
// believe a rejected production change landed. A 429 waits Retry-After and never tightens the
// loop. When time runs out, or ctx is done, the error is CodeTimeout.
func (s *ChangeRequestsService) Wait(ctx context.Context, id string, opts WaitOptions) (*ChangeRequest, error) {
	if err := checkChangeRequestID(id); err != nil {
		return nil, err
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	for {
		if ctx.Err() != nil {
			return nil, &OhapiError{Code: CodeTimeout, Message: "Wait was aborted", cause: ctx.Err()}
		}
		pause := interval
		cr, err := s.Get(ctx, id)
		if err != nil {
			oe, limited := isCode(err, CodeRateLimited)
			if !limited {
				return nil, err
			}
			if oe.RetryAfterSeconds != nil {
				// Clamp before the multiply: a huge value would overflow Duration.
				secs := min(*oe.RetryAfterSeconds, maxRetryAfterSeconds)
				if ra := time.Duration(secs) * time.Second; ra > pause {
					pause = ra
				}
			}
		} else {
			switch cr.Status {
			case StatusApplied:
				return cr, nil
			case StatusRejected, StatusCancelled:
				return nil, &OhapiError{Code: CodeRejected, Message: "Change request was " + strings.ToLower(string(cr.Status)), ChangeRequest: cr}
			}
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, &OhapiError{Code: CodeTimeout, Message: "Change request still pending when Wait gave up"}
		}
		if pause > remaining {
			pause = remaining
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, &OhapiError{Code: CodeTimeout, Message: "Wait was aborted", cause: ctx.Err()}
		case <-timer.C:
		}
	}
}
