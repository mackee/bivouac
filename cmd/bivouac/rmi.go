package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newRmiCmd(app *appContext) *cobra.Command {
	return &cobra.Command{
		Use:   "rmi IMAGE",
		Short: "Delete a MicroVM image and all of its versions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			image := args[0]
			if err := app.svc.DeleteImage(cmd.Context(), image); err != nil {
				return err
			}
			fmt.Printf("Deleted image %q\n", image)
			return nil
		},
	}
}
