// Command touchstone tests skills and MCP servers with real coding agents.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"touchstone/internal/eval"
)

const usage = `touchstone tests skills and MCP servers with real coding agents and models.

Usage:
  touchstone run [--runs N] [--case ID] [--target T] [path]
                                    Run every case on every target.
  touchstone validate [path]        Check a suite file without running it.
  touchstone --version              Print the version.

path defaults to ./touchstone.yaml.
--runs N replaces the suite's runs, e.g. --runs 1 to see every case work once.
--case ID runs only the case with that id.
--target T runs only that target of the suite, e.g. --target claude-code:claude-sonnet-5-5.
Exit codes: 0 all cases passed, 1 a case failed, 2 setup failed or a run errored.
`

// version is set at release build time (see .goreleaser.yaml).
var version = "dev"

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Print(usage)
		return 0
	}
	if len(args) == 1 && args[0] == "--version" {
		fmt.Println("touchstone", version)
		return 0
	}
	if len(args) == 0 || (args[0] != "run" && args[0] != "validate") {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	runs := 0
	caseID, target := "", ""
	if args[0] == "run" {
		fs.IntVar(&runs, "runs", 0, "")
		fs.StringVar(&caseID, "case", "", "")
		fs.StringVar(&target, "target", "", "")
	}
	path, err := parse(fs, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(usage)
		return 0
	}
	if err == nil && runs < 1 && isSet(fs, "runs") {
		err = errors.New("--runs must be a positive integer")
	}
	if err == nil && caseID == "" && isSet(fs, "case") {
		err = errors.New("--case needs a case id")
	}
	if err == nil && target == "" && isSet(fs, "target") {
		err = errors.New("--target needs a target, e.g. claude-code:claude-sonnet-5-5")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "touchstone: %v\n\n%s", err, usage)
		return 2
	}
	home, _ := os.UserHomeDir()
	o := eval.Options{SuitePath: path, Runs: runs, Case: caseID, Target: target, Stdout: os.Stdout, Stderr: os.Stderr, LookupEnv: os.LookupEnv, Home: home}
	if args[0] == "validate" {
		return eval.Validate(o)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return eval.Run(ctx, o)
}

// parse parses flags before and after the optional path, and returns the path.
func parse(fs *flag.FlagSet, args []string) (string, error) {
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if fs.NArg() == 0 {
		return "touchstone.yaml", nil
	}
	path := fs.Arg(0)
	if err := fs.Parse(fs.Args()[1:]); err != nil {
		return "", err
	}
	if fs.NArg() > 0 {
		return "", fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	return path, nil
}

func isSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}
