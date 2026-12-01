// Command quota-migrate prints a read-only legacy quota migration preview.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/quotamigration"
)

func run(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("quota-migrate", flag.ContinueOnError)
	provider := fs.String("provider", "", "codex, deepseek or glm-coding-plan")
	path := fs.String("ledger", "", "explicit legacy NDJSON file (read only)")
	account := fs.String("account-id", "", "verified upstream account ID")
	pool := fs.String("pool-id", "", "verified pool ID")
	atRaw := fs.String("at", "", "inspection time, RFC3339")
	lastRaw := fs.String("last-possible-bill", "", "last possible legacy billable send, RFC3339")
	cutoverRaw := fs.String("cutover", "", "confirmed cutover time, RFC3339")
	drained := fs.Bool("drained", false, "operator confirms old requests have been drained")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *path == "" || fs.NArg() != 0 {
		return fmt.Errorf("provide --ledger and named options only")
	}
	opts := quotamigration.Options{Provider: *provider, AccountID: *account, PoolID: *pool, Drained: *drained}
	for _, field := range []struct {
		raw      string
		target   *time.Time
		required bool
	}{{*atRaw, &opts.AsOf, true}, {*lastRaw, &opts.LastPossibleBill, false}, {*cutoverRaw, &opts.CutoverAt, false}} {
		if field.raw == "" && !field.required {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, field.raw)
		if err != nil {
			return fmt.Errorf("times must use RFC3339: %w", err)
		}
		*field.target = parsed
	}
	f, err := os.Open(*path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	report, err := quotamigration.Preview(f, opts)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
