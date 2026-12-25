package dashboard

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/degoke/geass/pkg/servernet"
)

func TestClusterCapacityNamesServersThatCannotReachEachOther(t *testing.T) {
	first, second := burstTestNode(), burstTestNode()
	first.Name, second.Name = "aws-1", "office-1"
	raw, err := json.Marshal(servernet.Report{At: time.Now(), Peers: []servernet.PeerState{{Name: "office-1", Since: time.Now().Add(-time.Hour)}}})
	require.NoError(t, err)
	srv := &Server{Client: newFakeClient(first, second, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: servernet.Namespace, Name: servernet.ReportName}, Data: map[string]string{"aws-1": string(raw)}})}
	require.Contains(t, srv.clusterCapacity(t.Context()).Issues, capacityIssue{Severity: "warning", Kind: "network",
		Message: "aws-1 and office-1 cannot reach each other. Open port 51820/udp on one of them"})
}
