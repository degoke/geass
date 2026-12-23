package platform

import (
	"net/netip"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
)

// sharedAddresses are the addresses a carrier or a Tailscale network hands out. They look public and are not.
var sharedAddresses = netip.MustParsePrefix("100.64.0.0/10")

// PublicIPv4 returns the address in raw when it is an IPv4 address that the internet can reach, and "" otherwise.
func PublicIPv4(raw string) string {
	address, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || !address.Is4() || !address.IsGlobalUnicast() || address.IsPrivate() || sharedAddresses.Contains(address) {
		return ""
	}
	return address.String()
}

// ServiceAddress is the address that DNS records for services point at: the one the configuration names, or the public
// address of a server. A server that is ready comes before one that is not, and the oldest first, so that the answer
// changes only when it has to. It is "" when no server is known to have a public address, which is the case for one
// behind its cloud's address translation that Geass did not create. It never asks the internet for the address of the
// machine it runs on, because the operator may run on a machine that serves none of the services.
func ServiceAddress(config geassv1alpha1.GeassPlatformConfig, nodes []corev1.Node, servers []geassv1alpha1.GeassNode) string {
	if address := PublicIPv4(config.Spec.ServiceAddress); address != "" {
		return address
	}
	candidates := slices.DeleteFunc(StableNodes(nodes), func(node corev1.Node) bool {
		return NodeBeingRemoved(&node) || !node.DeletionTimestamp.IsZero()
	})
	slices.SortStableFunc(candidates, func(a, b corev1.Node) int {
		if readyA, readyB := nodeIsReady(&a), nodeIsReady(&b); readyA != readyB {
			if readyA {
				return -1
			}
			return 1
		}
		if order := a.CreationTimestamp.Compare(b.CreationTimestamp.Time); order != 0 {
			return order
		}
		return strings.Compare(a.Name, b.Name)
	})
	for i := range candidates {
		if address := nodePublicIPv4(&candidates[i], servers); address != "" {
			return address
		}
	}
	return ""
}

// nodePublicIPv4 is the public address of a node, from the node itself or from the server Geass made for it.
func nodePublicIPv4(node *corev1.Node, servers []geassv1alpha1.GeassNode) string {
	for _, kind := range []corev1.NodeAddressType{corev1.NodeExternalIP, corev1.NodeInternalIP} {
		for _, address := range node.Status.Addresses {
			if address.Type != kind {
				continue
			}
			if public := PublicIPv4(address.Address); public != "" {
				return public
			}
		}
	}
	for i := range servers {
		if servers[i].Status.NodeName == node.Name || servers[i].Name == node.Name {
			return PublicIPv4(servers[i].Address())
		}
	}
	return ""
}
