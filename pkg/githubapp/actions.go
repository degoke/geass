package githubapp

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
	// maxRunLog bounds the log of a run that Geass keeps or shows.
	maxRunLog = 5 << 20
	// maxActionsAnswer bounds any other answer.
	maxActionsAnswer = 4 << 20
)

// ActionsError is GitHub refusing a request about a workflow.
type ActionsError struct {
	Code    int
	Message string
}

func (e *ActionsError) Error() string {
	if e.Message == "" {
		return "GitHub API returned " + strconv.Itoa(e.Code)
	}
	return fmt.Sprintf("GitHub API returned %d: %s", e.Code, e.Message)
}

// ActionsRefused reports whether GitHub answered err with the code.
func ActionsRefused(err error, code int) bool {
	var refused *ActionsError
	return errors.As(err, &refused) && refused.Code == code
}

// Actions starts and follows the workflow runs of one repository.
type Actions struct {
	// BaseURL is the API's address. Empty means GitHub's.
	BaseURL string
	HTTP    *http.Client
	Token   string
	// Repository is the owner and name.
	Repository string
}

// WorkflowRun is one run of a workflow.
type WorkflowRun struct {
	ID         int64  `json:"id"`
	Title      string `json:"display_title"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"html_url"`
}

// Done reports whether the run has ended.
func (r WorkflowRun) Done() bool { return r.Status == "completed" }

func (a *Actions) do(ctx context.Context, method, path string, body, out any) error {
	data, err := a.raw(ctx, method, path, body, maxActionsAnswer)
	if err != nil || out == nil || len(data) == 0 {
		return err
	}
	return json.Unmarshal(data, out)
}

func (a *Actions) raw(ctx context.Context, method, path string, body any, limit int64) ([]byte, error) {
	if !repositoryPattern.MatchString(a.Repository) {
		return nil, fmt.Errorf("%q is not a GitHub repository", a.Repository)
	}
	base := a.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, base+"/repos/"+a.Repository+path, reader)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+a.Token)
	request.Header.Set("Accept", "application/vnd.github+json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	httpClient := a.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(response.Body, limit))
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= http.StatusMultipleChoices {
		var refusal struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &refusal)
		return nil, &ActionsError{Code: response.StatusCode, Message: refusal.Message}
	}
	return data, nil
}

// DefaultBranch is the branch a workflow has to be on to be started.
func (a *Actions) DefaultBranch(ctx context.Context) (string, error) {
	var repository struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := a.do(ctx, http.MethodGet, "", nil, &repository); err != nil {
		return "", err
	}
	if repository.DefaultBranch == "" {
		return "", errors.New("GitHub did not return the default branch")
	}
	return repository.DefaultBranch, nil
}

// HasFile reports whether the branch has the file.
func (a *Actions) HasFile(ctx context.Context, branch, file string) (bool, error) {
	err := a.do(ctx, http.MethodGet, "/contents/"+file+"?ref="+url.QueryEscape(branch), nil, nil)
	if ActionsRefused(err, http.StatusNotFound) {
		return false, nil
	}
	return err == nil, err
}

// FindRun finds the run whose title has the request in it, or nil. A run that was only just started may not be listed yet.
func (a *Actions) FindRun(ctx context.Context, workflow, request string) (*WorkflowRun, error) {
	var list struct {
		Runs []WorkflowRun `json:"workflow_runs"`
	}
	path := "/actions/workflows/" + url.PathEscape(workflow) + "/runs?event=workflow_dispatch&per_page=100"
	if err := a.do(ctx, http.MethodGet, path, nil, &list); err != nil {
		return nil, err
	}
	for i := range list.Runs {
		if request != "" && strings.Contains(list.Runs[i].Title, request) {
			return &list.Runs[i], nil
		}
	}
	return nil, nil
}

// Start starts the workflow on the branch. The run it returns has no ID when GitHub did not say which it is; FindRun
// finds it then.
func (a *Actions) Start(ctx context.Context, workflow, branch string, inputs map[string]string) (WorkflowRun, error) {
	var started struct {
		ID  int64  `json:"workflow_run_id"`
		URL string `json:"html_url"`
	}
	body := map[string]any{"ref": branch, "inputs": inputs, "return_run_details": true}
	err := a.do(ctx, http.MethodPost, "/actions/workflows/"+url.PathEscape(workflow)+"/dispatches", body, &started)
	return WorkflowRun{ID: started.ID, URL: started.URL}, err
}

// MayStart reports why the workflow could not be started, or nil. It asks for a run on a branch that does not exist, which
// GitHub refuses with 422 only after it has checked the permission and found the file, so nothing is started.
func (a *Actions) MayStart(ctx context.Context, workflow string) error {
	err := a.do(ctx, http.MethodPost, "/actions/workflows/"+url.PathEscape(workflow)+"/dispatches",
		map[string]any{"ref": "geass-permission-test/does-not-exist"}, nil)
	var refused *ActionsError
	if errors.As(err, &refused) && refused.Code == http.StatusUnprocessableEntity && !strings.Contains(refused.Message, "workflow_dispatch") {
		return nil
	}
	return err
}

// Run reads a run.
func (a *Actions) Run(ctx context.Context, id string) (WorkflowRun, error) {
	var run WorkflowRun
	err := a.do(ctx, http.MethodGet, "/actions/runs/"+url.PathEscape(id), nil, &run)
	return run, err
}

// Cancel stops a run. One that has ended is not an error.
func (a *Actions) Cancel(ctx context.Context, id string) error {
	err := a.do(ctx, http.MethodPost, "/actions/runs/"+url.PathEscape(id)+"/cancel", nil, nil)
	if ActionsRefused(err, http.StatusConflict) || ActionsRefused(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// Log is the log of the run's job with the name, or of its first job. GitHub has it only when the job has ended.
func (a *Actions) Log(ctx context.Context, id, job string) ([]byte, error) {
	var list struct {
		Jobs []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"jobs"`
	}
	if err := a.do(ctx, http.MethodGet, "/actions/runs/"+url.PathEscape(id)+"/jobs", nil, &list); err != nil {
		return nil, err
	}
	if len(list.Jobs) == 0 {
		return nil, nil
	}
	chosen := list.Jobs[0].ID
	for _, candidate := range list.Jobs {
		if candidate.Name == job {
			chosen = candidate.ID
			break
		}
	}
	return a.raw(ctx, http.MethodGet, "/actions/jobs/"+strconv.FormatInt(chosen, 10)+"/logs", nil, maxRunLog)
}
