// Command ripple-eval runs a single offline evaluation in the current directory.
package main

import (
	"fmt"
	"os"

	"github.com/nrynss/ripple/internal/evalrun"
)

func main() {
	const usage = "usage: ripple-eval run"
	if len(os.Args) == 2 && (os.Args[1] == "--help" || os.Args[1] == "-h") {
		fmt.Println(usage)
		return
	}
	if len(os.Args) != 2 || os.Args[1] != "run" {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err := evalrun.RunDir("."); err != nil {
		fmt.Fprintln(os.Stderr, "ripple-eval:", err)
		os.Exit(1)
	}
}
