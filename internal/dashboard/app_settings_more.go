/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package dashboard

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

const (
	formRoutes              = "routes"
	formCommit              = "commit"
	formRegistryUsername    = "registryUsername"
	formRegistryPassword    = "registryPassword"
	formRemoveRegistryLogin = "removeRegistryLogin"
)

var commitPattern = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)

// applyStartCommandForm reads the start command and its arguments as a shell would split them, without running one.
func applyStartCommandForm(r *http.Request, app *geassv1alpha1.GeassApp) error {
	for field, target := range map[string]*[]string{"command": &app.Spec.Build.Command, "args": &app.Spec.Build.Args} {
		if !formHasValue(r, field) {
			continue
		}
		words, err := platform.SplitCommandLine(r.FormValue(field))
		if err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		*target = words
	}
	return nil
}

// applyCommitForm pins a Git service to one commit, or unpins it with an empty value.
func applyCommitForm(r *http.Request, git *geassv1alpha1.GeassAppGitSource) error {
	if git == nil || !formHasValue(r, formCommit) {
		return nil
	}
	commit := strings.TrimSpace(r.FormValue(formCommit))
	if commit != "" && !commitPattern.MatchString(commit) {
		return errors.New("enter a commit SHA of 7 to 40 hexadecimal characters, or leave it empty")
	}
	git.Commit = strings.ToLower(commit)
	return nil
}

func primaryRoute(app *geassv1alpha1.GeassApp) geassv1alpha1.GeassAppIngressRule {
	return geassv1alpha1.GeassAppIngressRule{Host: app.Spec.Ingress.Host, Path: routePath(app.Spec.Ingress.Path)}
}

func routePath(path string) string {
	if path = strings.TrimSpace(path); path == "" {
		return "/"
	}
	return path
}

// appExtraRoutes are the routes of a service other than its main host and path.
func appExtraRoutes(app *geassv1alpha1.GeassApp) []geassv1alpha1.GeassAppIngressRule {
	primary := primaryRoute(app)
	var extra []geassv1alpha1.GeassAppIngressRule
	for _, rule := range app.Spec.Ingress.Rules {
		if rule.Host == primary.Host && routePath(rule.Path) == primary.Path {
			continue
		}
		extra = append(extra, geassv1alpha1.GeassAppIngressRule{Host: rule.Host, Path: routePath(rule.Path)})
	}
	return extra
}

// setAppRoutes writes the main route and the extra ones. The ingress serves only the rules when there are any, so the
// main route is written as the first rule.
func setAppRoutes(app *geassv1alpha1.GeassApp, extra []geassv1alpha1.GeassAppIngressRule) {
	if len(extra) == 0 {
		app.Spec.Ingress.Rules = nil
		return
	}
	var rules []geassv1alpha1.GeassAppIngressRule
	if primary := primaryRoute(app); primary.Host != "" {
		rules = append(rules, primary)
	}
	for _, rule := range extra {
		duplicate := false
		for _, have := range rules {
			if strings.EqualFold(have.Host, rule.Host) && have.Path == rule.Path {
				duplicate = true
				break
			}
		}
		if !duplicate {
			rules = append(rules, rule)
		}
	}
	app.Spec.Ingress.Rules = rules
}

// parseRoutes reads one route on each line, as host or host/path.
func parseRoutes(value string) ([]geassv1alpha1.GeassAppIngressRule, error) {
	var routes []geassv1alpha1.GeassAppIngressRule
	for line := range strings.FieldsFuncSeq(value, func(r rune) bool { return r == '\n' || r == ',' }) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.TrimPrefix(strings.TrimPrefix(line, "https://"), "http://")
		host, path, hasPath := strings.Cut(line, "/")
		if host == "" {
			return nil, fmt.Errorf("the route %q has no host", line)
		}
		if hasPath {
			path = "/" + path
		}
		if strings.ContainsAny(path, " \t?#") {
			return nil, fmt.Errorf("the path of the route %q is not valid", line)
		}
		routes = append(routes, geassv1alpha1.GeassAppIngressRule{Host: host, Path: routePath(path)})
	}
	return routes, nil
}

// applyImageLoginForm saves or removes the registry login a service pulls its private image with. A removed login stays
// stored until no deployed version of the service uses it: the operator deletes it then.
func (s *Server) applyImageLoginForm(ctx context.Context, r *http.Request, app *geassv1alpha1.GeassApp) error {
	image := app.Spec.Source.Image
	if image == nil {
		return nil
	}
	own := platform.ImagePullSecretName(app.Name)
	if r.FormValue(formRemoveRegistryLogin) == "on" || r.FormValue(formRemoveRegistryLogin) == boolTrue {
		if image.PullSecret != nil && image.PullSecret.Name == own {
			image.PullSecret = nil
		}
		return nil
	}
	username := strings.TrimSpace(r.FormValue(formRegistryUsername))
	password := r.FormValue(formRegistryPassword)
	if username == "" && password == "" {
		return nil
	}
	if username == "" || password == "" {
		return errors.New("enter both a registry username and a password")
	}
	login, err := platform.DockerConfigJSON(platform.RegistryServer(image.Image), username, password)
	if err != nil {
		return err
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: own, Namespace: systemNamespace}}
	if _, err := controllerutil.CreateOrUpdate(asSystem(ctx), s.Client, secret, func() error {
		if secret.Labels == nil {
			secret.Labels = map[string]string{}
		}
		secret.Labels[platform.LabelManagedBy] = platform.ManagedByValue
		secret.Type = corev1.SecretTypeDockerConfigJson
		secret.Data = map[string][]byte{corev1.DockerConfigJsonKey: login}
		return controllerutil.SetOwnerReference(app, secret, s.Client.Scheme())
	}); err != nil {
		return errors.New("could not save the registry login")
	}
	image.PullSecret = &corev1.LocalObjectReference{Name: own}
	return nil
}

// updateEditedApp writes a service that a form edited. The operator writes the status of a service often, so the copy
// the form read can be out of date by the time it is written. When only the status or metadata changed since, the
// form's spec and the metadata it changed go onto the latest copy. A spec that somebody else changed is not overwritten.
func (s *Server) updateEditedApp(ctx context.Context, edited *geassv1alpha1.GeassApp, read *geassv1alpha1.GeassApp) error {
	err := s.Client.Update(ctx, edited)
	for attempt := 1; apierrors.IsConflict(err) && attempt <= 5; attempt++ {
		time.Sleep(time.Duration(attempt) * 100 * time.Millisecond)
		latest := &geassv1alpha1.GeassApp{}
		if getErr := s.Client.Get(ctx, client.ObjectKeyFromObject(edited), latest); getErr != nil {
			return getErr
		}
		if !equality.Semantic.DeepEqual(latest.Spec, read.Spec) {
			return err
		}
		latest.Spec = *edited.Spec.DeepCopy()
		latest.Annotations = withChangedKeys(read.Annotations, edited.Annotations, latest.Annotations)
		latest.Labels = withChangedKeys(read.Labels, edited.Labels, latest.Labels)
		if err = s.Client.Update(ctx, latest); err == nil {
			*edited = *latest
		}
	}
	return err
}

// withChangedKeys puts on latest the keys that edited added, changed, or removed against read.
func withChangedKeys(read, edited, latest map[string]string) map[string]string {
	out := maps.Clone(latest)
	if out == nil {
		out = map[string]string{}
	}
	for key, value := range edited {
		if old, ok := read[key]; !ok || old != value {
			out[key] = value
		}
	}
	for key := range read {
		if _, kept := edited[key]; !kept {
			delete(out, key)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
