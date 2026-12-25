package dashboard

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

// The Customers page of a management server: who signed up, and how each customer's control plane is doing. It
// puts together what four services know. One that does not answer is named in the report, and the rest is still shown.
// An administrator can pause a customer and change the limits of their control plane.

// What a customer's status can be.
const (
	customerDown      = "down"
	customerAttention = "attention"
	customerUnknown   = "unknown"
	customerStarting  = "starting"
	customerPaused    = "paused"
	customerHealthy   = "healthy"
	customerNoServer  = "noServer"
)

// The parts of the report that can be missing.
const (
	customerPartSignUp  = "signUp"
	customerPartMetrics = "metrics"
	customerPartAlerts  = "alerts"
	customerPartMemory  = "memory"
)

const (
	// customerStartsWithin is how long a control plane may be away before it is down and not starting: a new one, and one
	// that restarts with new limits. The fleet alert waits as long.
	customerStartsWithin = 10 * time.Minute
	customersTimeout     = 12 * time.Second
)

// customerStatusOrder puts the customers that need somebody first.
var customerStatusOrder = []string{customerDown, customerAttention, customerUnknown, customerStarting, customerPaused, customerHealthy, customerNoServer}

type customerAlert struct {
	Severity string    `json:"severity"`
	Summary  string    `json:"summary"`
	Since    time.Time `json:"since"`
}

// customerView is one customer. A number that was not measured is left out, so that it never reads as zero.
type customerView struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	OwnerName    string     `json:"ownerName,omitempty"`
	OwnerEmail   string     `json:"ownerEmail,omitempty"`
	People       int        `json:"people,omitempty"`
	SignedUpAt   *time.Time `json:"signedUpAt,omitempty"`
	Status       string     `json:"status"`
	ControlPlane string     `json:"controlPlane,omitempty"`
	Version      string     `json:"version,omitempty"`
	// PausedAt is when the control plane was paused.
	PausedAt *time.Time `json:"pausedAt,omitempty"`
	// CPULimitMillis and MemoryLimitBytes are the most that the customer's K3s server can use.
	CPULimitMillis   int64 `json:"cpuLimitMillis,omitempty"`
	MemoryLimitBytes int64 `json:"memoryLimitBytes,omitempty"`
	// Servers is how many of the customer's servers sent their measurements in the last few minutes.
	Servers        *int64          `json:"servers,omitempty"`
	MemoryBytes    *int64          `json:"memoryBytes,omitempty"`
	DiskUsedBytes  *int64          `json:"diskUsedBytes,omitempty"`
	DiskLimitBytes *int64          `json:"diskLimitBytes,omitempty"`
	BackupsOn      *bool           `json:"backupsOn,omitempty"`
	LastBackupAt   *time.Time      `json:"lastBackupAt,omitempty"`
	Alerts         []customerAlert `json:"alerts"`
}

type customersReport struct {
	Items []customerView `json:"items"`
	// Alerts are about the management server and not about one customer.
	Alerts               []customerAlert `json:"alerts"`
	MemoryTotalBytes     *int64          `json:"memoryTotalBytes,omitempty"`
	MemoryAvailableBytes *int64          `json:"memoryAvailableBytes,omitempty"`
	// Missing names the parts that could not be read.
	Missing []string `json:"missing"`
}

// customerSources is where the page reads from.
type customerSources struct {
	auth    *http.Client
	metrics vectorMetricsClient
	alerts  string
	http    *http.Client
	// usage GETs a path of the metrics.k8s.io API.
	usage func(ctx context.Context, path string) ([]byte, error)
	now   func() time.Time
}

func (s *Server) customerSources(caPEM string) *customerSources {
	if s.customers != nil {
		return s.customers
	}
	direct := &http.Client{Timeout: 8 * time.Second, Transport: directTransport()}
	return &customerSources{
		auth: authHTTPClient(caPEM), http: direct, alerts: platform.FleetAlertsURL, now: time.Now,
		metrics: &PrometheusClient{BaseURL: platform.FleetMetricsURL, HTTPClient: direct},
		usage: func(ctx context.Context, path string) ([]byte, error) {
			return s.Kube.CoreV1().RESTClient().Get().AbsPath("/apis/metrics.k8s.io/v1beta1" + path).DoRaw(ctx)
		},
	}
}

// consoleSecret is the console's settings, which only a management server has, or nil. A customer's own cluster is never
// asked: its administrators could make a Secret of this name, and it says which address to call.
func (s *Server) consoleSecret(ctx context.Context) (*corev1.Secret, error) {
	if s.Hosted || s.MetricsStore != "" {
		return nil, nil
	}
	secret := &corev1.Secret{}
	err := s.Client.Get(asSystem(ctx), client.ObjectKey{Namespace: platform.ControlPlaneHostNamespace, Name: platform.ConsoleSecretName}, secret)
	if err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	return secret, nil
}

// handleAPICustomers serves GET /api/customers to the administrators of a management server.
func (s *Server) handleAPICustomers(w http.ResponseWriter, r *http.Request) {
	if !requirePlatformContext(w, r) {
		return
	}
	if !s.sessionCanMutate(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{dashboardLiteralError: "only administrators can see the customers"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), customersTimeout)
	defer cancel()
	console, err := s.consoleSecret(ctx)
	if err != nil {
		writeDashboardUnavailable(w)
		return
	}
	if console == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{dashboardLiteralError: "this server has no customers"})
		return
	}
	var planes geassv1alpha1.GeassControlPlaneList
	if err := s.Client.List(asSystem(ctx), &planes, client.InNamespace(platform.CustomersNamespace)); err != nil {
		writeDashboardUnavailable(w)
		return
	}
	nodes, err := s.listNodes(ctx)
	if err != nil {
		writeDashboardUnavailable(w)
		return
	}
	value := func(key string) string { return strings.TrimSpace(string(console.Data[key])) }
	sources := s.customerSources(value(platform.ConsoleKeyAuthCA))
	facts := sources.read(ctx, value(platform.ConsoleKeyAuthURL), value(platform.ConsoleKeyAuthToken))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, buildCustomers(planes.Items, nodes, facts, sources.now()))
}

// signedUpCustomer is an organization as geass-auth describes it.
type signedUpCustomer struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	CreatedAt  time.Time `json:"createdAt"`
	OwnerName  string    `json:"ownerName"`
	OwnerEmail string    `json:"ownerEmail"`
	People     int       `json:"people"`
}

// firingAlert is an alert of the fleet. Tenant is empty when it is about the management server.
type firingAlert struct {
	tenant string
	customerAlert
}

// customerFacts is what the services answered. The keys are the control plane's tenant label, and for memory the name of
// the pod or the node.
type customerFacts struct {
	signedUp                                        []signedUpCustomer
	servers, backupAge, backupsOn, diskUsed, diskOf map[string]float64
	alerts                                          []firingAlert
	podMemory, nodeMemory                           map[string]int64
	missing                                         []string
}

func (f customerFacts) has(part string) bool { return !slices.Contains(f.missing, part) }

// read asks every service at once.
func (c *customerSources) read(ctx context.Context, authURL, authToken string) customerFacts {
	var facts customerFacts
	var mu sync.Mutex
	var wg sync.WaitGroup
	part := func(name string, read func() error) {
		wg.Go(func() {
			if err := read(); err != nil {
				ctrllog.FromContext(ctx).Error(err, "Could not read a part of the Customers page", "part", name)
				mu.Lock()
				facts.missing = append(facts.missing, name)
				mu.Unlock()
			}
		})
	}
	part(customerPartSignUp, func() (err error) {
		facts.signedUp, err = c.readSignedUp(ctx, authURL, authToken)
		return err
	})
	part(customerPartAlerts, func() (err error) {
		facts.alerts, err = c.readAlerts(ctx)
		return err
	})
	part(customerPartMetrics, func() error { return c.readMetrics(ctx, &facts) })
	part(customerPartMemory, func() error { return c.readMemory(ctx, &facts) })
	wg.Wait()
	slices.Sort(facts.missing)
	return facts
}

func (c *customerSources) readSignedUp(ctx context.Context, url, token string) ([]signedUpCustomer, error) {
	if url == "" || token == "" {
		return nil, errors.New("the console is not set up yet")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(url, "/")+"/internal/customers", bytes.NewReader([]byte("{}")))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Geass-Internal", "1")
	var out struct {
		Customers []signedUpCustomer `json:"customers"`
	}
	if err := getJSON(c.auth, req, &out); err != nil {
		return nil, fmt.Errorf("read the sign-up service: %w", err)
	}
	return out.Customers, nil
}

func (c *customerSources) readAlerts(ctx context.Context) ([]firingAlert, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.alerts+"/api/v2/alerts?active=true&silenced=false&inhibited=false", nil)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Labels      map[string]string `json:"labels"`
		Annotations map[string]string `json:"annotations"`
		StartsAt    time.Time         `json:"startsAt"`
	}
	if err := getJSON(c.http, req, &raw); err != nil {
		return nil, fmt.Errorf("read the fleet alerts: %w", err)
	}
	out := make([]firingAlert, 0, len(raw))
	for _, a := range raw {
		out = append(out, firingAlert{tenant: a.Labels[MetricsTenantLabel], customerAlert: customerAlert{
			Severity: a.Labels["severity"], Summary: cmp.Or(a.Annotations["summary"], a.Labels["alertname"]), Since: a.StartsAt,
		}})
	}
	slices.SortFunc(out, func(a, b firingAlert) int { return a.Since.Compare(b.Since) })
	return out, nil
}

func getJSON(httpClient *http.Client, req *http.Request, out any) error {
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("it answered %s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

func (c *customerSources) readMetrics(ctx context.Context, facts *customerFacts) error {
	for _, q := range []struct {
		into  *map[string]float64
		query string
	}{
		{&facts.servers, `count by (geass_tenant) (count by (geass_tenant, node) (machine_memory_bytes))`},
		{&facts.backupsOn, `max by (geass_tenant) (geass_control_plane_backups_on)`},
		{&facts.backupAge, `max by (geass_tenant) (geass_control_plane_backup_age_seconds)`},
		{&facts.diskUsed, `max by (geass_tenant) (geass_control_plane_disk_used_bytes)`},
		{&facts.diskOf, `max by (geass_tenant) (geass_control_plane_disk_limit_bytes)`},
	} {
		samples, err := c.metrics.QueryVector(ctx, q.query)
		if err != nil {
			return err
		}
		*q.into = map[string]float64{}
		for _, sample := range samples {
			(*q.into)[sample.Labels[MetricsTenantLabel]] = sample.Value
		}
	}
	return nil
}

// readMemory reads what the customers' pods and the management server's machines use, from K3s's metrics-server.
func (c *customerSources) readMemory(ctx context.Context, facts *customerFacts) error {
	type usage struct {
		Memory resource.Quantity `json:"memory"`
	}
	type item struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		// A node has one usage, and a pod has one for each container.
		Usage      usage `json:"usage"`
		Containers []struct {
			Usage usage `json:"usage"`
		} `json:"containers"`
	}
	for _, q := range []struct {
		into *map[string]int64
		path string
	}{
		{&facts.podMemory, "/namespaces/" + platform.CustomersNamespace + "/pods"},
		{&facts.nodeMemory, "/nodes"},
	} {
		raw, err := c.usage(ctx, q.path)
		if err != nil {
			return err
		}
		var list struct {
			Items []item `json:"items"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		*q.into = map[string]int64{}
		for _, one := range list.Items {
			total := one.Usage.Memory.Value()
			for _, container := range one.Containers {
				total += container.Usage.Memory.Value()
			}
			(*q.into)[one.Metadata.Name] = total
		}
	}
	return nil
}

// buildCustomers joins the organizations with their control planes. A control plane whose organization is not known, as
// when the sign-up service does not answer, is a row of its own.
func buildCustomers(planes []geassv1alpha1.GeassControlPlane, nodes []corev1.Node, facts customerFacts, now time.Time) customersReport {
	report := customersReport{Items: []customerView{}, Alerts: []customerAlert{}, Missing: []string{}}
	report.Missing = append(report.Missing, facts.missing...)
	for _, alert := range facts.alerts {
		if alert.tenant == "" {
			report.Alerts = append(report.Alerts, alert.customerAlert)
		}
	}
	var total, available int64
	for i := range nodes {
		if used, ok := facts.nodeMemory[nodes[i].Name]; ok {
			capacity := nodes[i].Status.Capacity.Memory().Value()
			total += capacity
			available += max(0, capacity-used)
		}
	}
	if total > 0 {
		report.MemoryTotalBytes, report.MemoryAvailableBytes = &total, &available
	}
	byOrganization := map[string]*geassv1alpha1.GeassControlPlane{}
	for i := range planes {
		if org := planes[i].Labels[platform.LabelCustomerOrganization]; org != "" {
			byOrganization[org] = &planes[i]
		}
	}
	known := map[string]bool{}
	for _, org := range facts.signedUp {
		view := customerView{ID: org.ID, Name: org.Name, OwnerName: org.OwnerName, OwnerEmail: org.OwnerEmail, People: org.People,
			SignedUpAt: &org.CreatedAt, Status: customerNoServer, Alerts: []customerAlert{}}
		if plane := byOrganization[org.ID]; plane != nil {
			known[plane.Name] = true
			view.measure(plane, facts, now)
		}
		report.Items = append(report.Items, view)
	}
	for i := range planes {
		plane := &planes[i]
		if known[plane.Name] {
			continue
		}
		view := customerView{ID: plane.Name, Name: plane.Name, Alerts: []customerAlert{}}
		view.measure(plane, facts, now)
		report.Items = append(report.Items, view)
	}
	slices.SortFunc(report.Items, func(a, b customerView) int {
		return cmp.Or(
			cmp.Compare(slices.Index(customerStatusOrder, a.Status), slices.Index(customerStatusOrder, b.Status)),
			strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(a.ID, b.ID),
		)
	})
	return report
}

// measure fills in how the customer's control plane is doing.
func (v *customerView) measure(plane *geassv1alpha1.GeassControlPlane, facts customerFacts, now time.Time) {
	tenant := plane.Namespace + "/" + plane.Name
	v.ControlPlane = plane.Name
	v.Version = imageTag(plane.Status.OperatorImage)
	for _, alert := range facts.alerts {
		if alert.tenant == tenant {
			// The alerts name the control plane, and the page names the customer.
			alert.Summary = strings.ReplaceAll(alert.Summary, tenant, v.Name)
			v.Alerts = append(v.Alerts, alert.customerAlert)
		}
	}
	limits := platform.ControlPlaneResources(plane.Spec.Resources).Limits
	v.CPULimitMillis, v.MemoryLimitBytes = limits.Cpu().MilliValue(), limits.Memory().Value()
	// A paused control plane sends no measurements, which says nothing about the customer's servers.
	if facts.has(customerPartMetrics) && !plane.Spec.Paused {
		servers := int64(facts.servers[tenant])
		v.Servers = &servers
	}
	number := func(from map[string]float64) *int64 {
		if value, ok := from[tenant]; ok {
			whole := int64(value)
			return &whole
		}
		return nil
	}
	v.DiskUsedBytes, v.DiskLimitBytes = number(facts.diskUsed), number(facts.diskOf)
	if on, ok := facts.backupsOn[tenant]; ok {
		backups := on == 1
		v.BackupsOn = &backups
	}
	if age, ok := facts.backupAge[tenant]; ok {
		at := now.Add(-time.Duration(age) * time.Second).Truncate(time.Second)
		v.LastBackupAt = &at
	}
	for pod, used := range facts.podMemory {
		if strings.HasPrefix(pod, plane.Name+"-") {
			if v.MemoryBytes == nil {
				v.MemoryBytes = new(int64)
			}
			*v.MemoryBytes += used
		}
	}

	ready, since := false, plane.CreationTimestamp.Time
	if condition := meta.FindStatusCondition(plane.Status.Conditions, "Ready"); condition != nil {
		ready = condition.Status == metav1.ConditionTrue
		if condition.LastTransitionTime.After(since) {
			since = condition.LastTransitionTime.Time
		}
		if plane.Spec.Paused && condition.Reason == platform.ControlPlaneReasonPaused {
			v.PausedAt = &since
		}
	}
	switch {
	case plane.Spec.Paused:
		v.Status = customerPaused
	case !ready && now.Sub(since) < customerStartsWithin:
		v.Status = customerStarting
	case !ready:
		v.Status = customerDown
	case len(v.Alerts) > 0:
		v.Status = customerAttention
	case !facts.has(customerPartAlerts):
		v.Status = customerUnknown
	case v.Servers != nil && *v.Servers == 0:
		v.Status = customerNoServer
	default:
		v.Status = customerHealthy
	}
}

// imageTag is the release an image names, or "".
func imageTag(image string) string {
	image, _, _ = strings.Cut(image, "@")
	name := image[strings.LastIndex(image, "/")+1:]
	_, tag, _ := strings.Cut(name, ":")
	return tag
}
