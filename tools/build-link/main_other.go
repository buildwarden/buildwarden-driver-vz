//go:build !darwin

// Command build-link is make build-link: the vz driver's native proof of
// the build link, which runs only on an Apple Silicon Mac.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, refusal)
	os.Exit(2)
}
