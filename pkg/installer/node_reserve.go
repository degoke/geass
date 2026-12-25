package installer

import (
	"encoding/json"
	"fmt"
	"os"

	corev1 "k8s.io/api/core/v1"

	"github.com/degoke/geass/pkg/platform"
)

// NodeMemoryReserve makes K3s keep some of this machine's memory for the operating system, before K3s starts for the
// first time.
type NodeMemoryReserve struct{}

func (s *NodeMemoryReserve) Name() string { return "keep memory for the system" }

// Run is best effort: a machine without the reserve works, and `geass upgrade` turns it on later.
func (s *NodeMemoryReserve) Run() error {
	if _, err := sh.run(s.Name(), commandOptions{env: os.Environ()}, "sh", "-c", platform.NewNodeReserveScript(true)); err != nil {
		Warnf(s.Name(), "no memory is kept for this server's system: %v", err)
	}
	return nil
}

// TurnOnNodeMemoryReserve does the same on a server that already runs K3s, which restarts it. It leaves the server as it
// is when what runs there would no longer fit. The operator does it on the workers.
type TurnOnNodeMemoryReserve struct{}

func (s *TurnOnNodeMemoryReserve) Name() string { return "keep memory for the system" }

func (s *TurnOnNodeMemoryReserve) Run() error {
	if err := s.turnOn(); err != nil {
		Warnf(s.Name(), "no memory is kept for this server's system: %v. Run the update again to retry", err)
	}
	return nil
}

func (s *TurnOnNodeMemoryReserve) turnOn() error {
	name := thisNode()
	out, err := kubectl(s.Name(), nil, "get", "node", name, "-o", "json")
	if err != nil {
		return err
	}
	var node corev1.Node
	if err := json.Unmarshal(out, &node); err != nil {
		return fmt.Errorf("read the node: %w", err)
	}
	if platform.HasNodeReserve(&node) {
		return nil
	}
	out, err = kubectl(s.Name(), nil, "get", "pods", "--all-namespaces", "--field-selector", "spec.nodeName="+name, "-o", "json")
	if err != nil {
		return err
	}
	var pods corev1.PodList
	if err := json.Unmarshal(out, &pods); err != nil {
		return fmt.Errorf("read the pods: %w", err)
	}
	if reason := platform.NodeReserveShortfall(&node, pods.Items); reason != "" {
		return fmt.Errorf("%s", reason)
	}
	fmt.Println("  K3s restarts once to keep memory for this server's system. Services keep running.")
	_, err = sh.run(s.Name(), commandOptions{env: os.Environ()}, "sh", "-c", platform.ApplyNodeReserveScript("k3s", false))
	return err
}
