// Package servernet keeps the private network between one organization's servers connected. K3s's WireGuard backend
// encrypts the traffic, but gives every server one address for all the others. That fails for two servers behind one
// router, which share a public address. The agent on each server moves a peer that does not answer to its next address.
//
// Trying an address is safe: WireGuard knows a peer by its key, so a machine that is not the peer cannot answer.
package servernet

import (
	"net/netip"
	"slices"
	"strings"
	"time"
)

const (
	// connectedFor is how long after a handshake a peer counts as connected. WireGuard makes a new handshake every two
	// minutes on a tunnel in use, and drops a session after three.
	connectedFor = 200 * time.Second
	// tryFor is how long an address has to answer. WireGuard repeats a handshake every five seconds.
	tryFor = 12 * time.Second
	// moveFor is how long the private address has to answer before a working peer goes back to the address it had.
	moveFor = 30 * time.Second
	// moveEvery is how often a working peer at the same site is moved to its private address.
	moveEvery = 6 * time.Hour
	// sameSiteBits is the network two private addresses share when they are likely at one site.
	sameSiteBits = 20
)

// Server is a server as its Node object describes it.
type Server struct {
	Name string
	// Key is the server's WireGuard public key.
	Key string
	// Private and Public are its addresses. Either may be unset.
	Private, Public netip.Addr
	Port            uint16
}

// Link is what WireGuard says about a peer.
type Link struct {
	Endpoint      netip.AddrPort
	LastHandshake time.Time
	Received      int64
}

// PeerState is one peer in a server's report.
type PeerState struct {
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	// Endpoint is where this server reaches the peer. Another server may be able to use it too.
	Endpoint string `json:"endpoint,omitempty"`
	// Since is when Connected last changed.
	Since time.Time `json:"since"`
}

type attempt struct {
	next      int
	at        time.Time
	connected bool
	since     time.Time

	// moving is set while a working peer is tried at its private address.
	moving   bool
	movedAt  time.Time
	from     netip.AddrPort
	received int64
}

// Picker chooses the address of each peer. It is used by one goroutine.
type Picker struct {
	attempts map[string]*attempt
}

// Step looks at every peer, and returns the endpoints to set, by WireGuard key, and the state of each peer. learned are
// the endpoints that other servers reach a peer at, by the peer's name.
func (p *Picker) Step(now time.Time, self Server, peers []Server, links map[string]Link, learned map[string][]netip.AddrPort) (map[string]netip.AddrPort, []PeerState) {
	if p.attempts == nil {
		p.attempts = map[string]*attempt{}
	}
	set := map[string]netip.AddrPort{}
	states := make([]PeerState, 0, len(peers))
	seen := map[string]bool{}
	for _, peer := range peers {
		link, ok := links[peer.Key]
		if !ok {
			continue
		}
		seen[peer.Key] = true
		try := p.attempts[peer.Key]
		connected := !link.LastHandshake.IsZero() && now.Sub(link.LastHandshake) < connectedFor
		if try == nil {
			try = &attempt{connected: connected, since: now}
			p.attempts[peer.Key] = try
		}
		if try.connected != connected {
			try.connected, try.since, try.at, try.next = connected, now, time.Time{}, 0
		}
		var endpoint netip.AddrPort
		if connected {
			endpoint = try.move(now, self, peer, link)
		} else {
			try.moving = false
			endpoint = try.advance(now, candidates(self, peer, learned[peer.Name]), link.Endpoint)
		}
		if endpoint.IsValid() && endpoint != link.Endpoint {
			set[peer.Key] = endpoint
		}
		state := PeerState{Name: peer.Name, Connected: connected, Since: try.since}
		if connected && !try.moving && link.Endpoint.IsValid() {
			state.Endpoint = link.Endpoint.String()
		}
		states = append(states, state)
	}
	for key := range p.attempts {
		if !seen[key] {
			delete(p.attempts, key)
		}
	}
	slices.SortFunc(states, func(a, b PeerState) int { return strings.Compare(a.Name, b.Name) })
	return set, states
}

// advance gives a peer that does not answer its next address, once the current one had its time.
func (a *attempt) advance(now time.Time, addresses []netip.AddrPort, current netip.AddrPort) netip.AddrPort {
	if len(addresses) == 0 || !a.at.IsZero() && now.Sub(a.at) < tryFor {
		return netip.AddrPort{}
	}
	next := addresses[a.next%len(addresses)]
	if !a.at.IsZero() && next == current && len(addresses) > 1 {
		a.next++
		next = addresses[a.next%len(addresses)]
	}
	a.next, a.at = (a.next+1)%len(addresses), now
	return next
}

// move takes a working peer at the same site to its private address, and back when nothing arrives there. The peer's
// own traffic also takes it back: WireGuard follows the address a peer's packets come from.
func (a *attempt) move(now time.Time, self, peer Server, link Link) netip.AddrPort {
	private := netip.AddrPortFrom(peer.Private, peer.Port)
	if a.moving {
		switch {
		case link.Endpoint != private, link.Received > a.received:
			a.moving = false
		case now.Sub(a.movedAt) >= moveFor:
			a.moving = false
			return a.from
		}
		return netip.AddrPort{}
	}
	if !sameSite(self, peer) || link.Endpoint == private || !a.movedAt.IsZero() && now.Sub(a.movedAt) < moveEvery {
		return netip.AddrPort{}
	}
	a.moving, a.movedAt, a.from, a.received = true, now, link.Endpoint, link.Received
	return private
}

// candidates are the addresses to try for a peer, the likeliest first.
func candidates(self, peer Server, learned []netip.AddrPort) []netip.AddrPort {
	var out []netip.AddrPort
	add := func(endpoint netip.AddrPort) {
		if endpoint.Addr().IsValid() && endpoint.Port() != 0 && !slices.Contains(out, endpoint) {
			out = append(out, endpoint)
		}
	}
	private := netip.AddrPortFrom(peer.Private, peer.Port)
	if sameSite(self, peer) {
		add(private)
	}
	// Behind one router, the peer's public address is this server's own.
	if peer.Public != self.Public {
		add(netip.AddrPortFrom(peer.Public, peer.Port))
	}
	for _, endpoint := range learned {
		add(endpoint)
	}
	add(private)
	return out
}

func sameSite(self, peer Server) bool {
	if !peer.Private.IsValid() || !self.Private.IsValid() {
		return false
	}
	if self.Public.IsValid() && self.Public == peer.Public {
		return true
	}
	if !self.Private.IsPrivate() || !peer.Private.IsPrivate() {
		return false
	}
	network, err := self.Private.Prefix(sameSiteBits)
	return err == nil && network.Contains(peer.Private)
}
