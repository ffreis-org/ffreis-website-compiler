package cli

import (
	"fmt"
	"log/slog"
	"os"

	"ffreis-website-compiler/internal/buildcmd"
	"ffreis-website-compiler/internal/exportsitedatacmd"
	"ffreis-website-compiler/internal/logx"
	"ffreis-website-compiler/internal/outputtestcmd"
	"ffreis-website-compiler/internal/paritycmd"
	"ffreis-website-compiler/internal/servecmd"
	"ffreis-website-compiler/internal/validateassetscmd"
	"ffreis-website-compiler/internal/validateconventionscmd"
	"ffreis-website-compiler/internal/validatecsscmd"
	"ffreis-website-compiler/internal/validatedatacmd"
	"ffreis-website-compiler/internal/validatesanitycmd"
	"ffreis-website-compiler/internal/versioncmd"
)

// Run is the process entry point: the only place in this package that reads
// os.Args or calls os.Exit, so everything below it is testable.
func Run(programName string) {
	os.Exit(Dispatch(programName, os.Args[1:], logx.New(programName)))
}

// Dispatch routes args to a command and returns the process exit code. Split
// out of Run so the command table -- the compiler's entire public surface --
// can be exercised without terminating the test binary. A command that
// silently stops being routed, through a renamed case or a dropped alias, is
// invisible until someone's script breaks.
func Dispatch(programName string, args []string, logger *slog.Logger) int {
	if len(args) < 1 {
		printUsage(programName)
		return 1
	}

	cmd := args[0]
	cmdArgs := args[1:]

	var err error
	switch cmd {
	case "build", "compile":
		err = buildcmd.Run(cmdArgs, logger)
	case "serve", "web":
		err = servecmd.Run(cmdArgs, logger)
	case "validate-site-data":
		err = validatedatacmd.Run(cmdArgs, logger)
	case "validate-assets":
		err = validateassetscmd.Run(cmdArgs, logger)
	case "validate-css":
		err = validatecsscmd.Run(cmdArgs, logger)
	case "validate-conventions":
		err = validateconventionscmd.Run(cmdArgs, logger)
	case "export-site-data":
		err = exportsitedatacmd.Run(cmdArgs, logger)
	case "validate-sanity":
		err = validatesanitycmd.Run(cmdArgs, logger)
	case "check-lang-parity":
		err = paritycmd.Run(cmdArgs, logger)
	case "test-output":
		err = outputtestcmd.Run(cmdArgs, logger)
	case "version":
		err = versioncmd.Run(cmdArgs, logger)
	case "help", "-h", "--help":
		printUsage(programName)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printUsage(programName)
		return 1
	}

	if err != nil {
		logger.Error("command failed", "command", cmd, "error", err)
		return 1
	}
	return 0
}

func printUsage(programName string) {
	fmt.Printf(`%s

Usage:
  website-compiler <command> [flags]

Commands:
  build, compile   Build static website output
  serve, web       Start local website server
  export-site-data  Export merged site data (incl. layers) as JSON/YAML
  validate-site-data  Validate site data against the required local site contract
  validate-assets     Validate local CSS/JS assets are reachable from rendered pages
  validate-css        Warn when a page's own CSS has rules unused by that page's own rendered output (advisory, never fails)
  validate-conventions Enforce the fleet's shared style/structure rules declared in the site's conventions.yaml
  validate-sanity     Run a baseline set of sanity checks (site data contract + invariants + optional asset reachability)
  check-lang-parity   Check YAML key parity across multilingual data directories
  test-output         Run a website-owned manifest against compiled static output
  version             Print the build version, or with --json the full capability manifest

Examples:
  website-compiler build -out dist
  website-compiler serve -addr :8080
  website-compiler export-site-data -website-root ../my-website -format json
  website-compiler validate-site-data -website-root ../my-website
  website-compiler validate-assets -website-root ../my-website
  website-compiler validate-css -website-root ../my-website
  website-compiler validate-conventions -website-root ../my-website -dist ../my-website/dist
  website-compiler validate-sanity -website-root ../my-website
  website-compiler test-output -website-root ../my-website -out ../my-website/dist
  website-compiler version --json
`, programName)
}
