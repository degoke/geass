package installer

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/degoke/geass/pkg/mesh"
	"github.com/degoke/geass/pkg/release"
)

const k3sKubeconfigEnv = "KUBECONFIG=/etc/rancher/k3s/k3s.yaml"

type K3sInstall struct {
	Version string // optional, defaults to release.DefaultK3s
	Network Network
}

func (s *K3sInstall) Name() string { return "install k3s (server)" }

func (s *K3sInstall) Run() error {
	version := strings.TrimSpace(s.Version)
	if version == "" {
		version = release.DefaultK3s
	}
	trace := installTraceEnabled()
	Logf(s.Name(), "Preparing k3s installation for version %s", version)
	if trace {
		Logf(s.Name(), "Installer shell tracing enabled")
	}

	if s.Network.IsTailscale() {
		// Written before the configuration that points at it, so that K3s finds it at its first start.
		if err := writeVPNAuthFile(s.Name(), s.Network.Tailscale); err != nil {
			return err
		}
	}
	if err := writeK3sConfig(s.Name(), s.Network.ServerConfig()); err != nil {
		return err
	}
	switch {
	case s.Network.IsTailscale():
		Logf(s.Name(), "Tailscale mesh: advertising %s", s.Network.ExternalIP)
	case s.Network.MultiSite:
		Logf(s.Name(), "Multi-site cluster: WireGuard overlay, advertising %s", s.Network.ExternalIP)
	}

	script, err := outputCommand(s.Name(), "curl", "-sfL", "https://get.k3s.io")
	if err != nil {
		return fmt.Errorf("download k3s installer: %w", err)
	}
	Logf(s.Name(), "Downloaded k3s installer script (%d bytes)", len(script))

	shArgs := []string{"-s", "-"}
	if trace {
		shArgs = []string{"-x", "-s", "-"}
	}

	env, envLog := k3sInstallEnv(os.Environ(), version)
	return runCommandWithOptions(s.Name(), commandOptions{
		env:        env,
		envLog:     envLog,
		stdin:      bytes.NewReader(script),
		echoStdout: true,
		echoStderr: true,
	}, "sh", shArgs...)
}

// k3sInstallEnv is the environment of K3s's install script. The server starts on SQLite, or on etcd when a drop-in
// written before it asks for it (see datastore.go).
func k3sInstallEnv(base []string, version string) (env, envLog []string) {
	env = append(environWithout(base, "INSTALL_K3S_EXEC", "INSTALL_K3S_VERSION"),
		"INSTALL_K3S_VERSION="+version, "INSTALL_K3S_EXEC=server")
	return env, []string{"INSTALL_K3S_EXEC=server", "INSTALL_K3S_VERSION=" + version}
}

// writeK3sConfig installs the server's configuration file before k3s starts, so every setting is in
// effect from the first boot.
func writeK3sConfig(step, content string) error {
	if err := os.MkdirAll("/etc/rancher/k3s", 0o755); err != nil {
		return fmt.Errorf("create k3s config directory: %w", err)
	}
	if err := os.WriteFile(k3sConfigPath, []byte(content), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", k3sConfigPath, err)
	}
	Logf(step, "Wrote %s", k3sConfigPath)
	return nil
}

// writeVPNAuthFile writes what K3s reads to join the tailnet, where only root can read it. The key is not logged.
func writeVPNAuthFile(step string, tailscale TailscaleNetwork) error {
	if err := os.MkdirAll("/etc/rancher/k3s", 0o755); err != nil {
		return fmt.Errorf("create k3s config directory: %w", err)
	}
	line := mesh.VPNAuth(tailscale.AuthKey, tailscale.ControlServerURL)
	if err := os.WriteFile(mesh.AuthFile, []byte(line), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", mesh.AuthFile, err)
	}
	if err := os.Chmod(mesh.AuthFile, 0o600); err != nil {
		return fmt.Errorf("restrict %s: %w", mesh.AuthFile, err)
	}
	Logf(step, "Wrote %s", mesh.AuthFile)
	return nil
}

func installTraceEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GEASS_INSTALL_TRACE"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
