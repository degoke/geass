package controller

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

// datastoreFinalizer keeps a control plane, and the Secrets with its datastore endpoint and its bucket key, until the
// customer's database is dropped from the shared PostgreSQL and the copies of its datastore are deleted.
const datastoreFinalizer = "geass.dev/datastore"

// kineDefaultDatabase is the database kine uses when the endpoint names none.
const kineDefaultDatabase = "kubernetes"

// DropDatastoreFunc drops the database that a datastore endpoint names.
type DropDatastoreFunc func(ctx context.Context, endpoint string) error

// ensureDatastoreFinalizers adds the finalizer to a control plane with a datastore, and to its endpoint Secret, so that a
// deleted namespace keeps the endpoint until the database is dropped.
func (r *GeassControlPlaneReconciler) ensureDatastoreFinalizers(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) error {
	if controllerutil.AddFinalizer(cp, datastoreFinalizer) {
		if err := r.Update(ctx, cp); err != nil {
			return err
		}
	}
	if cp.Spec.Datastore == nil {
		return nil
	}
	secret := &corev1.Secret{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: cp.Spec.Datastore.EndpointSecretRef.Name}, secret); err != nil {
		return client.IgnoreNotFound(err)
	}
	if controllerutil.AddFinalizer(secret, datastoreFinalizer) {
		return r.Update(ctx, secret)
	}
	return nil
}

// finalizeDatastore stops the K3s server, so that kine cannot make the database again, and then drops the database.
func (r *GeassControlPlaneReconciler) finalizeDatastore(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(cp, datastoreFinalizer) {
		return ctrl.Result{}, nil
	}
	// In the foreground, each stays until its pods are gone. The operator goes first: it sends metrics until it stops.
	for _, obj := range []client.Object{
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: customerOperatorName(cp), Namespace: cp.Namespace}},
		&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: cp.Name, Namespace: cp.Namespace}},
	} {
		err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj)
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return ctrl.Result{}, err
		}
		if obj.GetDeletionTimestamp().IsZero() {
			if err := r.Delete(ctx, obj, client.PropagationPolicy(metav1.DeletePropagationForeground)); client.IgnoreNotFound(err) != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
	}

	if err := r.dropDatastore(ctx, cp); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.deleteDatastoreBackup(ctx, cp); err != nil {
		return ctrl.Result{}, err
	}
	if r.MetricsStore != "" {
		if err := DeleteTenantMetrics(ctx, r.MetricsHTTP, r.MetricsStore, controlPlaneTenant(cp)); err != nil {
			return ctrl.Result{}, fmt.Errorf("delete the customer's metrics: %w", err)
		}
	}
	controllerutil.RemoveFinalizer(cp, datastoreFinalizer)
	return ctrl.Result{}, r.Update(ctx, cp)
}

func (r *GeassControlPlaneReconciler) dropDatastore(ctx context.Context, cp *geassv1alpha1.GeassControlPlane) error {
	if cp.Spec.Datastore == nil {
		return nil
	}
	log := logf.FromContext(ctx)
	secret := &corev1.Secret{}
	ref := cp.Spec.Datastore.EndpointSecretRef
	err := r.Get(ctx, client.ObjectKey{Namespace: cp.Namespace, Name: ref.Name}, secret)
	switch {
	case apierrors.IsNotFound(err):
		log.Info("Left the datastore database: its endpoint Secret is gone", "secret", ref.Name)
	case err != nil:
		return err
	default:
		drop := r.DropDatastore
		if drop == nil {
			drop = dropKineDatabase
		}
		if err := drop(ctx, string(secret.Data[ref.Key])); err != nil {
			return fmt.Errorf("drop the customer's database from the datastore: %w", err)
		}
		log.Info("Dropped the datastore database of the control plane")
		if controllerutil.RemoveFinalizer(secret, datastoreFinalizer) {
			return client.IgnoreNotFound(r.Update(ctx, secret))
		}
	}
	return nil
}

// kineDatabase is the database an endpoint names, and the endpoint of the server's maintenance database.
func kineDatabase(endpoint string) (database, maintenance string, err error) {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", "", errors.New("the datastore endpoint is not a postgres:// URL")
	}
	database = strings.TrimPrefix(u.Path, "/")
	if database == "" {
		database = kineDefaultDatabase
	}
	switch database {
	case "postgres", "template0", "template1":
		return "", "", fmt.Errorf("the datastore endpoint names the %s database, which is not dropped", database)
	}
	u.Path = "/postgres"
	return database, u.String(), nil
}

// dropKineDatabase drops the database, and refuses one that holds a table other than kine's.
func dropKineDatabase(ctx context.Context, endpoint string) error {
	database, maintenance, err := kineDatabase(endpoint)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, maintenance)
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close(context.Background()) }()
	var exists bool
	if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", database).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	own, err := pgx.Connect(ctx, endpoint)
	if err != nil {
		return err
	}
	var others int
	err = own.QueryRow(ctx, "SELECT count(*) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema') AND tablename <> 'kine'").Scan(&others)
	_ = own.Close(context.Background())
	if err != nil {
		return err
	}
	if others > 0 {
		return fmt.Errorf("the database %s holds %d tables that are not kine's, so it is not dropped", database, others)
	}
	_, err = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{database}.Sanitize()+" WITH (FORCE)")
	return err
}
