package clusterdial

import (
	"context"
	"fmt"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestAServiceNameIsReadFromADialAddress(t *testing.T) {
	for address, want := range map[string]Service{
		"geass-objectstore.geass-system.svc:3903":               {Name: "geass-objectstore", Namespace: "geass-system", Port: 3903},
		"web.shop-dev.svc.cluster.local:8080":                   {Name: "web", Namespace: "shop-dev", Port: 8080},
		"Prometheus.Monitoring.SVC.cluster.local.:9090":         {Name: "prometheus", Namespace: "monitoring", Port: 9090},
		"keda-proxy.keda.svc.cluster.local:8080":                {Name: "keda-proxy", Namespace: "keda", Port: 8080},
		"geass-logs.geass-logging.svc:9428":                     {Name: "geass-logs", Namespace: "geass-logging", Port: 9428},
		"alertmanager-operated.monitoring.svc:9093":             {Name: "alertmanager-operated", Namespace: "monitoring", Port: 9093},
		"geass-objectstore.geass-system.svc.cluster.local:3900": {Name: "geass-objectstore", Namespace: "geass-system", Port: 3900},
	} {
		got, ok := ParseAddress(address)
		require.True(t, ok, address)
		require.Equal(t, want, got, address)
	}
	for _, address := range []string{
		"api.github.com:443", "s3.eu-north-1.amazonaws.com:443", "10.43.0.10:6443", "web.svc:80",
		"a.b.c.svc:80", "web.shop.svc", "web.shop.svc:http", "evil.svc.example.com:443",
	} {
		_, ok := ParseAddress(address)
		require.False(t, ok, address)
	}
}

func serviceWithSlices(ready, notReady string) []client.Object {
	no := false
	return []client.Object{
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: "store", Namespace: "geass-system"},
			Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{
				{Name: "s3", Port: 3900, TargetPort: intstr.FromInt32(3900)},
				{Name: "admin", Port: 3903, TargetPort: intstr.FromString("admin")},
			}},
		},
		&discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{Name: "store-abc", Namespace: "geass-system",
				Labels: map[string]string{discoveryv1.LabelServiceName: "store"}},
			AddressType: discoveryv1.AddressTypeIPv4,
			Ports:       []discoveryv1.EndpointPort{{Name: ptr("s3"), Port: ptr(int32(3900))}, {Name: ptr("admin"), Port: ptr(int32(13903))}},
			Endpoints: []discoveryv1.Endpoint{
				{Addresses: []string{"10.42.1.4"}, Conditions: discoveryv1.EndpointConditions{Ready: &no},
					TargetRef: &corev1.ObjectReference{Kind: "Pod", Name: notReady}},
				{Addresses: []string{"10.42.1.5"}, TargetRef: &corev1.ObjectReference{Kind: "Pod", Name: ready}},
			},
		},
	}
}

func ptr[T any](v T) *T { return &v }

func fakeReader(t *testing.T, objs ...client.Object) client.Reader {
	t.Helper()
	return fake.NewClientBuilder().WithScheme(clientgoscheme.Scheme).WithObjects(objs...).Build()
}

func TestAServiceResolvesToAReadyPodAndItsTargetPort(t *testing.T) {
	reader := fakeReader(t, serviceWithSlices("store-1", "store-0")...)

	pod, port, err := Resolve(context.Background(), reader, Service{Name: "store", Namespace: "geass-system", Port: 3903})
	require.NoError(t, err)
	require.Equal(t, "store-1", pod, "the pod that is not ready is skipped")
	require.Equal(t, int32(13903), port, "the pod's port for the Service's admin port")

	_, _, err = Resolve(context.Background(), reader, Service{Name: "store", Namespace: "geass-system", Port: 9999})
	require.ErrorContains(t, err, "no TCP port 9999")
}

func TestAServiceWithNoReadyPodIsNotDialed(t *testing.T) {
	objs := serviceWithSlices("store-1", "store-0")
	objs[1].(*discoveryv1.EndpointSlice).Endpoints = objs[1].(*discoveryv1.EndpointSlice).Endpoints[:1]
	_, _, err := Resolve(context.Background(), fakeReader(t, objs...), Service{Name: "store", Namespace: "geass-system", Port: 3900})
	require.ErrorContains(t, err, "no ready pod")
}

func TestOnlyServiceNamesGoThroughTheAPIServer(t *testing.T) {
	var direct, forwarded []string
	d := &Dialer{
		Reader: fakeReader(t, serviceWithSlices("store-1", "store-0")...),
		Direct: func(ctx context.Context, network, address string) (net.Conn, error) {
			direct = append(direct, address)
			c, _ := net.Pipe()
			return c, nil
		},
		Forward: func(ctx context.Context, namespace, pod string, port int32) (net.Conn, error) {
			forwarded = append(forwarded, fmt.Sprintf("%s/%s:%d", namespace, pod, port))
			c, _ := net.Pipe()
			return c, nil
		},
	}
	for _, address := range []string{"api.github.com:443", "store.geass-system.svc:3900", "store.geass-system.svc.cluster.local:3903"} {
		conn, err := d.DialContext(context.Background(), "tcp", address)
		require.NoError(t, err, address)
		_ = conn.Close()
	}
	require.Equal(t, []string{"api.github.com:443"}, direct)
	require.Equal(t, []string{"geass-system/store-1:3900", "geass-system/store-1:13903"}, forwarded)

	_, err := d.DialContext(context.Background(), "tcp", "missing.geass-system.svc:80")
	require.ErrorContains(t, err, "through the API server")
}
