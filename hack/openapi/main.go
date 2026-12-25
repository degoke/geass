// Command openapi writes the description of the Geass API to a file. The compatibility check and the SDKs read it there.
//
//	go run ./hack/openapi api/openapi/v1.json
package main

import (
	"fmt"
	"os"

	"github.com/degoke/geass/internal/dashboard"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "Usage: openapi <file>")
		os.Exit(2)
	}
	raw, err := dashboard.APIDescription()
	if err == nil {
		err = os.WriteFile(os.Args[1], raw, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "openapi:", err)
		os.Exit(1)
	}
}
