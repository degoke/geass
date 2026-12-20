package console

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/internal/controller"
	"github.com/degoke/geass/pkg/platform"
)

// The Secret in the control plane host's namespace that sets the console up. The installer writes it.
const (
	SecretName   = "console"
	KeyHost      = "host"
	KeyDomain    = "domain"
	KeyAddress   = "address"
	KeyAuthURL   = "auth-url"
	KeyAuthToken = "auth-token"
	KeyAuthCA    = "auth-ca"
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
	// DashboardsSecret names the Secret whose "domain" is the dashboards wildcard domain.
	DashboardsSecret string

	mu      sync.Mutex
	config  Config
	handler http.Handler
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

func (s *Server) current(ctx context.Context) (http.Handler, error) {
	secret := &corev1.Secret{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: SecretName}, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	value := func(key string) string { return strings.TrimSpace(string(secret.Data[key])) }
	config := Config{
		Host: value(KeyHost), Domain: value(KeyDomain), Address: value(KeyAddress),
		AuthURL: strings.TrimSuffix(value(KeyAuthURL), "/"), AuthToken: value(KeyAuthToken), Namespace: value(KeyNamespace),
		AuthCA: value(KeyAuthCA),
	}
	if config.Namespace == "" {
		config.Namespace = defaultNamespace
	}
	config.MaxControlPlanes, _ = strconv.Atoi(value(KeyMaxControlPlanes))
	config.MaxNewPerHour, _ = strconv.Atoi(value(KeyMaxNewPerHour))
	if config.Host == "" || config.Domain == "" || config.Address == "" || config.AuthURL == "" || config.AuthToken == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handler != nil && s.config == config {
		return s.handler, nil
	}
	h, err := (&Console{Client: s.Client, Config: config}).Handler()
	if err != nil {
		return nil, err
	}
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
		return srv.Shutdown(shutdown)
	case err := <-errs:
		return err
	}
}

// NeedLeaderElection is false: the console serves from every replica.
func (s *Server) NeedLeaderElection() bool { return false }

func (s *Server) keepIngress(ctx context.Context) {
	log := logf.FromContext(ctx).WithName("console")
	for {
		if err := s.ensureIngress(ctx); err != nil {
			log.Error(err, "Could not apply the console Ingress")
		}
		if err := s.deleteOldTokens(ctx); err != nil {
			log.Error(err, "Could not delete old join tokens")
		}
		if err := s.refreshAuthSecrets(ctx); err != nil {
			log.Error(err, "Could not update the geass-auth settings of customers' operators")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// ensureIngress publishes the console at its host. A host under the dashboards wildcard domain uses that certificate;
// any other host gets its own from Let's Encrypt.
func (s *Server) ensureIngress(ctx context.Context) error {
	secret := &corev1.Secret{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: SecretName}, secret); err != nil {
		return client.IgnoreNotFound(err)
	}
	host := strings.TrimSpace(string(secret.Data[KeyHost]))
	if host == "" {
		return nil
	}
	wildcard := ""
	dashboards := &corev1.Secret{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: s.DashboardsSecret}, dashboards); err == nil {
		wildcard = strings.TrimSpace(string(dashboards.Data["domain"]))
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	ing := &networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: SecretName, Namespace: s.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, s.Client, ing, func() error {
		prefix := networkingv1.PathTypePrefix
		ing.Labels = map[string]string{"app.kubernetes.io/name": "geass", "app.kubernetes.io/component": "console"}
		tls := networkingv1.IngressTLS{Hosts: []string{host}}
		if label, ok := strings.CutSuffix(host, "."+wildcard); wildcard != "" && ok && label != "" && !strings.Contains(label, ".") {
			delete(ing.Annotations, certManagerIssuerAnnotation)
		} else {
			tls.SecretName = SecretName + "-tls"
			metav1.SetMetaDataAnnotation(&ing.ObjectMeta, certManagerIssuerAnnotation, platform.ClusterIssuerName)
		}
		ing.Spec.TLS = []networkingv1.IngressTLS{tls}
		ing.Spec.Rules = []networkingv1.IngressRule{{
			Host: host,
			IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{
				Paths: []networkingv1.HTTPIngressPath{{
					Path: "/", PathType: &prefix,
					Backend: networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{
						Name: ServiceName, Port: networkingv1.ServiceBackendPort{Name: "http"},
					}},
				}},
			}},
		}}
		return nil
	})
	return err
}

// deleteOldTokens deletes join tokens that were used, or expired a day ago or more.
func (s *Server) deleteOldTokens(ctx context.Context) error {
	secret := &corev1.Secret{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: SecretName}, secret); err != nil {
		return client.IgnoreNotFound(err)
	}
	namespace := strings.TrimSpace(string(secret.Data[KeyNamespace]))
	if namespace == "" {
		namespace = defaultNamespace
	}
	return deleteOldTokens(ctx, s.Client, namespace, time.Now())
}

// refreshAuthSecrets keeps each organization's geass-auth settings in step with the console's, such as after geass-auth
// moved to HTTPS. The host restarts an operator whose settings changed.
func (s *Server) refreshAuthSecrets(ctx context.Context) error {
	if _, err := s.current(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	config := s.config
	s.mu.Unlock()
	if config.AuthURL == "" {
		return nil
	}
	var planes geassv1alpha1.GeassControlPlaneList
	if err := s.Client.List(ctx, &planes, client.InNamespace(config.Namespace)); err != nil {
		return err
	}
	c := &Console{Client: s.Client, Config: config}
	for i := range planes.Items {
		org := planes.Items[i].Labels[LabelOrganization]
		if org == "" || ControlPlaneName(org) != planes.Items[i].Name || !planes.Items[i].DeletionTimestamp.IsZero() {
			continue
		}
		if err := c.ensureAuthSecret(ctx, org); err != nil {
			return err
		}
	}
	return nil
}
