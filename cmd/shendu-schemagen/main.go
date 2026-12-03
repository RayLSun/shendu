// Command shendu-schemagen regenerates schema/agent-event.schema.json from the
// Go Agent Event contract. Run via `go generate ./internal/schemagen`.
package main

import (
	"fmt"
	"os"

	"github.com/RayLSun/shendu/internal/schemagen"
)

func main() {
	data, err := schemagen.Generate()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile("schema/agent-event.schema.json", data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
