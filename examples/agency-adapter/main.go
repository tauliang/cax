// agency-adapter is a deliberately small, local synthetic reference adapter.
// Store and agencyhttp own all business/security enforcement; this program only
// supplies disposable dependencies and the kit's separately authenticated host.
package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/tauliang/cax/tests/conformance"
	"io"
	"os"
	"os/signal"
	"syscall"
)

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) int {
	flags := flag.NewFlagSet("agency-adapter", flag.ContinueOnError)
	flags.SetOutput(out)
	root := flags.String("root", "", "new private synthetic root")
	profile := flags.String("profile", "reference", "synthetic profile")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *root == "" || getenv("CAX_CONFORMANCE_SYNTHETIC") != "1" || getenv("CAX_CONFORMANCE_DATABASE_URL") == "" {
		fmt.Fprintln(out, "Explicit disposable synthetic configuration required.")
		return 2
	}
	e := conformance.Serve(ctx, *root, getenv("CAX_CONFORMANCE_DATABASE_URL"), *profile, func(c conformance.Config) {
		fmt.Fprintln(out, "Synthetic adapter ready; use root/profile/config.json with conformance -config.")
	})
	if e != nil {
		fmt.Fprintln(out, "Synthetic adapter startup or owned cleanup failed.")
		return 1
	}
	return 0
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout))
}
