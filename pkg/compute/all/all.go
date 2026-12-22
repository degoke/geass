// Package all registers every compute provider Geass has. Import it for its effect: a provider is available once its
// package has been imported, and this is the one place that lists them.
package all

import (
	_ "github.com/degoke/geass/pkg/compute/aws"
	_ "github.com/degoke/geass/pkg/compute/digitalocean"
	_ "github.com/degoke/geass/pkg/compute/hetzner"
	_ "github.com/degoke/geass/pkg/compute/webhook"
)
