package platform

// KubeletLogArgs bound how much of a container's output the node keeps. Kubelet's default is 10Mi in
// five files, which a chatty service fills in minutes, so the live logs the dashboard reads from the
// node would hold almost no history. They are written into every node's k3s configuration at join.
var KubeletLogArgs = []string{"container-log-max-size=50Mi", "container-log-max-files=5"}

const (
	// WireGuardPort is where k3s's WireGuard flannel backend listens. A multi-site cluster opens it
	// between nodes instead of the VXLAN port, because VXLAN is not encrypted and the nodes' traffic
	// crosses the public internet.
	WireGuardPort = "51820"
	// VXLANPort is the default overlay's port, used when every node is on one private network.
	VXLANPort = "8472"
	// WireGuardBackend is the k3s flannel backend that encrypts node-to-node traffic.
	WireGuardBackend = "wireguard-native"
)

// WireGuardCommand makes sure the kernel can create a WireGuard interface, which the encrypted overlay
// needs. Kernels before 5.6 need the module installed; the attempt is made once.
const WireGuardCommand = `try() { ip link add geass-wgcheck type wireguard 2>/dev/null && ip link del geass-wgcheck; }
if ! try; then
  if command -v apt-get >/dev/null 2>&1; then
    DEBIAN_FRONTEND=noninteractive apt-get install -y wireguard >/dev/null 2>&1 || true
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y wireguard-tools >/dev/null 2>&1 || true
  fi
  modprobe wireguard 2>/dev/null || true
fi
try || { echo "this node's kernel cannot create a WireGuard interface, which a multi-site cluster needs (built in from Linux 5.6)" >&2; exit 1; }`

// OpenWireGuardPortCommand opens the WireGuard port on a host firewall that is active. It is best effort:
// a cloud provider's own security group cannot be changed from here, which is why reachability is checked.
const OpenWireGuardPortCommand = `if command -v ufw >/dev/null 2>&1 && ufw status | grep -q "Status: active"; then
  ufw allow ` + WireGuardPort + `/udp && ufw allow 10250/tcp
elif command -v firewall-cmd >/dev/null 2>&1 && [ "$(firewall-cmd --state 2>/dev/null)" = "running" ]; then
  firewall-cmd --permanent --add-port=` + WireGuardPort + `/udp --add-port=10250/tcp && firewall-cmd --reload
fi`
