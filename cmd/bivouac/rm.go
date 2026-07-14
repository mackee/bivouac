package main

import (
	"fmt"

	"github.com/spf13/cobra"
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

			if err := app.svc.Terminate(cmd.Context(), inst.MicrovmId); err != nil {
				return err
			}
			if err := app.store.Delete(name); err != nil {
				return fmt.Errorf("remove %q from local state: %w", name, err)
			}

			fmt.Printf("Terminated %q (%s)\n", name, inst.MicrovmId)
			return nil
		},
	}
}
