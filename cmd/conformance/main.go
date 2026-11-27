// conformance runs the public adapter wire matrix against a private test config.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/tauliang/cax/tests/conformance"
	"io"
	"os"
	"os/signal"
	"syscall"
)

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) int {
	flags := flag.NewFlagSet("conformance", flag.ContinueOnError)
	flags.SetOutput(out)
	config := flags.String("config", "", "private synthetic configuration path")
	matrix := flags.String("matrix", "", "new private matrix directory (owned harness only)")
	if flags.Parse(args) != nil || flags.NArg() != 0 || (*config == "") == (*matrix == "") {
		fmt.Fprintln(out, "Supply exactly one -config or -matrix path.")
		return 2
	}
	var reports []conformance.Report
	if *config != "" {
		c, e := conformance.LoadConfig(*config)
		if e != nil {
			fmt.Fprintln(out, "Configuration rejected.")
			return 2
		}
		reports = []conformance.Report{conformance.Run(ctx, c)}
	} else {
		var e error
		reports, e = conformance.Matrix(ctx, *matrix, getenv("CAX_CONFORMANCE_DATABASE_URL"))
		if e != nil {
			fmt.Fprintln(out, "Owned synthetic matrix failed; private state retained by harness if cleanup is unresolved.")
			return 1
		}
	}
	if json.NewEncoder(out).Encode(reports) != nil {
		return 1
	}
	for _, r := range reports {
		if !r.Passed {
			return 1
		}
	}
	return 0
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout))
}
