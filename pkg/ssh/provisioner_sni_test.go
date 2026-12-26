package ssh

import (
	"strings"
	"testing"
)

func TestAServerBehindTheSNIRouterJoinsWithoutTheAgentLoadBalancer(t *testing.T) {
	for url, want := range map[string]bool{
		"https://acme-api.app.example.com:443": true,
		"https://203.0.113.1:443":              false,
		"https://203.0.113.1:31234":            false,
		"https://acme-api.app.example.com":     false,
	} {
		got := strings.Contains(installK3sCommand(ProvisionInput{ServerURL: url}), `INSTALL_K3S_EXEC="agent --disable-apiserver-lb"`)
		if got != want {
			t.Errorf("%s: --disable-apiserver-lb is %v, want %v", url, got, want)
		}
	}
}
