/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package dashboard

import (
	"bufio"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

const (
	activityEvents       = "events"
	activityRuns         = "runs"
	activityRunLogs      = "logs"
	activityEventsMax    = 100
	activityRunsMax      = 50
	activityRunLogTail   = int64(1000)
	runStatusRunning     = "Running"
	runStatusSucceeded   = "Succeeded"
	runStatusFailed      = "Failed"
	runStatusPending     = "Pending"
	labelKind            = "geass.dev/kind"
	labelName            = "geass.dev/name"
	labelBackupFor       = "geass.dev/backup-for"
	labelBackupRole      = "geass.dev/backup-role"
	labelFunctionTrigger = "geass.dev/function-trigger"
	labelLogicalRole     = "geass.dev/logical-database-role"
	kindGeassApp         = "GeassApp"
	kindGeassDatabase    = "GeassDatabase"
	kindGeassObjectStore = "GeassObjectStore"
	kindGeassLogicalDB   = "GeassLogicalDatabase"
)

// activityKinds maps the path of a resource to its kind.
var activityKinds = map[string]string{
	kindApps: kindGeassApp, kindDatabases: kindGeassDatabase, kindObjectStores: kindGeassObjectStore, kindLogicalDatabases: kindGeassLogicalDB,
}

// activityRoute reads /api/{kind}/{name}/events, /api/{kind}/{name}/runs and /api/{kind}/{name}/runs/{run}/logs.
func activityRoute(path string) (kind, name, action, run string, ok bool) {
	rest, found := strings.CutPrefix(path, "/api/")
	if !found {
		return "", "", "", "", false
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) < 3 || activityKinds[parts[0]] == "" || parts[1] == "" {
		return "", "", "", "", false
	}
	switch {
	case len(parts) == 3 && (parts[2] == activityEvents || parts[2] == activityRuns):
		return parts[0], parts[1], parts[2], "", true
	case len(parts) == 5 && parts[2] == activityRuns && parts[3] != "" && parts[4] == activityRunLogs:
		return parts[0], parts[1], activityRunLogs, parts[3], true
	}
	return "", "", "", "", false
}

// activityTarget is a resource whose cluster objects are looked at: they run in namespace.
type activityTarget struct {
	kind, name, project, environment, namespace string
}

func (s *Server) handleAPIResourceActivity(w http.ResponseWriter, r *http.Request, kind, name, action, run string) {
	target, found := s.activityTarget(r, kind, name)
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{dashboardLiteralError: "resource not found"})
		return
	}
	if s.Kube == nil {
		writeJSON(w, http.StatusOK, map[string]any{jsonItems: []any{}})
		return
	}
	switch action {
	case activityEvents:
		s.writeResourceEvents(w, r.Context(), target)
	case activityRuns:
		s.writeResourceRuns(w, r.Context(), target)
	default:
		s.writeRunLogs(w, r.Context(), target, run)
	}
}

// activityTarget finds the resource through the caller's client, so a resource of another tenant is not found.
func (s *Server) activityTarget(r *http.Request, kind, name string) (activityTarget, bool) {
	ctx := r.Context()
	key := client.ObjectKey{Name: name, Namespace: systemNamespace}
	target := activityTarget{kind: activityKinds[kind], name: name}
	switch kind {
	case kindApps:
		var app geassv1alpha1.GeassApp
		if s.Client.Get(ctx, key, &app) != nil {
			return target, false
		}
		target.project, target.environment = app.Spec.Project, string(app.Spec.Environment)
	case kindDatabases:
		var db geassv1alpha1.GeassDatabase
		if s.Client.Get(ctx, key, &db) != nil {
			return target, false
		}
		target.project, target.environment, target.namespace = db.Spec.Project, string(db.Spec.Environment), db.Status.TargetNamespace
	case kindObjectStores:
		var store geassv1alpha1.GeassObjectStore
		if s.Client.Get(ctx, key, &store) != nil || store.Spec.Project == "" {
			return target, false
		}
		target.project, target.environment = store.Spec.Project, string(store.Spec.Environment)
	case kindLogicalDatabases:
		var logical geassv1alpha1.GeassLogicalDatabase
		if s.Client.Get(ctx, key, &logical) != nil {
			return target, false
		}
		var server geassv1alpha1.GeassDatabase
		if s.Client.Get(asSystem(ctx), client.ObjectKey{Name: logical.Spec.ServerRef, Namespace: systemNamespace}, &server) != nil {
			return target, false
		}
		target.project, target.environment = logical.Spec.Project, string(logical.Spec.Environment)
		target.namespace = server.Status.TargetNamespace
		if target.namespace == "" {
			target.namespace, _ = platform.ProjectNamespace(server.Spec.Project, string(server.Spec.Environment))
		}
	default:
		return target, false
	}
	if target.namespace == "" {
		namespace, err := platform.ProjectNamespace(target.project, target.environment)
		if err != nil {
			return target, false
		}
		target.namespace = namespace
	}
	return target, true
}

// namesInNamespace are the names of the resources whose objects share the target's namespace.
func (s *Server) namesInNamespace(ctx context.Context, target activityTarget) []string {
	names := []string{target.name}
	ctx = asSystem(ctx)
	inNamespace := func(project string, environment geassv1alpha1.GeassEnvironment) bool {
		namespace, err := platform.ProjectNamespace(project, string(environment))
		return err == nil && namespace == target.namespace
	}
	var apps geassv1alpha1.GeassAppList
	if s.Client.List(ctx, &apps, client.InNamespace(systemNamespace)) == nil {
		for i := range apps.Items {
			if inNamespace(apps.Items[i].Spec.Project, apps.Items[i].Spec.Environment) {
				names = append(names, apps.Items[i].Name)
			}
		}
	}
	var databases geassv1alpha1.GeassDatabaseList
	if s.Client.List(ctx, &databases, client.InNamespace(systemNamespace)) == nil {
		for i := range databases.Items {
			if inNamespace(databases.Items[i].Spec.Project, databases.Items[i].Spec.Environment) {
				names = append(names, databases.Items[i].Name)
			}
		}
	}
	var stores geassv1alpha1.GeassObjectStoreList
	if s.Client.List(ctx, &stores, client.InNamespace(systemNamespace)) == nil {
		for i := range stores.Items {
			if inNamespace(stores.Items[i].Spec.Project, stores.Items[i].Spec.Environment) {
				names = append(names, stores.Items[i].Name)
			}
		}
	}
	var logicals geassv1alpha1.GeassLogicalDatabaseList
	if s.Client.List(ctx, &logicals, client.InNamespace(systemNamespace)) == nil {
		for i := range logicals.Items {
			names = append(names, logicals.Items[i].Name)
		}
	}
	return names
}

// ownerByName is the resource an object belongs to: the longest name that the object's name is, or starts with
// followed by a dash. The longest wins, so the objects of "web-api" are not taken for those of "web".
func ownerByName(object string, names []string) string {
	owner := ""
	for _, name := range names {
		if (object == name || strings.HasPrefix(object, name+"-")) && len(name) > len(owner) {
			owner = name
		}
	}
	return owner
}

type resourceEvent struct {
	Time    time.Time `json:"time"`
	Type    string    `json:"type"`
	Reason  string    `json:"reason"`
	Message string    `json:"message"`
	Object  string    `json:"object"`
	Count   int32     `json:"count,omitempty"`
}

func eventTime(event *corev1.Event) time.Time {
	switch {
	case !event.LastTimestamp.IsZero():
		return event.LastTimestamp.Time
	case !event.EventTime.IsZero():
		return event.EventTime.Time
	case event.Series != nil && !event.Series.LastObservedTime.IsZero():
		return event.Series.LastObservedTime.Time
	}
	return event.FirstTimestamp.Time
}

// writeResourceEvents answers what the cluster reported about the resource's objects, newest first.
func (s *Server) writeResourceEvents(w http.ResponseWriter, ctx context.Context, target activityTarget) {
	names := s.namesInNamespace(ctx, target)
	list, err := s.Kube.CoreV1().Events(target.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{dashboardLiteralError: "could not load events"})
		return
	}
	items := []resourceEvent{}
	keep := func(event *corev1.Event) {
		items = append(items, resourceEvent{
			Time: eventTime(event), Type: event.Type, Reason: event.Reason, Message: strings.TrimSpace(event.Message),
			Object: event.InvolvedObject.Kind + " " + event.InvolvedObject.Name, Count: event.Count,
		})
	}
	for i := range list.Items {
		if ownerByName(list.Items[i].InvolvedObject.Name, names) == target.name {
			keep(&list.Items[i])
		}
	}
	own, err := s.Kube.CoreV1().Events(systemNamespace).List(ctx, metav1.ListOptions{FieldSelector: "involvedObject.name=" + target.name})
	if err == nil {
		for i := range own.Items {
			if own.Items[i].InvolvedObject.Kind == target.kind {
				keep(&own.Items[i])
			}
		}
	}
	slices.SortStableFunc(items, func(a, b resourceEvent) int { return b.Time.Compare(a.Time) })
	if len(items) > activityEventsMax {
		items = items[:activityEventsMax]
	}
	writeJSON(w, http.StatusOK, map[string]any{jsonItems: items})
}

type resourceRun struct {
	Name       string     `json:"name"`
	What       string     `json:"what"`
	Status     string     `json:"status"`
	Message    string     `json:"message,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// resourceJobs are the jobs the resource ran, newest first.
func (s *Server) resourceJobs(ctx context.Context, target activityTarget) ([]batchv1.Job, error) {
	crons := map[string]bool{}
	cronList, err := s.Kube.BatchV1().CronJobs(target.namespace).List(ctx, metav1.ListOptions{LabelSelector: labelKind + "=" + target.kind + "," + labelName + "=" + target.name})
	if err != nil {
		return nil, err
	}
	for _, cron := range cronList.Items {
		crons[cron.Name] = true
	}
	jobs, err := s.Kube.BatchV1().Jobs(target.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	var mine []batchv1.Job
	for _, job := range jobs.Items {
		if jobBelongsTo(&job, target, crons) {
			mine = append(mine, job)
		}
	}
	slices.SortStableFunc(mine, func(a, b batchv1.Job) int { return b.CreationTimestamp.Compare(a.CreationTimestamp.Time) })
	return mine, nil
}

func jobBelongsTo(job *batchv1.Job, target activityTarget, crons map[string]bool) bool {
	labels := job.Labels
	for _, owner := range job.OwnerReferences {
		if owner.Kind == "CronJob" && crons[owner.Name] {
			return true
		}
	}
	switch target.kind {
	case kindGeassDatabase:
		return labels[labelBackupFor] == target.name || (labels[labelKind] == target.kind && labels[labelName] == target.name)
	case kindGeassLogicalDB:
		return labels[platform.LabelLogicalDatabase] == target.name
	case kindGeassObjectStore:
		return labels[labelKind] == target.kind && labels[labelName] == target.name
	}
	return false
}

func describeRun(job *batchv1.Job) string {
	labels := job.Labels
	switch {
	case labels[labelFunctionTrigger] != "":
		return "Schedule " + labels[labelFunctionTrigger]
	case labels[labelBackupRole] == "restore":
		return "Restore"
	case labels[labelBackupRole] != "":
		return "Backup"
	case labels[labelLogicalRole] == verbCreate:
		return "Create database"
	case labels[labelLogicalRole] == "drop":
		return "Remove database"
	}
	for _, owner := range job.OwnerReferences {
		if owner.Kind == "CronJob" {
			return "Scheduled job"
		}
	}
	return "Job"
}

func runOf(job *batchv1.Job) resourceRun {
	run := resourceRun{Name: job.Name, What: describeRun(job), Status: runStatusPending}
	if job.Status.StartTime != nil {
		started := job.Status.StartTime.Time
		run.StartedAt = &started
	}
	if job.Status.CompletionTime != nil {
		finished := job.Status.CompletionTime.Time
		run.FinishedAt = &finished
	}
	switch {
	case job.Status.Succeeded > 0:
		run.Status = runStatusSucceeded
	case job.Status.Active > 0:
		run.Status = runStatusRunning
	}
	for _, condition := range job.Status.Conditions {
		if condition.Type == batchv1.JobFailed && condition.Status == corev1.ConditionTrue {
			run.Status, run.Message = runStatusFailed, strings.TrimSpace(condition.Message)
			finished := condition.LastTransitionTime.Time
			run.FinishedAt = &finished
		}
	}
	return run
}

func (s *Server) writeResourceRuns(w http.ResponseWriter, ctx context.Context, target activityTarget) {
	jobs, err := s.resourceJobs(ctx, target)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{dashboardLiteralError: "could not load runs"})
		return
	}
	items := []resourceRun{}
	for i := range jobs {
		items = append(items, runOf(&jobs[i]))
		if len(items) == activityRunsMax {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{jsonItems: items})
}

// writeRunLogs answers the output of one run of the resource, from every container of its pods.
func (s *Server) writeRunLogs(w http.ResponseWriter, ctx context.Context, target activityTarget, run string) {
	jobs, err := s.resourceJobs(ctx, target)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{dashboardLiteralError: "could not load the run"})
		return
	}
	if !slices.ContainsFunc(jobs, func(job batchv1.Job) bool { return job.Name == run }) {
		writeJSON(w, http.StatusNotFound, map[string]string{dashboardLiteralError: "run not found"})
		return
	}
	pods, err := s.Kube.CoreV1().Pods(target.namespace).List(ctx, metav1.ListOptions{LabelSelector: "job-name=" + run})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{dashboardLiteralError: "could not load the run"})
		return
	}
	lines := []logLine{}
	for _, pod := range pods.Items {
		containers := append(slices.Clone(pod.Spec.InitContainers), pod.Spec.Containers...)
		for _, container := range containers {
			tail, limit := activityRunLogTail, int64(logBytesPerContainer)
			stream, err := s.openPodLog(ctx, target.namespace, pod.Name, &corev1.PodLogOptions{Container: container.Name, Timestamps: true, TailLines: &tail, LimitBytes: &limit})
			if err != nil {
				continue
			}
			scanner := bufio.NewScanner(stream)
			scanner.Buffer(make([]byte, 64*1024), 1024*1024)
			for scanner.Scan() {
				at, text := parseLogLine(scanner.Text())
				lines = append(lines, logLine{Time: at, Pod: pod.Name, Container: container.Name, Text: text, Level: detectLevel(text)})
			}
			_ = stream.Close()
		}
	}
	slices.SortStableFunc(lines, func(a, b logLine) int { return a.Time.Compare(b.Time) })
	writeJSON(w, http.StatusOK, map[string]any{logsKey: lines, "note": "Output of a run is kept until the cluster removes the run."})
}
