package ohapi

import (
	"context"
	"iter"
)

type EnvironmentsService struct{ c *Client }

func (s *EnvironmentsService) List(ctx context.Context, projectID string, page Page) (*Collection[EnvironmentSummary], error) {
	if err := checkProjectID(projectID); err != nil {
		return nil, err
	}
	var col Collection[EnvironmentSummary]
	if err := s.c.get(ctx, "/api/v1/projects/"+projectID+"/environments", pageQuery(page), &col); err != nil {
		return nil, err
	}
	return &col, nil
}

// Iterate yields every environment, page by page. The first error ends the sequence.
func (s *EnvironmentsService) Iterate(ctx context.Context, projectID string, pageSize int) iter.Seq2[EnvironmentSummary, error] {
	return walk(func(page int) (*Collection[EnvironmentSummary], error) {
		return s.List(ctx, projectID, Page{Page: page, PageSize: pageSize})
	})
}

func (s *EnvironmentsService) Get(ctx context.Context, projectID, environment string) (*Environment, error) {
	p, err := envPath(projectID, environment)
	if err != nil {
		return nil, err
	}
	var e Environment
	if err := s.c.get(ctx, p, nil, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

func walk[T any](fetch func(page int) (*Collection[T], error)) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		for page := 1; ; page++ {
			col, err := fetch(page)
			if err != nil {
				yield(zero, err)
				return
			}
			// A missing count would never end the loop.
			if col.TotalPages == 0 && len(col.Data) > 0 || col.TotalPages < 0 {
				yield(zero, &OhapiError{Code: CodeServer, Message: "Response has no page count"})
				return
			}
			for _, item := range col.Data {
				if !yield(item, nil) {
					return
				}
			}
			if page >= col.TotalPages {
				return
			}
		}
	}
}
