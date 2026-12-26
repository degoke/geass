package dashboard

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/githubapp"
	"github.com/degoke/geass/pkg/netguard"
	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/webhooks"
)

// Build runners: where images are built. The platform's administrators make runners for everyone, an organization's
// administrators for its projects, and a project's for the project. Servers belong to the platform, so only its
// administrators keep servers for builds.

const (
	buildRunnersPath = "/build-runners"

	formBuildRunner       = "buildRunner"
	formRunner            = "runner"
	formRunnerType        = "type"
	formRunnerNodes       = "nodes"
	formMaxMemory         = "maxMemory"
	formMaxCPU            = "maxCPU"
	formAddress           = "address"
	formServerName        = "serverName"
	formDepotProject      = "depotProject"
	formRunsOn            = "runsOn"
	formWorkflow          = "workflow"
	formMaxConcurrent     = "maxConcurrent"
	formTimeoutMinutes    = "timeoutMinutes"
	formAllowRequiredTags = "allowRequiredTags"

	verbDefault = "default"

	runnerReady   = "Ready"
	runnerFailed  = "Failed"
	runnerTesting = "Testing"
	runnerNotUsed = "NotUsed"
)

// buildKitFiles are the fields that hold the TLS files of a BuildKit runner, and their keys in its Secret.
var buildKitFiles = []struct{ field, key, label string }{
	{"ca", platform.SecretKeyBuildKitCA, "the CA certificate"},
	{"cert", platform.SecretKeyBuildKitCert, "the client certificate"},
	{jsonKey, platform.SecretKeyBuildKitKey, "the client key"},
}

type (
	v1BuildRunners struct {
		Items []v1BuildRunner `json:"items"`
		// Selected is what is set for the project, the organization or the platform the list is for.
		Selected string `json:"selected" doc:"The runner that is set for the project, the organization or the platform. Empty when none is"`
		// Inherited is what is used when nothing is set there.
		Inherited string `json:"inherited" doc:"The runner that is used when none is set there. geass is the built-in one"`
	}
	v1BuildRunner struct {
		Name              string                    `json:"name"`
		Type              string                    `json:"type" doc:"Servers, BuildKit, Depot or GitHubActions"`
		Project           string                    `json:"project,omitempty"`
		Org               string                    `json:"org,omitempty"`
		Tags              []string                  `json:"tags,omitempty"`
		MaxMemory         string                    `json:"maxMemory,omitempty"`
		MaxCPU            string                    `json:"maxCPU,omitempty"`
		Address           string                    `json:"address,omitempty"`
		ServerName        string                    `json:"serverName,omitempty"`
		DepotProject      string                    `json:"depotProject,omitempty"`
		RunsOn            []string                  `json:"runsOn,omitempty"`
		Workflow          string                    `json:"workflow,omitempty"`
		MaxConcurrent     int32                     `json:"maxConcurrent,omitempty" doc:"Left out for the type Servers, which runs one build on each server"`
		TimeoutMinutes    int32                     `json:"timeoutMinutes"`
		AllowRequiredTags bool                      `json:"allowRequiredTags,omitempty"`
		State             string                    `json:"state" doc:"What the last test found: Ready, Failed, Testing or NotUsed"`
		Message           string                    `json:"message,omitempty"`
		TestedAt          *time.Time                `json:"testedAt,omitempty"`
		Repositories      []v1BuildRunnerRepository `json:"repositories,omitempty"`
		UsedBy            []string                  `json:"usedBy,omitempty" doc:"What is set to use the runner, as far as the caller may see"`
		CanChange         bool                      `json:"canChange" doc:"Whether the caller may change, test and remove it"`
		Problem           string                    `json:"problem,omitempty" doc:"With ?project=: why the project cannot use the runner"`
		CreatedAt         time.Time                 `json:"createdAt"`
	}
	v1BuildRunnerRepository struct {
		Repository  string `json:"repository"`
		Ready       bool   `json:"ready"`
		Message     string `json:"message,omitempty"`
		WorkflowURL string `json:"workflowURL,omitempty" doc:"Where to add the workflow file at GitHub, when it is missing"`
	}
)

// runnerMayChange is whether the caller may change the runner: it is theirs, and it is not on servers, which are the
// platform's.
func runnerMayChange(ctx context.Context, runner *geassv1alpha1.GeassBuildRunner) bool {
	tenant, ok := tenantOf(ctx)
	if !ok || tenant.Platform {
		return true
	}
	if runner.Spec.Type == geassv1alpha1.BuildRunnerServers {
		return false
	}
	switch {
	case runner.Spec.Project != "":
		return tenant.allowsEnvironment(runner.Spec.Project, runner, true)
	case runner.Spec.Org != "":
		return tenant.managesOrgOwned(runner.Spec.Org)
	}
	return false
}

func runnerIsShared(runner *geassv1alpha1.GeassBuildRunner) bool {
	return runner.Spec.Project == "" && runner.Spec.Org == ""
}

// visibleBuildRunners are the caller's own runners, and the platform's, which every project may use.
func (s *Server) visibleBuildRunners(ctx context.Context) ([]geassv1alpha1.GeassBuildRunner, error) {
	var own, all geassv1alpha1.GeassBuildRunnerList
	if err := s.Client.List(ctx, &own, client.InNamespace(systemNamespace)); err != nil {
		return nil, err
	}
	if isPlatformContext(ctx) {
		return own.Items, nil
	}
	if err := s.Client.List(asSystem(ctx), &all, client.InNamespace(systemNamespace)); err != nil {
		return nil, err
	}
	out := own.Items
	for i := range all.Items {
		if runnerIsShared(&all.Items[i]) {
			out = append(out, all.Items[i])
		}
	}
	return out, nil
}

// buildRunnerUsers are the services, projects and so on that name each runner, as far as ctx may see.
func (s *Server) buildRunnerUsers(ctx context.Context) (map[string][]string, error) {
	users := map[string][]string{}
	add := func(runner, user string) {
		if runner != "" {
			users[runner] = append(users[runner], user)
		}
	}
	var apps geassv1alpha1.GeassAppList
	if err := s.Client.List(ctx, &apps, client.InNamespace(systemNamespace)); err != nil {
		return nil, err
	}
	for i := range apps.Items {
		add(apps.Items[i].Spec.Build.Runner, "the service "+apps.Items[i].Name)
	}
	var projects geassv1alpha1.GeassProjectList
	if err := s.Client.List(ctx, &projects, client.InNamespace(systemNamespace)); err != nil {
		return nil, err
	}
	for i := range projects.Items {
		add(projects.Items[i].Spec.BuildRunner, "the project "+cmp.Or(projects.Items[i].Spec.DisplayName, projects.Items[i].Name))
	}
	tenant, scoped := tenantOf(ctx)
	platformView := !scoped || tenant.Platform
	var orgs geassv1alpha1.GeassOrganizationList
	if err := s.Client.List(asSystem(ctx), &orgs, client.InNamespace(systemNamespace)); err != nil {
		return nil, err
	}
	for i := range orgs.Items {
		if platformView || tenant.seesOrgOwned(orgs.Items[i].Name) {
			add(orgs.Items[i].Spec.BuildRunner, "the organization "+cmp.Or(orgs.Items[i].Spec.DisplayName, orgs.Items[i].Name))
		}
	}
	config, err := s.platformConfig(ctx)
	if err != nil {
		return nil, err
	}
	add(config.Spec.BuildRunner, "the whole platform")
	return users, nil
}

// buildRunnerView is a runner as the caller may see it. Of a runner that is not theirs an organization sees what it needs to
// choose it: not where it is, and not the repositories of anyone else.
func buildRunnerView(ctx context.Context, runner *geassv1alpha1.GeassBuildRunner, mutator bool, seesRepository func(string) bool) v1BuildRunner {
	spec := &runner.Spec
	view := v1BuildRunner{
		Name: runner.Name, Type: string(spec.Type), Project: spec.Project, Org: spec.Org, TimeoutMinutes: platform.BuildRunnerTimeoutMinutes(runner),
		AllowRequiredTags: spec.AllowRequiredTags, CanChange: mutator && runnerMayChange(ctx, runner), CreatedAt: runner.CreationTimestamp.Time,
	}
	if spec.Type != geassv1alpha1.BuildRunnerServers {
		view.MaxConcurrent = int32(platform.BuildRunnerConcurrency(runner))
	}
	view.State, view.Message = runnerState(runner)
	if runner.Status.TestedAt != nil {
		view.TestedAt = &runner.Status.TestedAt.Time
	}
	details := mutator && (isPlatformContext(ctx) || !runnerIsShared(runner))
	if !details {
		view.Message = ""
	}
	switch {
	case spec.Servers != nil:
		view.Tags = spec.Servers.Tags
		if spec.Servers.MaxMemory != nil {
			view.MaxMemory = spec.Servers.MaxMemory.String()
		}
		if spec.Servers.MaxCPU != nil {
			view.MaxCPU = spec.Servers.MaxCPU.String()
		}
	case spec.BuildKit != nil && details:
		view.Address, view.ServerName = spec.BuildKit.Address, spec.BuildKit.ServerName
	case spec.Depot != nil && details:
		view.DepotProject = spec.Depot.ProjectID
	case spec.Type == geassv1alpha1.BuildRunnerGitHubActions:
		view.RunsOn, view.Workflow = platform.GitHubRunsOn(runner), platform.GitHubWorkflowFile(runner)
		ready := true
		for _, repository := range runner.Status.Repositories {
			if !seesRepository(repository.Repository) {
				continue
			}
			ready = ready && repository.Ready
			shown := v1BuildRunnerRepository{Repository: repository.Repository, Ready: repository.Ready}
			if mutator {
				shown.Message = repository.Message
				if repository.MissingWorkflow {
					shown.WorkflowURL = platform.NewGitHubWorkflowURL(repository.Repository, repository.DefaultBranch, view.Workflow)
				}
			}
			view.Repositories = append(view.Repositories, shown)
		}
		// The state of a runner that others use too is that of the caller's own repositories.
		if view.State != runnerTesting {
			switch {
			case len(view.Repositories) == 0:
				view.State = runnerNotUsed
			case ready:
				view.State = runnerReady
			default:
				view.State = runnerFailed
			}
		}
		view.Message = ""
	}
	return view
}

func runnerState(runner *geassv1alpha1.GeassBuildRunner) (state, message string) {
	condition := meta.FindStatusCondition(runner.Status.Conditions, geassv1alpha1.ConditionBuildRunnerReady)
	if condition == nil || runner.Status.ObservedGeneration != runner.Generation || runner.Status.TestRequest != runner.Annotations[platform.AnnotationTestBuildRunner] {
		return runnerTesting, ""
	}
	switch condition.Status {
	case metav1.ConditionTrue:
		return runnerReady, condition.Message
	case metav1.ConditionFalse:
		return runnerFailed, condition.Message
	}
	return runnerNotUsed, condition.Message
}

// seesRepository is whether a service that the caller sees is built from the repository.
func (s *Server) seesRepository(ctx context.Context) (func(string) bool, error) {
	var apps geassv1alpha1.GeassAppList
	if err := s.Client.List(ctx, &apps, client.InNamespace(systemNamespace)); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for i := range apps.Items {
		if git := apps.Items[i].Spec.Source.Git; git != nil {
			seen[githubapp.NormalizeRepository(git.Repository)] = true
		}
	}
	return func(repository string) bool { return seen[repository] }, nil
}

// runnerLevel is where a runner is selected: a project, an organization or the platform.
type runnerLevel struct {
	project             *geassv1alpha1.GeassProject
	org                 *geassv1alpha1.GeassOrganization
	selected, inherited string
}

func (l runnerLevel) names() (project, org string, tags []string) {
	if l.org != nil {
		org, tags = l.org.Name, l.org.Spec.RequiredTags
	}
	if l.project != nil {
		return l.project.Name, l.project.Spec.Org, platform.EffectiveRequiredTags(l.project, l.org)
	}
	return "", org, tags
}

// buildRunnerLevel finds the level a request is about: the project it names, else the organization it names or the
// caller's own, else the platform.
func (s *Server) buildRunnerLevel(ctx context.Context, project, org string) (runnerLevel, error) {
	var level runnerLevel
	config, err := s.platformConfig(ctx)
	if err != nil {
		return level, err
	}
	inherited := cmp.Or(config.Spec.BuildRunner, platform.BuiltInBuildRunner)
	if project != "" {
		level.project = &geassv1alpha1.GeassProject{}
		if err := s.Client.Get(ctx, client.ObjectKey{Name: project, Namespace: systemNamespace}, level.project); err != nil {
			if apierrors.IsNotFound(err) {
				return level, userError{http.StatusNotFound, "project was not found"}
			}
			return level, err
		}
		if level.org, err = platform.OrganizationOf(asSystem(ctx), s.Client, level.project); err != nil {
			return level, err
		}
		level.selected = level.project.Spec.BuildRunner
		if level.org != nil {
			inherited = cmp.Or(level.org.Spec.BuildRunner, inherited)
		}
		level.inherited = inherited
		return level, nil
	}
	if tenant, ok := tenantOf(ctx); ok && !tenant.Platform && tenant.Org != "" {
		if org != "" && org != tenant.Org {
			return level, userError{http.StatusNotFound, "there is no such organization"}
		}
		org = tenant.Org
	}
	if org != "" {
		if level.org, err = s.organization(ctx, org); err != nil {
			return level, err
		}
		if level.org == nil {
			return level, userError{http.StatusNotFound, "there is no such organization"}
		}
		level.selected, level.inherited = level.org.Spec.BuildRunner, inherited
		return level, nil
	}
	level.selected, level.inherited = config.Spec.BuildRunner, platform.BuiltInBuildRunner
	return level, nil
}

func writeV1UserError(w http.ResponseWriter, err error, otherwise string) {
	var refusal userError
	if errors.As(err, &refusal) {
		writeV1Error(w, refusal.status, refusal.text)
		return
	}
	writeV1Error(w, http.StatusInternalServerError, otherwise)
}

func (s *Server) v1BuildRunnersList(w http.ResponseWriter, r *http.Request) {
	if s.refuseScopedToken(w, r) {
		return
	}
	const failed = "could not load the build runners"
	level, err := s.buildRunnerLevel(r.Context(), r.URL.Query().Get(formProject), r.URL.Query().Get(jsonOrg))
	if err != nil {
		writeV1UserError(w, err, failed)
		return
	}
	views, err := s.buildRunnerViews(r)
	if err != nil {
		writeV1Error(w, http.StatusInternalServerError, failed)
		return
	}
	reply := v1BuildRunners{Items: []v1BuildRunner{}, Selected: level.selected, Inherited: level.inherited}
	project, org, tags := level.names()
	for _, view := range views {
		runner := &geassv1alpha1.GeassBuildRunner{ObjectMeta: metav1.ObjectMeta{Name: view.Name}, Spec: geassv1alpha1.GeassBuildRunnerSpec{
			Type: geassv1alpha1.GeassBuildRunnerType(view.Type), Project: view.Project, Org: view.Org, AllowRequiredTags: view.AllowRequiredTags}}
		if project != "" {
			if !platform.BuildRunnerInScope(runner, project, org) {
				continue
			}
			if err := platform.CheckBuildRunner(runner, project, org, tags); err != nil {
				view.Problem = err.Error()
			}
		}
		reply.Items = append(reply.Items, view)
	}
	writeJSON(w, http.StatusOK, reply)
}

func (s *Server) buildRunnerViews(r *http.Request) ([]v1BuildRunner, error) {
	ctx := r.Context()
	runners, err := s.visibleBuildRunners(ctx)
	if err != nil {
		return nil, err
	}
	sees, err := s.seesRepository(ctx)
	if err != nil {
		return nil, err
	}
	users, err := s.buildRunnerUsers(ctx)
	if err != nil {
		return nil, err
	}
	mutator := s.v1Caller(r).canMutate()
	views := make([]v1BuildRunner, 0, len(runners))
	for i := range runners {
		view := buildRunnerView(ctx, &runners[i], mutator, sees)
		view.UsedBy = users[view.Name]
		views = append(views, view)
	}
	slices.SortFunc(views, func(a, b v1BuildRunner) int { return strings.Compare(a.Name, b.Name) })
	return views, nil
}

func (s *Server) v1BuildRunnerGet(w http.ResponseWriter, r *http.Request) {
	if s.refuseScopedToken(w, r) {
		return
	}
	views, err := s.buildRunnerViews(r)
	if err != nil {
		writeV1Error(w, http.StatusInternalServerError, "could not load the build runner")
		return
	}
	i := slices.IndexFunc(views, func(view v1BuildRunner) bool { return view.Name == r.PathValue(pathNameParam) })
	if i < 0 {
		writeV1Error(w, http.StatusNotFound, "no such build runner")
		return
	}
	writeJSON(w, http.StatusOK, views[i])
}

// handleBuildRunnerRoutes serves /build-runners/create, /build-runners/default and /build-runners/{name}/{update,delete,test}.
func (s *Server) handleBuildRunnerRoutes(w http.ResponseWriter, r *http.Request) {
	if !requireMutation(w, r, buildRunnersPath) || !parseFormOrRedirect(w, r, buildRunnersPath) {
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, buildRunnersPath+"/"), "/"), "/")
	var err error
	switch {
	case len(parts) == 1 && parts[0] == verbCreate:
		err = s.createBuildRunner(r)
	case len(parts) == 1 && parts[0] == verbDefault:
		err = s.selectBuildRunner(r)
	case len(parts) == 2 && slices.Contains([]string{"update", "delete", "test"}, parts[1]):
		err = s.changeBuildRunner(r, parts[0], parts[1])
	default:
		http.NotFound(w, r)
		return
	}
	var refusal userError
	switch {
	case err == nil && parts[0] == verbCreate:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, pathNameParam: runnerName(r)})
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case errors.As(err, &refusal):
		orgFail(w, refusal.status, refusal.text)
	case platform.IsUserError(err):
		orgFail(w, http.StatusBadRequest, err.Error())
	case apierrors.IsConflict(err):
		orgFail(w, http.StatusConflict, "The runner changed while you were editing it. Reload and try again")
	case apierrors.IsForbidden(err):
		orgFail(w, http.StatusForbidden, "you cannot change this")
	case apierrors.IsInvalid(err):
		orgFail(w, http.StatusBadRequest, invalidRunnerMessage(err))
	default:
		redirectFormInternalError(w, r, buildRunnersPath)
	}
}

// invalidRunnerMessage says what the cluster refused, without the name of the kind and of the object.
func invalidRunnerMessage(err error) string {
	var status *apierrors.StatusError
	if errors.As(err, &status) && status.ErrStatus.Details != nil && len(status.ErrStatus.Details.Causes) > 0 {
		cause := status.ErrStatus.Details.Causes[0]
		return strings.TrimPrefix(cause.Field, "spec.") + ": " + cause.Message
	}
	return "a value is not valid"
}

func runnerName(r *http.Request) string {
	return strings.ToLower(strings.TrimSpace(r.FormValue(pathNameParam)))
}

var errServersArePlatform = userError{http.StatusForbidden, "only the platform's administrators keep servers for builds"}

func (s *Server) createBuildRunner(r *http.Request) error {
	ctx := r.Context()
	name := runnerName(r)
	if !dnsLabel.MatchString(name) || len(name) > 40 {
		return userInvalid("A runner's name uses lowercase letters, numbers and hyphens, 40 at most")
	}
	if slices.Contains([]string{platform.BuiltInBuildRunner, verbCreate, verbDefault}, name) {
		return userInvalid(name + " cannot be the name of a runner")
	}
	runner := &geassv1alpha1.GeassBuildRunner{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: systemNamespace}}
	runner.Spec.Type = geassv1alpha1.GeassBuildRunnerType(strings.TrimSpace(r.FormValue(formRunnerType)))
	secretRef := corev1.LocalObjectReference{Name: platform.BuildRunnerSecretName(name)}
	switch runner.Spec.Type {
	case geassv1alpha1.BuildRunnerServers:
		if !isPlatformContext(ctx) {
			return errServersArePlatform
		}
		runner.Spec.Servers = &geassv1alpha1.GeassServersRunner{Tags: []string{platform.BuildServerTag}}
	case geassv1alpha1.BuildRunnerBuildKit:
		runner.Spec.BuildKit = &geassv1alpha1.GeassBuildKitRunner{SecretRef: secretRef}
	case geassv1alpha1.BuildRunnerDepot:
		runner.Spec.Depot = &geassv1alpha1.GeassDepotRunner{SecretRef: secretRef}
	case geassv1alpha1.BuildRunnerGitHubActions:
		runner.Spec.GitHubActions = &geassv1alpha1.GeassGitHubActionsRunner{}
	default:
		return userInvalid("The type must be Servers, BuildKit, Depot or GitHubActions")
	}
	if err := s.buildRunnerOwner(r, runner); err != nil {
		return err
	}
	if err := applyBuildRunnerForm(r, runner); err != nil {
		return err
	}
	credentials, err := buildRunnerCredentials(r, runner.Spec.Type, true)
	if err != nil {
		return err
	}
	if err := s.reserveBuildServers(r, runner); err != nil {
		return err
	}
	// The runner comes first: it is what makes the name the caller's, so its Secret cannot be one that was there for
	// something else.
	if err := s.Client.Create(ctx, runner); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return userError{http.StatusConflict, "that name is already taken"}
		}
		return err
	}
	if len(credentials) == 0 {
		return nil
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: secretRef.Name, Namespace: systemNamespace, Labels: map[string]string{platform.LabelManagedBy: platform.ManagedByValue}},
		Type: corev1.SecretTypeOpaque, Data: credentials}
	if err := s.Client.Create(asSystem(ctx), secret); err != nil {
		_ = s.Client.Delete(asSystem(ctx), runner)
		if apierrors.IsAlreadyExists(err) {
			return userError{http.StatusConflict, "that name is already taken"}
		}
		return err
	}
	return nil
}

// buildRunnerOwner says whose a new runner is: the project the form names, else the caller's organization, else the
// platform's, or the organization that the platform names.
func (s *Server) buildRunnerOwner(r *http.Request, runner *geassv1alpha1.GeassBuildRunner) error {
	ctx := r.Context()
	if project := strings.TrimSpace(r.FormValue(formProject)); project != "" {
		// Read as the caller, which proves that the project is theirs.
		if _, err := s.buildRunnerLevel(ctx, project, ""); err != nil {
			return err
		}
		runner.Spec.Project = project
		return nil
	}
	level, err := s.buildRunnerLevel(ctx, "", strings.TrimSpace(r.FormValue(jsonOrg)))
	if err != nil {
		return err
	}
	if level.org != nil {
		runner.Spec.Org = level.org.Name
	}
	if !runnerMayChange(ctx, runner) {
		return userError{http.StatusForbidden, "only an administrator of the whole organization adds a runner for all of its projects; name a project instead"}
	}
	return nil
}

// applyBuildRunnerForm reads the settings that the form has onto the runner. One that is not sent stays as it is.
func applyBuildRunnerForm(r *http.Request, runner *geassv1alpha1.GeassBuildRunner) error {
	spec := &runner.Spec
	text := func(field string, into *string) {
		if formHasValue(r, field) {
			*into = strings.TrimSpace(r.FormValue(field))
		}
	}
	number := func(field, label string, most int, into *int32) error {
		if !formHasValue(r, field) {
			return nil
		}
		value, err := strconv.Atoi(strings.TrimSpace(r.FormValue(field)))
		if err != nil || value < 1 || value > most {
			return userInvalid(fmt.Sprintf("%s must be a whole number from 1 to %d", label, most))
		}
		*into = int32(value)
		return nil
	}
	if err := errors.Join(number(formMaxConcurrent, "The builds at the same time", 50, &spec.MaxConcurrent),
		number(formTimeoutMinutes, "The time limit", 360, &spec.TimeoutMinutes)); err != nil {
		return userInvalid(err.Error())
	}
	if formHasValue(r, formAllowRequiredTags) && formFlagSet(r, formAllowRequiredTags) != spec.AllowRequiredTags {
		if !isPlatformContext(r.Context()) {
			return userError{http.StatusForbidden, "only the platform's administrators let projects with required tags build here"}
		}
		spec.AllowRequiredTags = formFlagSet(r, formAllowRequiredTags)
	}
	switch {
	case spec.Servers != nil:
		if formHasValue(r, formPoolTags) {
			spec.Servers.Tags = splitNames(r.Form[formPoolTags])
			for _, tag := range spec.Servers.Tags {
				if err := platform.ValidatePlacementName("tag", tag); err != nil {
					return userInvalid(capitalizeFirst(err.Error()))
				}
			}
			if len(spec.Servers.Tags) == 0 {
				return userInvalid("Name the server tag that builds need")
			}
		}
		return errors.Join(quantityForm(r, formMaxMemory, "The memory", &spec.Servers.MaxMemory), quantityForm(r, formMaxCPU, "The CPU", &spec.Servers.MaxCPU))
	case spec.BuildKit != nil:
		text(formServerName, &spec.BuildKit.ServerName)
		if formHasValue(r, formAddress) || spec.BuildKit.Address == "" {
			address, err := buildKitAddress(r.Context(), r.FormValue(formAddress))
			if err != nil {
				return err
			}
			spec.BuildKit.Address = address
		}
	case spec.Depot != nil:
		text(formDepotProject, &spec.Depot.ProjectID)
		if spec.Depot.ProjectID == "" {
			return userInvalid("The Depot project ID is required")
		}
	case spec.Type == geassv1alpha1.BuildRunnerGitHubActions:
		if spec.GitHubActions == nil {
			spec.GitHubActions = &geassv1alpha1.GeassGitHubActionsRunner{}
		}
		text(formWorkflow, &spec.GitHubActions.Workflow)
		if formHasValue(r, formRunsOn) {
			spec.GitHubActions.RunsOn = splitLabels(r.Form[formRunsOn])
		}
	}
	return nil
}

// splitLabels is splitNames for the labels of GitHub's runners, which may have capitals.
func splitLabels(values []string) []string {
	var out []string
	for _, value := range values {
		for _, label := range strings.FieldsFunc(value, func(c rune) bool { return c == ',' || c == '\n' }) {
			if label = strings.TrimSpace(label); label != "" && !slices.Contains(out, label) {
				out = append(out, label)
			}
		}
	}
	return out
}

func quantityForm(r *http.Request, field, label string, into **resource.Quantity) error {
	if !formHasValue(r, field) {
		return nil
	}
	value := strings.TrimSpace(r.FormValue(field))
	if value == "" {
		*into = nil
		return nil
	}
	parsed, err := resource.ParseQuantity(value)
	if err != nil || parsed.Sign() <= 0 {
		return userInvalid(label + " must be an amount such as 4 or 8Gi, above zero")
	}
	*into = &parsed
	return nil
}

// buildKitAddress checks the address of a BuildKit server. The platform's administrators may name one on a private
// network; for an organization that would be a way to reach the machines around the servers.
func buildKitAddress(ctx context.Context, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value != "" && !strings.Contains(value, "://") {
		value = "tcp://" + value
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "tcp" || parsed.Hostname() == "" || parsed.Port() == "" || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" {
		return "", userInvalid("The address must be like tcp://build.example.com:1234")
	}
	check := netguard.CheckHost
	if !isPlatformContext(ctx) {
		check = func(host string) error { return webhooks.CheckHost(ctx, host) }
	}
	if err := check(parsed.Hostname()); err != nil {
		return "", userInvalid(capitalizeFirst(err.Error()))
	}
	return "tcp://" + net.JoinHostPort(parsed.Hostname(), parsed.Port()), nil
}

// buildRunnerCredentials are the credentials in the form, by their key in the runner's Secret.
func buildRunnerCredentials(r *http.Request, kind geassv1alpha1.GeassBuildRunnerType, all bool) (map[string][]byte, error) {
	out := map[string][]byte{}
	var missing []string
	read := func(field, key, label string) string {
		value := strings.TrimSpace(r.FormValue(field))
		if value == "" {
			missing = append(missing, label)
			return ""
		}
		out[key] = []byte(value)
		return value
	}
	switch kind {
	case geassv1alpha1.BuildRunnerBuildKit:
		for _, file := range buildKitFiles {
			value := read(file.field, file.key, file.label)
			if value != "" && !strings.HasPrefix(value, "-----BEGIN ") {
				return nil, userInvalid(capitalizeFirst(file.label) + " must be a PEM file")
			}
			if value != "" {
				out[file.key] = append(out[file.key], '\n')
			}
		}
	case geassv1alpha1.BuildRunnerDepot:
		read("token", platform.SecretKeyToken, "the Depot token")
	}
	if all && len(missing) > 0 {
		return nil, userInvalid("Send " + strings.Join(missing, ", "))
	}
	return out, nil
}

// reserveBuildServers keeps the servers that the form names for builds: it gives them the runner's tags, reserved.
func (s *Server) reserveBuildServers(r *http.Request, runner *geassv1alpha1.GeassBuildRunner) error {
	if runner.Spec.Servers == nil {
		return nil
	}
	ctx := r.Context()
	names := splitNames(r.Form[formRunnerNodes])
	if len(names) == 0 {
		return nil
	}
	if err := s.keepsServerForServices(ctx, names); err != nil {
		return err
	}
	nodes := make([]corev1.Node, 0, len(names))
	for _, name := range names {
		var node corev1.Node
		if err := s.Client.Get(ctx, client.ObjectKey{Name: name}, &node); err != nil {
			if apierrors.IsNotFound(err) {
				return userError{http.StatusNotFound, "there is no server " + name}
			}
			return err
		}
		nodes = append(nodes, node)
	}
	for i := range nodes {
		node := &nodes[i]
		placement := platform.NodePlacementOf(node)
		for _, tag := range runner.Spec.Servers.Tags {
			at := slices.IndexFunc(placement.Tags, func(t geassv1alpha1.GeassNodeTag) bool { return t.Name == tag })
			if at < 0 {
				placement.Tags = append(placement.Tags, geassv1alpha1.GeassNodeTag{Name: tag, Reserved: true})
			} else {
				placement.Tags[at].Reserved = true
			}
		}
		base := node.DeepCopy()
		if platform.ApplyNodePlacement(node, placement) {
			if err := s.Client.Patch(ctx, node, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
				return err
			}
		}
		if err := s.declareNodePlacement(ctx, node.Name, placement); err != nil {
			return err
		}
	}
	return nil
}

// keepsServerForServices refuses to keep every server for builds: a service that has no server left cannot start again.
func (s *Server) keepsServerForServices(ctx context.Context, forBuilds []string) error {
	var nodes corev1.NodeList
	if err := s.Client.List(ctx, &nodes); err != nil {
		return err
	}
	for i := range nodes.Items {
		node := &nodes.Items[i]
		if slices.Contains(forBuilds, node.Name) || node.Spec.Unschedulable {
			continue
		}
		if !slices.ContainsFunc(node.Spec.Taints, func(t corev1.Taint) bool { return t.Effect != corev1.TaintEffectPreferNoSchedule }) {
			return nil
		}
	}
	return userInvalid("Keep at least one server for the services")
}

func (s *Server) changeBuildRunner(r *http.Request, name, verb string) error {
	ctx := r.Context()
	runner := &geassv1alpha1.GeassBuildRunner{}
	if err := s.Client.Get(ctx, client.ObjectKey{Name: name, Namespace: systemNamespace}, runner); err != nil {
		if apierrors.IsNotFound(err) {
			return userError{http.StatusNotFound, "no such build runner"}
		}
		return err
	}
	if !runnerMayChange(ctx, runner) {
		return userError{http.StatusForbidden, "you cannot change this build runner"}
	}
	switch verb {
	case "test":
		requestRunnerTest(runner)
		return s.Client.Update(ctx, runner)
	case "delete":
		return s.deleteBuildRunner(r, runner)
	}
	if err := applyBuildRunnerForm(r, runner); err != nil {
		return err
	}
	credentials, err := buildRunnerCredentials(r, runner.Spec.Type, false)
	if err != nil {
		return err
	}
	if err := s.reserveBuildServers(r, runner); err != nil {
		return err
	}
	if len(credentials) > 0 {
		if err := s.replaceRunnerCredentials(ctx, runner, credentials); err != nil {
			return err
		}
		requestRunnerTest(runner)
	}
	return s.Client.Update(ctx, runner)
}

func requestRunnerTest(runner *geassv1alpha1.GeassBuildRunner) {
	if runner.Annotations == nil {
		runner.Annotations = map[string]string{}
	}
	runner.Annotations[platform.AnnotationTestBuildRunner] = time.Now().UTC().Format(time.RFC3339Nano)
}

// replaceRunnerCredentials changes the credentials that were sent. They are written only to the Secret that the dashboard
// makes for the runner: one that a person named in the cluster may serve something else.
func (s *Server) replaceRunnerCredentials(ctx context.Context, runner *geassv1alpha1.GeassBuildRunner, credentials map[string][]byte) error {
	ref := &corev1.LocalObjectReference{}
	switch {
	case runner.Spec.BuildKit != nil:
		ref = &runner.Spec.BuildKit.SecretRef
	case runner.Spec.Depot != nil:
		ref = &runner.Spec.Depot.SecretRef
	}
	if ref.Name != platform.BuildRunnerSecretName(runner.Name) {
		return userInvalid("The credentials are in the Secret " + ref.Name + ", which was not made here. Change them there")
	}
	sys := asSystem(ctx)
	return retry.RetryOnConflict(writeRetry, func() error {
		secret := &corev1.Secret{}
		if err := s.Client.Get(sys, client.ObjectKey{Name: ref.Name, Namespace: systemNamespace}, secret); err != nil {
			return err
		}
		if secret.Data == nil {
			secret.Data = map[string][]byte{}
		}
		maps.Copy(secret.Data, credentials)
		return s.Client.Update(sys, secret)
	})
}

// deleteBuildRunner removes a runner and its credentials. One that something is set to build on stays, since those builds
// would stop.
func (s *Server) deleteBuildRunner(r *http.Request, runner *geassv1alpha1.GeassBuildRunner) error {
	if strings.TrimSpace(r.FormValue("confirmName")) != runner.Name {
		return userInvalid("Type the runner's name to confirm")
	}
	users, err := s.buildRunnerUsers(asSystem(r.Context()))
	if err != nil {
		return err
	}
	if used := users[runner.Name]; len(used) > 0 {
		return userError{http.StatusConflict, "The runner is set for " + strings.Join(used[:min(len(used), 5)], ", ") + ". Select another runner there first"}
	}
	return s.removeBuildRunner(r.Context(), runner)
}

func (s *Server) removeBuildRunner(ctx context.Context, runner *geassv1alpha1.GeassBuildRunner) error {
	if err := s.Client.Delete(ctx, runner); client.IgnoreNotFound(err) != nil {
		return err
	}
	return s.deleteSystemSecret(asSystem(ctx), platform.BuildRunnerSecretName(runner.Name))
}

// checkBuildRunnerChoice says why a runner cannot be selected at a level, or nil. An empty name, or the built-in runner, can.
func (s *Server) checkBuildRunnerChoice(ctx context.Context, name string, level runnerLevel) error {
	if name == "" || name == platform.BuiltInBuildRunner {
		return nil
	}
	project, org, tags := level.names()
	runner := &geassv1alpha1.GeassBuildRunner{}
	err := s.Client.Get(asSystem(ctx), client.ObjectKey{Name: name, Namespace: systemNamespace}, runner)
	if client.IgnoreNotFound(err) != nil {
		return err
	}
	// One that belongs to someone else is not there, so that names do not leak.
	if err != nil || !platform.BuildRunnerInScope(runner, project, org) {
		return userInvalid("There is no build runner " + name)
	}
	if err := platform.CheckBuildRunner(runner, project, org, tags); err != nil {
		return userInvalid(err.Error())
	}
	return nil
}

// selectBuildRunner sets the runner that a project, an organization or the whole platform builds on.
func (s *Server) selectBuildRunner(r *http.Request) error {
	ctx := r.Context()
	name := strings.TrimSpace(r.FormValue(formRunner))
	level, err := s.buildRunnerLevel(ctx, strings.TrimSpace(r.FormValue(formProject)), strings.TrimSpace(r.FormValue(jsonOrg)))
	if err != nil {
		return err
	}
	if err := s.checkBuildRunnerChoice(ctx, name, level); err != nil {
		return err
	}
	switch {
	case level.project != nil:
		return retry.RetryOnConflict(writeRetry, func() error {
			var project geassv1alpha1.GeassProject
			if err := s.Client.Get(ctx, client.ObjectKeyFromObject(level.project), &project); err != nil {
				return err
			}
			project.Spec.BuildRunner = name
			return s.Client.Update(ctx, &project)
		})
	case level.org != nil:
		if tenant, ok := tenantOf(ctx); ok && !tenant.managesOrgOwned(level.org.Name) {
			return userError{http.StatusForbidden, "only an administrator of the whole organization sets where its projects build"}
		}
		return s.mutateOrganization(r, level.org.Name, func(org *geassv1alpha1.GeassOrganization) error {
			org.Spec.BuildRunner = name
			return nil
		})
	}
	if !isPlatformContext(ctx) {
		return userError{http.StatusForbidden, "only the platform's administrators can do this"}
	}
	config, err := s.platformConfig(ctx)
	if err != nil {
		return err
	}
	if config.Name == "" {
		config.Name, config.Namespace, config.Spec.BuildRunner = platform.HAReadinessName, systemNamespace, name
		return s.Client.Create(ctx, &config)
	}
	return s.updatePlatformConfig(ctx, &config, func(config *geassv1alpha1.GeassPlatformConfig) { config.Spec.BuildRunner = name })
}

// applyAppBuildRunnerForm reads the runner a service builds on from the form.
func (s *Server) applyAppBuildRunnerForm(r *http.Request, app *geassv1alpha1.GeassApp) error {
	if !formHasValue(r, formBuildRunner) {
		return nil
	}
	name := strings.TrimSpace(r.FormValue(formBuildRunner))
	if name == app.Spec.Build.Runner {
		return nil
	}
	level, err := s.buildRunnerLevel(r.Context(), app.Spec.Project, "")
	if err != nil {
		return err
	}
	if err := s.checkBuildRunnerChoice(r.Context(), name, level); err != nil {
		return err
	}
	app.Spec.Build.Runner = name
	return nil
}
