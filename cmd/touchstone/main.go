// Command touchstone tests skills and MCP servers with real coding agents.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"touchstone/internal/eval"
)

const usage = `touchstone tests skills and MCP servers with real coding agents and models.

Usage:
  touchstone run [path]       Run every case on every target.
  touchstone validate [path]  Check a suite file without running it.

path defaults to ./touchstone.yaml.
Exit codes: 0 all cases passed, 1 a case failed, 2 setup failed or a run errored.
`

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Print(usage)
		return 0
	}
	if len(args) == 0 || len(args) > 2 || (args[0] != "run" && args[0] != "validate") {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	path := "touchstone.yaml"
	if len(args) == 2 {
		if args[1] == "-h" || args[1] == "--help" {
			fmt.Print(usage)
			return 0
		}
		path = args[1]
	}
	home, _ := os.UserHomeDir()
	o := eval.Options{SuitePath: path, Stdout: os.Stdout, Stderr: os.Stderr, LookupEnv: os.LookupEnv, Home: home}
	if args[0] == "validate" {
		return eval.Validate(o)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return eval.Run(ctx, o)
}
