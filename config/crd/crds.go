// Package crd holds Geass's CustomResourceDefinitions, for a cluster that gets them from Geass, not the installer.
package crd

import "embed"

// Bases are Geass's generated CRDs, as bases/geass.geass.dev_<plural>.yaml. The other files in bases are stubs of
// other projects' kinds.
//
//go:embed bases/geass.geass.dev_*.yaml
var Bases embed.FS
