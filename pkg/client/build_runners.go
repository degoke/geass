package client

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// The types of build runner.
const (
	RunnerServers       = "Servers"
	RunnerBuildKit      = "BuildKit"
	RunnerDepot         = "Depot"
	RunnerGitHubActions = "GitHubActions"

	// BuiltInRunner builds on the servers that the services run on. It is always there.
	BuiltInRunner = "geass"
)

// BuildRunner is a place where images are built. Its credentials are never returned.
type BuildRunner struct {
	Name string `json:"name"`
	Type string `json:"type"`
	// Project or Org is whose the runner is. One with neither is the platform's.
	Project           string   `json:"project,omitempty"`
	Org               string   `json:"org,omitempty"`
	Tags              []string `json:"tags,omitempty"`
	MaxMemory         string   `json:"maxMemory,omitempty"`
	MaxCPU            string   `json:"maxCPU,omitempty"`
	Address           string   `json:"address,omitempty"`
	ServerName        string   `json:"serverName,omitempty"`
	DepotProject      string   `json:"depotProject,omitempty"`
	RunsOn            []string `json:"runsOn,omitempty"`
	Workflow          string   `json:"workflow,omitempty"`
	MaxConcurrent     int      `json:"maxConcurrent,omitempty"`
	TimeoutMinutes    int      `json:"timeoutMinutes"`
	AllowRequiredTags bool     `json:"allowRequiredTags,omitempty"`
	// State is what the last test found: Ready, Failed, Testing or NotUsed.
	State        string                  `json:"state"`
	Message      string                  `json:"message,omitempty"`
	TestedAt     *time.Time              `json:"testedAt,omitempty"`
	Repositories []BuildRunnerRepository `json:"repositories,omitempty"`
	UsedBy       []string                `json:"usedBy,omitempty"`
	CanChange    bool                    `json:"canChange"`
	// Problem is why the project that the runners were listed for cannot use this one.
	Problem   string    `json:"problem,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// BuildRunnerRepository is a repository that a runner on GitHub Actions builds, and whether it can.
type BuildRunnerRepository struct {
	Repository string `json:"repository"`
	Ready      bool   `json:"ready"`
	Message    string `json:"message,omitempty"`
	// WorkflowURL is where to add the workflow file at GitHub, when it is missing.
	WorkflowURL string `json:"workflowURL,omitempty"`
}

// BuildRunners are the runners, and which one is used.
type BuildRunners struct {
	Items []BuildRunner `json:"items"`
	// Selected is the runner that is set for the project, the organization or the platform, if one is, and Inherited the
	// one that is used without it.
	Selected  string `json:"selected"`
	Inherited string `json:"inherited"`
}

// BuildRunners lists the build runners. With a project, it lists what the project may use, and what is selected for it.
func (c *Client) BuildRunners(ctx context.Context, project string) (BuildRunners, error) {
	query := url.Values{}
	if project != "" {
		query.Set("project", project)
	}
	var out BuildRunners
	return out, c.Do(ctx, http.MethodGet, "/build-runners", query, nil, &out)
}

// GetBuildRunner reads one build runner.
func (c *Client) GetBuildRunner(ctx context.Context, name string) (BuildRunner, error) {
	var out BuildRunner
	return out, c.Do(ctx, http.MethodGet, "/build-runners/"+url.PathEscape(name), nil, nil, &out)
}

// CreateBuildRunner adds a build runner. The fields are those of POST /build-runners. It answers when the runner is saved:
// whether it works is learned a moment later, from GetBuildRunner.
func (c *Client) CreateBuildRunner(ctx context.Context, fields map[string]any) error {
	return c.Do(ctx, http.MethodPost, "/build-runners", nil, fields, nil)
}

// UpdateBuildRunner changes the fields that are given.
func (c *Client) UpdateBuildRunner(ctx context.Context, name string, fields map[string]any) error {
	return c.Do(ctx, http.MethodPatch, "/build-runners/"+url.PathEscape(name), nil, fields, nil)
}

// DeleteBuildRunner removes a build runner and its credentials. The API refuses while something is set to build on it.
func (c *Client) DeleteBuildRunner(ctx context.Context, name string) error {
	return c.Do(ctx, http.MethodDelete, "/build-runners/"+url.PathEscape(name), url.Values{"confirmName": {name}}, nil, nil)
}

// TestBuildRunner asks for a new test of a build runner. Read the runner again for what the test found.
func (c *Client) TestBuildRunner(ctx context.Context, name string) error {
	return c.Do(ctx, http.MethodPost, "/build-runners/"+url.PathEscape(name)+"/test", nil, map[string]any{}, nil)
}

// SelectBuildRunner sets where a project builds, or, without one, the organization or the platform of the token. An empty
// runner selects none, so that the next level decides.
func (c *Client) SelectBuildRunner(ctx context.Context, runner, project string) error {
	body := map[string]any{"runner": runner}
	if project != "" {
		body["project"] = project
	}
	return c.Do(ctx, http.MethodPost, "/build-runners/default", nil, body, nil)
}
