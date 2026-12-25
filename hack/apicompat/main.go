// Command apicompat fails when the Geass API has changed in a way that would break a program written for the last
// release. See pkg/apicompat for the rules and docs/api-stability.md for the promise.
//
//	go run ./hack/apicompat                      # against the release in hack/crd-baseline-ref
//	go run ./hack/apicompat --base-ref v0.2.0    # against a release, or any commit
//	go run ./hack/apicompat --base-file old.json # against a description on disk
//
// A break that a release is allowed to make is listed, with its reason, in hack/api-compat-exceptions.yaml.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/degoke/geass/pkg/apicompat"
)

func main() {
	os.Exit(run())
}

func run() int {
	var (
		repo       = flag.String("repo", ".", "the git repository")
		file       = flag.String("file", "api/openapi/v1.json", "the current description, relative to the repository")
		baseRef    = flag.String("base-ref", "", "the git ref the API must stay compatible with (default: -ref-file)")
		refFile    = flag.String("ref-file", "hack/crd-baseline-ref", "a file that holds the baseline ref")
		baseFile   = flag.String("base-file", "", "compare against this description instead of a git ref")
		exceptions = flag.String("exceptions", "hack/api-compat-exceptions.yaml", "deliberate breaks, each with its reason")
	)
	flag.Parse()

	raw, err := os.ReadFile(filepath.Join(*repo, *file))
	if err != nil {
		return fail(err)
	}
	current, err := apicompat.Parse(raw)
	if err != nil {
		return fail(err)
	}
	baseline := *baseFile
	if baseline != "" {
		raw, err = os.ReadFile(baseline)
	} else {
		if baseline, err = baselineRef(*baseRef, filepath.Join(*repo, *refFile)); err != nil {
			return fail(err)
		}
		raw, err = descriptionAt(*repo, baseline, *file)
	}
	if errors.Is(err, errNoDescription) {
		fmt.Printf("%s has no %s: that release promised nothing about the API, so there is nothing to break.\n", baseline, *file)
		return 0
	}
	if err != nil {
		return fail(err)
	}
	base, err := apicompat.Parse(raw)
	if err != nil {
		return fail(fmt.Errorf("%s: %w", baseline, err))
	}
	allowed, err := apicompat.LoadExceptions(filepath.Join(*repo, *exceptions))
	if err != nil {
		return fail(err)
	}

	violations, unused := apicompat.Apply(allowed, apicompat.Compare(base, current))
	if len(violations) == 0 && len(unused) == 0 {
		fmt.Printf("The API is compatible with %s.\n", baseline)
		return 0
	}
	if len(violations) > 0 {
		fmt.Printf("These changes break programs that were written for %s:\n\n", baseline)
		for _, v := range violations {
			fmt.Printf("  - %s\n", v)
		}
		fmt.Printf("\nKeep the old field or operation, and add the new one beside it. Only a release that may break the API\n")
		fmt.Printf("(docs/api-stability.md) can do otherwise: list the change in %s, with its reason.\n", *exceptions)
	}
	if len(unused) > 0 {
		fmt.Printf("\nThese exceptions in %s cover nothing, so remove them:\n", *exceptions)
		for _, e := range unused {
			fmt.Printf("  - %s %s [%s]\n", e.Operation, e.Path, e.Rule)
		}
	}
	return 1
}

func baselineRef(given, file string) (string, error) {
	if given != "" {
		return given, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("no baseline: pass -base-ref: %w", err)
	}
	return strings.TrimSpace(strings.SplitN(string(data), "\n", 2)[0]), nil
}

var errNoDescription = errors.New("the ref has no API description")

// descriptionAt reads the description at a ref. A ref that git does not know is an error, not a ref without a
// description: a shallow clone must not pass.
func descriptionAt(repo, ref, file string) ([]byte, error) {
	listing, err := exec.Command("git", "-C", repo, "ls-tree", "--name-only", ref, file).Output()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w (a shallow clone does not have it: fetch the full history and tags)", ref, err)
	}
	if strings.TrimSpace(string(listing)) == "" {
		return nil, errNoDescription
	}
	return exec.Command("git", "-C", repo, "show", ref+":"+file).Output()
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "apicompat:", err)
	return 2
}
