// Command ripple-eval is the offline policy evaluator.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--help" || os.Args[1] == "-h") {
		fmt.Println("ripple-eval: offline policy evaluator (policy commands pending)")
		return
	}
	// Never signal a successful workload until we can produce a verdict.
	fmt.Fprintln(os.Stderr, "ripple-eval: policy evaluation is not implemented")
	os.Exit(2)
}
