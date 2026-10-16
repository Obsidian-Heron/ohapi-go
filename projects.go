package ohapi

import "context"

type ProjectsService struct{ c *Client }

// List returns every project the key reaches (`GET /api/v1/projects`, unwrapped). Names only; it
// writes no audit row.
func (s *ProjectsService) List(ctx context.Context) ([]ProjectSummary, error) {
	var body struct {
		Projects []ProjectSummary `json:"projects"`
	}
	if err := s.c.get(ctx, "/api/v1/projects", nil, &body); err != nil {
		return nil, err
	}
	return body.Projects, nil
}

// Get returns one project. An id the key cannot reach is CodeNotFound.
func (s *ProjectsService) Get(ctx context.Context, projectID string) (*Project, error) {
	if err := checkProjectID(projectID); err != nil {
		return nil, err
	}
	var p Project
	if err := s.c.get(ctx, "/api/v1/projects/"+projectID, nil, &p); err != nil {
		return nil, err
	}
	return &p, nil
}
