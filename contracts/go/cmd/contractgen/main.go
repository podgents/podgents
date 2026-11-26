// Command contractgen writes the generated artifacts under contracts.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/podgents/podgents/contracts/go/internal/contractgen"
)

func main() {
	out := flag.String("out", "../../", "repository root that contains contracts/")
	flag.Parse()

	targets, err := contractgen.Render()
	if err != nil {
		fmt.Fprintf(os.Stderr, "contractgen: %v\n", err)
		os.Exit(1)
	}
	paths := make([]string, 0, len(targets))
	for path := range targets {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		full := filepath.Join(*out, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "contractgen: %v\n", err)
			os.Exit(1)
		}
		if err := os.WriteFile(full, targets[path], 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "contractgen: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("wrote", path)
	}
}
