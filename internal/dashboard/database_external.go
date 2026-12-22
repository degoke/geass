package dashboard

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/platform"
)

// annotationExternalPasswordChanged makes the operator read a changed password at once: it does not watch the Secret.
const annotationExternalPasswordChanged = "geass.dev/external-password-changed"

// externalConnectionFields are the settings of a database that Geass connects to and does not run.
var externalConnectionFields = []string{"engine", "host", "port", "databaseName", formUsername, "password"}

func externalPasswordSecretName(database string) string { return database + "-external" }

// databaseConnects reports whether Geass connects to an existing server for this database, rather than running or creating one.
func databaseConnects(db *geassv1alpha1.GeassDatabase) bool {
	return db.Spec.Placement == geassv1alpha1.DatabasePlacementExternal && db.Spec.Mode != geassv1alpha1.DatabaseModeCreate
}

// externalConnectionMissing is what a database that connects to an existing server still needs before it can deploy.
func externalConnectionMissing(db *geassv1alpha1.GeassDatabase) string {
	if !databaseConnects(db) {
		return ""
	}
	if strings.TrimSpace(db.Spec.ExternalHost) == "" || strings.TrimSpace(db.Spec.Username) == "" ||
		db.Spec.PasswordSecretRef == nil || db.Spec.PasswordSecretRef.Name == "" {
		return "Enter the host, username, and password in settings before you deploy"
	}
	return ""
}

type externalConnection struct {
	engine       geassv1alpha1.GeassDatabaseEngine
	host         string
	port         int32
	databaseName string
	username     string
	password     string
}

// externalConnectionFromForm reads and checks the connection settings of a database that connects to an existing server.
// requirePassword is false when a password is already stored.
func externalConnectionFromForm(r *http.Request, requirePassword bool) (externalConnection, error) {
	conn := externalConnection{
		host:         strings.ToLower(strings.TrimSpace(r.FormValue("host"))),
		databaseName: strings.TrimSpace(r.FormValue("databaseName")),
		username:     strings.TrimSpace(r.FormValue(formUsername)),
		password:     r.FormValue("password"),
	}
	switch strings.TrimSpace(r.FormValue("engine")) {
	case "", string(geassv1alpha1.DatabaseEnginePostgres):
		conn.engine = geassv1alpha1.DatabaseEnginePostgres
	case string(geassv1alpha1.DatabaseEngineMySQL):
		conn.engine = geassv1alpha1.DatabaseEngineMySQL
	default:
		return conn, platform.UserError("Engine must be Postgres or MySQL")
	}
	if conn.host == "" {
		return conn, platform.UserError("Host is required")
	}
	if err := validateExternalHost(conn.host); err != nil {
		return conn, err
	}
	port, err := externalPortFromForm(r.FormValue("port"))
	if err != nil {
		return conn, err
	}
	conn.port = port
	if strings.ContainsFunc(conn.databaseName, isSpaceOrControl) || len(conn.databaseName) > 63 {
		return conn, platform.UserError("Database name must be 63 characters or fewer, with no spaces")
	}
	if conn.username == "" {
		return conn, platform.UserError("Username is required")
	}
	if requirePassword && conn.password == "" {
		return conn, platform.UserError("Password is required")
	}
	return conn, nil
}

func isSpaceOrControl(r rune) bool { return r <= ' ' || r == 0x7f }

// validateExternalHost accepts a hostname or an IP address, with no scheme, port, or path.
func validateExternalHost(host string) error {
	if net.ParseIP(host) != nil || len(validation.IsDNS1123Subdomain(host)) == 0 {
		return nil
	}
	return platform.UserError("Host must be a hostname or IP address, with no scheme or port")
}

func externalPortFromForm(value string) (int32, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return 0, platform.UserError("Port must be a number from 1 to 65535")
	}
	return int32(port), nil
}

// applyExternalConnection puts the connection settings, but never the password, in the spec.
func applyExternalConnection(db *geassv1alpha1.GeassDatabase, conn externalConnection) {
	db.Spec.Engine = conn.engine
	db.Spec.Mode = geassv1alpha1.DatabaseModeConnect
	db.Spec.ExternalHost = conn.host
	db.Spec.ExternalPort = conn.port
	db.Spec.DatabaseName = conn.databaseName
	db.Spec.Username = conn.username
}

// saveExternalPassword stores the password in a Secret beside the database, owned by it so that it goes when the database goes.
func (s *Server) saveExternalPassword(ctx context.Context, db *geassv1alpha1.GeassDatabase, password string) error {
	key := client.ObjectKey{Name: externalPasswordSecretName(db.Name), Namespace: db.Namespace}
	return retry.RetryOnConflict(writeRetry, func() error {
		secret := &corev1.Secret{}
		err := s.Client.Get(asSystem(ctx), key, secret)
		exists := err == nil
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		if !exists {
			secret = &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Labels: map[string]string{platform.LabelManagedBy: platform.ManagedByValue}},
				Type:       corev1.SecretTypeOpaque,
			}
		}
		secret.Data = map[string][]byte{platform.ConnectionKeyPassword: []byte(password)}
		if db.UID != "" {
			if err := controllerutil.SetOwnerReference(db, secret, s.Client.Scheme()); err != nil {
				return err
			}
		}
		if exists {
			return s.Client.Update(asSystem(ctx), secret)
		}
		return s.Client.Create(asSystem(ctx), secret)
	})
}

func externalPasswordRef(database string) *corev1.SecretKeySelector {
	return &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: externalPasswordSecretName(database)},
		Key:                  platform.ConnectionKeyPassword,
	}
}

func markExternalPasswordChanged(db *geassv1alpha1.GeassDatabase, at time.Time) {
	if db.Annotations == nil {
		db.Annotations = map[string]string{}
	}
	db.Annotations[annotationExternalPasswordChanged] = at.UTC().Format(time.RFC3339Nano)
}
