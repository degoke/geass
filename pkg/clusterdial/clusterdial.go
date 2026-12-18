// Package clusterdial connects a process outside a cluster to the cluster's Services. Each connection is a port-forward
// through the API server to a ready pod behind the Service, so it reaches pods on any node the API server reaches.
package clusterdial

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
	"k8s.io/streaming/pkg/httpstream"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// DialFunc is the shape of net.Dialer.DialContext.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Dialer sends a connection to a Service name (name.namespace.svc, optionally .cluster.local) through the API server,
// and every other connection to Direct.
type Dialer struct {
	Config *rest.Config
	// Reader reads Services and EndpointSlices.
	Reader client.Reader
	// Direct dials every address that is not a Service name.
	Direct DialFunc
	// Forward opens a connection to a pod's port. Nil port-forwards through the API server.
	Forward func(ctx context.Context, namespace, pod string, port int32) (net.Conn, error)

	once      sync.Once
	clientset *kubernetes.Clientset
	initErr   error
}

// Service is a Service name and port, as a dial address names them.
type Service struct {
	Name, Namespace string
	Port            int32
}

// ParseAddress reads a Service from a dial address, and reports whether the address names one.
func ParseAddress(address string) (Service, bool) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return Service{}, false
	}
	port, err := strconv.ParseInt(portText, 10, 32)
	if err != nil || port <= 0 {
		return Service{}, false
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	host = strings.TrimSuffix(host, ".cluster.local")
	labels := strings.Split(host, ".")
	if len(labels) != 3 || labels[2] != "svc" || labels[0] == "" || labels[1] == "" {
		return Service{}, false
	}
	return Service{Name: labels[0], Namespace: labels[1], Port: int32(port)}, true
}

// DialContext dials address, through the API server when it is a Service name.
func (d *Dialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	svc, ok := ParseAddress(address)
	if !ok || !strings.HasPrefix(network, "tcp") {
		if d.Direct != nil {
			return d.Direct(ctx, network, address)
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	pod, port, err := Resolve(ctx, d.Reader, svc)
	if err != nil {
		return nil, fmt.Errorf("dial %s through the API server: %w", address, err)
	}
	forward := d.Forward
	if forward == nil {
		forward = d.portForward
	}
	conn, err := forward(ctx, svc.Namespace, pod, port)
	if err != nil {
		return nil, fmt.Errorf("dial %s through the API server: %w", address, err)
	}
	return conn, nil
}

// Resolve finds a ready pod behind the Service and the pod's port for the Service's port.
func Resolve(ctx context.Context, reader client.Reader, svc Service) (string, int32, error) {
	service := &corev1.Service{}
	if err := reader.Get(ctx, client.ObjectKey{Namespace: svc.Namespace, Name: svc.Name}, service); err != nil {
		return "", 0, err
	}
	var portName string
	found := false
	for _, p := range service.Spec.Ports {
		if p.Port == svc.Port && (p.Protocol == "" || p.Protocol == corev1.ProtocolTCP) {
			portName, found = p.Name, true
			break
		}
	}
	if !found {
		return "", 0, fmt.Errorf("service %s/%s has no TCP port %d", svc.Namespace, svc.Name, svc.Port)
	}
	slices := &discoveryv1.EndpointSliceList{}
	if err := reader.List(ctx, slices, client.InNamespace(svc.Namespace),
		client.MatchingLabels{discoveryv1.LabelServiceName: svc.Name}); err != nil {
		return "", 0, err
	}
	for _, slice := range slices.Items {
		var target int32
		for _, p := range slice.Ports {
			if p.Port != nil && ptrString(p.Name) == portName {
				target = *p.Port
			}
		}
		if target == 0 {
			continue
		}
		for _, ep := range slice.Endpoints {
			ready := ep.Conditions.Ready == nil || *ep.Conditions.Ready
			if ready && ep.TargetRef != nil && ep.TargetRef.Kind == "Pod" {
				return ep.TargetRef.Name, target, nil
			}
		}
	}
	return "", 0, fmt.Errorf("service %s/%s has no ready pod", svc.Namespace, svc.Name)
}

func ptrString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (d *Dialer) portForward(ctx context.Context, namespace, pod string, port int32) (net.Conn, error) {
	d.once.Do(func() { d.clientset, d.initErr = kubernetes.NewForConfig(d.Config) })
	if d.initErr != nil {
		return nil, d.initErr
	}
	target := d.clientset.CoreV1().RESTClient().Post().Resource("pods").Namespace(namespace).Name(pod).
		SubResource("portforward").URL()
	transport, upgrader, err := spdy.RoundTripperFor(d.Config)
	if err != nil {
		return nil, err
	}
	dialer := spdy.NewDialerForStreaming(upgrader, &http.Client{Transport: transport}, http.MethodPost, target)
	if websocket, err := portforward.NewSPDYOverWebsocketDialerForStreaming(target, d.Config); err == nil {
		dialer = portforward.NewFallbackDialerForStreaming(websocket, dialer, func(err error) bool {
			return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
		})
	}

	type result struct {
		conn httpstream.Connection
		err  error
	}
	done := make(chan result, 1)
	go func() {
		conn, _, err := dialer.Dial(portforward.PortForwardProtocolV1Name)
		done <- result{conn, err}
	}()
	var conn httpstream.Connection
	select {
	case r := <-done:
		if r.err != nil {
			return nil, r.err
		}
		conn = r.conn
	case <-ctx.Done():
		go func() {
			if r := <-done; r.conn != nil {
				_ = r.conn.Close()
			}
		}()
		return nil, ctx.Err()
	}
	return openStreams(conn, port)
}

// openStreams opens the error and data streams of one port-forward, as kubectl does.
func openStreams(conn httpstream.Connection, port int32) (net.Conn, error) {
	headers := http.Header{}
	headers.Set(corev1.StreamType, corev1.StreamTypeError)
	headers.Set(corev1.PortHeader, strconv.Itoa(int(port)))
	headers.Set(corev1.PortForwardRequestIDHeader, "0")
	errorStream, err := conn.CreateStream(headers)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = errorStream.Close()
	headers.Set(corev1.StreamType, corev1.StreamTypeData)
	data, err := conn.CreateStream(headers)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	c := &streamConn{conn: conn, data: data, port: port}
	go func() {
		message, _ := io.ReadAll(errorStream)
		if len(message) > 0 {
			c.fail(errors.New(string(message)))
		}
	}()
	return c, nil
}

// streamConn is one port-forward's data stream as a net.Conn. Deadlines are not supported: callers time out through
// their context, which closes the connection.
type streamConn struct {
	conn httpstream.Connection
	data httpstream.Stream
	port int32

	mu  sync.Mutex
	err error
}

func (c *streamConn) fail(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.mu.Unlock()
	_ = c.conn.Close()
}

func (c *streamConn) failure(err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	return err
}

func (c *streamConn) Read(b []byte) (int, error) {
	n, err := c.data.Read(b)
	if err != nil && !errors.Is(err, io.EOF) {
		err = c.failure(err)
	}
	return n, err
}

func (c *streamConn) Write(b []byte) (int, error) {
	n, err := c.data.Write(b)
	if err != nil {
		err = c.failure(err)
	}
	return n, err
}

func (c *streamConn) Close() error { return c.conn.Close() }

func (c *streamConn) LocalAddr() net.Addr { return forwardAddr("local") }

func (c *streamConn) RemoteAddr() net.Addr { return forwardAddr("pod:" + strconv.Itoa(int(c.port))) }

func (c *streamConn) SetDeadline(time.Time) error { return nil }

func (c *streamConn) SetReadDeadline(time.Time) error { return nil }

func (c *streamConn) SetWriteDeadline(time.Time) error { return nil }

type forwardAddr string

func (a forwardAddr) Network() string { return "portforward" }

func (a forwardAddr) String() string { return string(a) }
