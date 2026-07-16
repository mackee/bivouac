package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/mackee/bivouac/internal/mvm"
)

func newRmCmd(app *appContext) *cobra.Command {
	return &cobra.Command{
		Use:   "rm NAME",
		Short: "Terminate a MicroVM and stop tracking it locally",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			inst, ok := app.store.Get(name)
			if !ok {
				return fmt.Errorf("no locally tracked instance named %q (see `bivouac ls`)", name)
			}

			alreadyGone := false
			if err := app.svc.Terminate(cmd.Context(), inst.MicrovmId); err != nil {
				if !mvm.IsNotFound(err) {
					return err
				}
				// AWS has no record of it any more -- e.g. it was
				// terminated long enough ago that the record was purged.
				// Treat that as the terminate having already happened, so
				// `rm` still clears it from local tracking instead of
				// leaving the user unable to clean up a GONE instance.
				alreadyGone = true
			}
			if err := app.store.Delete(name); err != nil {
				return fmt.Errorf("remove %q from local state: %w", name, err)
			}

			if alreadyGone {
				fmt.Printf("%q (%s) was already gone from AWS; removed from local state\n", name, inst.MicrovmId)
			} else {
				fmt.Printf("Terminated %q (%s)\n", name, inst.MicrovmId)
			}
			return nil
		},
	}
}
