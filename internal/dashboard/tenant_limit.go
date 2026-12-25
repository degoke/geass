package dashboard

import (
	"errors"
	"slices"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/runtime"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/apitokens"
	"github.com/degoke/geass/pkg/platform"
)

// tenantLimit narrows a tenant to some projects, and in a project to some environments. A scoped token has one when it is
// limited to projects, or to those it made.
type tenantLimit struct {
	// projects are the projects by name, each with the environments that are allowed. None means all of them.
	projects map[string][]string
	// createdBy is the id of the token whose own projects these are. The projects field is then empty.
	createdBy string
}

func limitOfToken(record *apitokens.Record) *tenantLimit {
	if !record.Limited() {
		return nil
	}
	if record.OnlyCreated {
		return &tenantLimit{createdBy: record.ID}
	}
	limit := &tenantLimit{projects: map[string][]string{}}
	for _, grant := range record.Projects {
		project, environment := apitokens.SplitGrant(grant)
		if environment == "" {
			limit.projects[project] = nil
			continue
		}
		if environments, seen := limit.projects[project]; !seen || environments != nil {
			limit.projects[project] = append(environments, environment)
		}
	}
	return limit
}

// reaches is whether the limit has the project. createdBy is the token that made the project, if one did.
func (l *tenantLimit) reaches(project, createdBy string) bool {
	if l == nil {
		return true
	}
	if l.createdBy != "" {
		return createdBy == l.createdBy
	}
	_, ok := l.projects[project]
	return ok
}

// environments are the environments of the project that are allowed, and all is whether every one is.
func (l *tenantLimit) environments(project string) (allowed []string, all bool) {
	if l == nil || l.createdBy != "" {
		return nil, true
	}
	allowed = l.projects[project]
	return allowed, allowed == nil
}

// seesEnvironment is whether the tenant may know what is in an environment of a project it sees.
func (t Tenant) seesEnvironment(project, environment string) bool {
	allowed, all := t.limit.environments(project)
	return all || slices.Contains(allowed, environment)
}

func createdByToken(project *geassv1alpha1.GeassProject) string {
	return project.Annotations[platform.AnnotationCreatedByToken]
}

// environmentOf is the environment an object of a project is in. ok is false for one that is the whole project's, such as
// its connection to GitHub.
func environmentOf(obj runtime.Object) (environment string, ok bool) {
	switch o := obj.(type) {
	case *geassv1alpha1.GeassApp:
		return string(o.Spec.Environment), true
	case *geassv1alpha1.GeassDatabase:
		return string(o.Spec.Environment), true
	case *geassv1alpha1.GeassObjectStore:
		return string(o.Spec.Environment), true
	case *geassv1alpha1.GeassLogicalDatabase:
		return string(o.Spec.Environment), true
	case *geassv1alpha1.GeassBuild:
		return string(o.Spec.Environment), true
	case *geassv1alpha1.GeassDeployment:
		return string(o.Spec.Environment), true
	case *geassv1alpha1.GeassConsoleSession:
		return string(o.Spec.Environment), true
	case *geassv1alpha1.GeassBackupArchive:
		return string(o.Spec.Environment), true
	}
	return "", false
}

// allowsEnvironment is whether a tenant that sees the object's project may see the object, or with write change it. What
// belongs to a project as a whole is read by whoever has a part of the project, and changed only by whoever has all of it.
func (t Tenant) allowsEnvironment(project string, obj runtime.Object, write bool) bool {
	if environment, ok := environmentOf(obj); ok {
		return t.seesEnvironment(project, environment)
	}
	_, all := t.limit.environments(project)
	return all || !write
}

var errPartOfProject = errors.New("this token is limited to some environments of the project, and cannot change the project itself")

// allowsProjectChange is whether a tenant that has only some environments of a project may change the project's own object
// this way. The shared variables of its environments are all it may change there.
func (t Tenant) allowsProjectChange(before, after *geassv1alpha1.GeassProject) bool {
	if _, all := t.limit.environments(before.Name); all {
		return true
	}
	others := func(project *geassv1alpha1.GeassProject) *geassv1alpha1.GeassProject {
		out := project.DeepCopy()
		out.Spec.SharedVariables = slices.DeleteFunc(out.Spec.SharedVariables, func(v geassv1alpha1.GeassSharedVariable) bool {
			return t.seesEnvironment(before.Name, v.Environment)
		})
		if len(out.Spec.SharedVariables) == 0 {
			out.Spec.SharedVariables = nil
		}
		return out
	}
	a, b := others(before), others(after)
	return equality.Semantic.DeepEqual(a.Spec, b.Spec) && equality.Semantic.DeepEqual(a.Annotations, b.Annotations) &&
		equality.Semantic.DeepEqual(a.Labels, b.Labels)
}
