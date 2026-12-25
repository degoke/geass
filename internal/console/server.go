package console

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/internal/controller"
	"github.com/degoke/geass/pkg/audit"
	"github.com/degoke/geass/pkg/platform"
)

// The Secret in the control plane host's namespace that sets the console up. The installer writes it.
const (
	SecretName   = platform.ConsoleSecretName
	KeyHost      = "host"
	KeyDomain    = "domain"
	KeyAddress   = "address"
	KeyAuthURL   = platform.ConsoleKeyAuthURL
	KeyAuthToken = platform.ConsoleKeyAuthToken
	KeyAuthCA    = platform.ConsoleKeyAuthCA
	// KeyNamespace is where customers' control planes are. Empty means geass-customers.
	KeyNamespace     = "namespace"
	defaultNamespace = controller.CustomersNamespace
	// KeyMaxControlPlanes and KeyMaxNewPerHour limit new clusters. Empty means the defaults.
	KeyMaxControlPlanes = "max-control-planes"
	KeyMaxNewPerHour    = "max-new-per-hour"
	// ServiceName is the Service in front of the control plane host's console port.
	ServiceName                 = "geass-console"
	certManagerIssuerAnnotation = "cert-manager.io/cluster-issuer"
)

// Server serves the console with the settings in its Secret, read again on each request so that a changed Secret
// counts without a restart.
type Server struct {
	Client    client.Client
	Namespace string
	// Addr is where the console listens, such as :8087.
	Addr string

	mu      sync.Mutex
	config  Config
	handler http.Handler

	// audit outlives a change of settings, with the records that wait.
	audit      *audit.Recorder
	auditStore auditStore
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	headers := w.Header()
	headers.Set("Strict-Transport-Security", "max-age=31536000")
	headers.Set("Referrer-Policy", "no-referrer")
	headers.Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path == "/healthz" {
		w.WriteHeader(http.StatusOK)
		return
	}
	h, err := s.current(r.Context())
	if err != nil {
		http.Error(w, "Something went wrong. Try again in a minute.", http.StatusInternalServerError)
		return
	}
	if h == nil {
		http.NotFound(w, r)
		return
	}
	h.ServeHTTP(w, r)
}

// readConfig reads the console Secret. ok is false while it is not complete.
func (s *Server) readConfig(ctx context.Context) (config Config, ok bool, err error) {
	secret := &corev1.Secret{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: SecretName}, secret); err != nil {
		return Config{}, false, client.IgnoreNotFound(err)
	}
	value := func(key string) string { return strings.TrimSpace(string(secret.Data[key])) }
	config = Config{
		Host: value(KeyHost), Domain: value(KeyDomain), Address: value(KeyAddress),
		AuthURL: strings.TrimSuffix(value(KeyAuthURL), "/"), AuthToken: value(KeyAuthToken), Namespace: value(KeyNamespace),
		AuthCA: value(KeyAuthCA),
	}
	if config.Namespace == "" {
		config.Namespace = defaultNamespace
	}
	config.MaxControlPlanes, _ = strconv.Atoi(value(KeyMaxControlPlanes))
	config.MaxNewPerHour, _ = strconv.Atoi(value(KeyMaxNewPerHour))
	ok = config.Host != "" && config.Domain != "" && config.Address != "" && config.AuthURL != "" && config.AuthToken != ""
	return config, ok, nil
}

func (s *Server) current(ctx context.Context) (http.Handler, error) {
	config, ok, err := s.readConfig(ctx)
	if err != nil || !ok {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handler != nil && s.config == config {
		return s.handler, nil
	}
	if s.audit == nil {
		s.audit = &audit.Recorder{Store: &s.auditStore, Log: logf.Log.WithName("audit")}
	}
	c := &Console{Client: s.Client, Config: config, Audit: s.audit}
	h, err := c.Handler()
	if err != nil {
		return nil, err
	}
	s.auditStore.console.Store(c)
	s.config, s.handler = config, h
	return h, nil
}

// Start serves the console on addr until ctx ends, and keeps its Ingress in place. Every replica serves.
func (s *Server) Start(ctx context.Context) error {
	go s.keepIngress(ctx)
	srv := &http.Server{Addr: s.Addr, Handler: s, ReadHeaderTimeout: 10 * time.Second}
	errs := make(chan error, 1)
	go func() { errs <- srv.ListenAndServe() }()
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := srv.Shutdown(shutdown)
		s.closeAudit()
		return err
	case err := <-errs:
		return err
	}
}

func (s *Server) closeAudit() {
	s.mu.Lock()
	recorder := s.audit
	s.mu.Unlock()
	if recorder != nil {
		recorder.Close(auditShutdown)
	}
}

// NeedLeaderElection is false: the console serves from every replica.
func (s *Server) NeedLeaderElection() bool { return false }

func (s *Server) keepIngress(ctx context.Context) {
	log := logf.FromContext(ctx).WithName("console")
	for {
		if err := s.tend(ctx); err != nil {
			log.Error(err, "Could not tend the console")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// tend keeps the console's Ingresses in place, gives each organization its host, and deletes old join tokens.
func (s *Server) tend(ctx context.Context) error {
	config, ok, err := s.readConfig(ctx)
	if err != nil || config.Host == "" {
		return err
	}
	if err := s.ensureIngress(ctx, config.Host); err != nil {
		return fmt.Errorf("apply the console Ingress: %w", err)
	}
	if !ok {
		return nil
	}
	var all geassv1alpha1.GeassControlPlaneList
	if err := s.Client.List(ctx, &all, client.InNamespace(config.Namespace)); err != nil {
		return err
	}
	c := &Console{Client: s.Client, Config: config}
	kept := map[string]bool{}
	for i := range all.Items {
		cp := &all.Items[i]
		if cp.Labels[LabelOrganization] == "" || !cp.DeletionTimestamp.IsZero() {
			continue
		}
		if err := c.tendOrganization(ctx, cp); err != nil {
			return fmt.Errorf("tend %s: %w", cp.Name, err)
		}
		if err := s.ensureOrganizationIngress(ctx, cp); err != nil {
			return fmt.Errorf("apply the Ingress of %s: %w", cp.Name, err)
		}
		kept[organizationIngressName(cp.Name)] = true
	}
	if err := s.deleteOrganizationIngresses(ctx, kept); err != nil {
		return err
	}
	return deleteOldTokens(ctx, s.Client, config.Namespace, time.Now())
}

// ensureIngress publishes the console at its host, with a certificate from Let's Encrypt.
func (s *Server) ensureIngress(ctx context.Context, host string) error {
	ing := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: SecretName, Namespace: s.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, s.Client, ing, func() error {
		ing.Labels = consoleLabels()
		metav1.SetMetaDataAnnotation(&ing.ObjectMeta, certManagerIssuerAnnotation, platform.ClusterIssuerName)
		ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{host}, SecretName: SecretName + "-tls"}}
		ing.Spec.Rules = []networkingv1.IngressRule{consoleRule(host)}
		return nil
	})
	return err
}

// ensureOrganizationIngress publishes the organization's host for its GitHub webhooks only.
func (s *Server) ensureOrganizationIngress(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) error {
	host := cp.Annotations[AnnotationHost]
	if host == "" {
		return nil
	}
	name := organizationIngressName(cp.Name)
	ing := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: s.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, s.Client, ing, func() error {
		ing.Labels = organizationIngressLabels()
		metav1.SetMetaDataAnnotation(&ing.ObjectMeta, certManagerIssuerAnnotation, platform.ClusterIssuerName)
		ing.Spec.TLS = []networkingv1.IngressTLS{{Hosts: []string{host}, SecretName: name + "-tls"}}
		rule := consoleRule(host)
		exact := networkingv1.PathTypeExact
		rule.HTTP.Paths[0].Path = githubWebhookPath
		rule.HTTP.Paths[0].PathType = &exact
		ing.Spec.Rules = []networkingv1.IngressRule{rule}
		return nil
	})
	return err
}

// deleteOrganizationIngresses deletes the Ingresses of organizations that have no control plane, and their
// certificates, which cert-manager keeps.
func (s *Server) deleteOrganizationIngresses(ctx context.Context, kept map[string]bool) error {
	var list networkingv1.IngressList
	if err := s.Client.List(ctx, &list, client.InNamespace(s.Namespace), client.MatchingLabels(organizationIngressLabels())); err != nil {
		return err
	}
	for i := range list.Items {
		if kept[list.Items[i].Name] {
			continue
		}
		if err := client.IgnoreNotFound(s.Client.Delete(ctx, &list.Items[i])); err != nil {
			return err
		}
		tls := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: list.Items[i].Name + "-tls", Namespace: s.Namespace}}
		if err := client.IgnoreNotFound(s.Client.Delete(ctx, tls)); err != nil {
			return err
		}
	}
	return nil
}

func organizationIngressName(controlPlane string) string { return "org-" + controlPlane }

func organizationIngressLabels() map[string]string {
	return map[string]string{"app.kubernetes.io/name": "geass", "app.kubernetes.io/component": "organization-host"}
}

func consoleLabels() map[string]string {
	return map[string]string{"app.kubernetes.io/name": "geass", "app.kubernetes.io/component": "console"}
}

func consoleRule(host string) networkingv1.IngressRule {
	prefix := networkingv1.PathTypePrefix
	return networkingv1.IngressRule{
		Host: host,
		IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{
			Paths: []networkingv1.HTTPIngressPath{{
				Path: "/", PathType: &prefix,
				Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
					Name: ServiceName, Port: networkingv1.ServiceBackendPort{Name: "http"},
				}},
			}},
		}},
	}
}
