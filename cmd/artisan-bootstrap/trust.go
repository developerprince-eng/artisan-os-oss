package main

import (
	"context"
	"flag"
	"log"

	"artisan-os/internal/trust"
)

// imageTrust writes the image trust policy; see package trust.
func imageTrust(_ context.Context, args []string) error {
	fs := flag.NewFlagSet(trustCommand, flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	registries, err := trust.Apply(trust.Default())
	if err != nil {
		return err
	}
	log.Printf("artisan-bootstrap: image trust policy written; %d workload registries added by this node", len(registries))
	return nil
}
