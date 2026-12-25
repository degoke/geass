package apicompat

import (
	"fmt"
	"os"
	"strings"

	"sigs.k8s.io/yaml"
)

// Exception lets one violation through. It is how a release that is allowed to break the API says what it breaks and why.
type Exception struct {
	Operation string `json:"operation"`
	Path      string `json:"path,omitempty"`
	Rule      string `json:"rule"`
	// Reason says why, and what a program should do instead. It belongs in the changelog too.
	Reason string `json:"reason"`
}

// LoadExceptions reads the exceptions file. A file that does not exist is no exceptions.
func LoadExceptions(path string) ([]Exception, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file struct {
		Exceptions []Exception `json:"exceptions"`
	}
	if err := yaml.UnmarshalStrict(data, &file); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i, e := range file.Exceptions {
		if e.Operation == "" || e.Rule == "" || strings.TrimSpace(e.Reason) == "" {
			return nil, fmt.Errorf("%s: exception %d needs an operation, a rule and a reason", path, i+1)
		}
	}
	return file.Exceptions, nil
}

// Apply takes out the violations that an exception covers, and returns the exceptions that covered nothing.
func Apply(exceptions []Exception, violations []Violation) (remaining []Violation, unused []Exception) {
	used := make([]bool, len(exceptions))
	for _, v := range violations {
		covered := false
		for i, e := range exceptions {
			if e.Operation == v.Operation && e.Path == v.Path && e.Rule == v.Rule {
				used[i], covered = true, true
			}
		}
		if !covered {
			remaining = append(remaining, v)
		}
	}
	for i, e := range exceptions {
		if !used[i] {
			unused = append(unused, e)
		}
	}
	return remaining, unused
}
