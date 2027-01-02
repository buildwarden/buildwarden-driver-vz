//go:build !darwin

// Command build-link-probe runs only in a macOS guest of a vz build.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "build-link-probe runs only in a macOS guest of a vz build")
	os.Exit(2)
}
