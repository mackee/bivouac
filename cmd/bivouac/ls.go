package main

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/mackee/bivouac/internal/state"
)

func newLsCmd(app *appContext) *cobra.Command {
	var images bool

	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List running MicroVMs (or, with --images, MicroVM images)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if images {
				return lsImages(cmd.Context(), app)
			}
			return lsInstances(cmd.Context(), app)
		},
	}

	cmd.Flags().BoolVar(&images, "images", false, "list MicroVM images instead of running instances")
	return cmd
}

func lsInstances(ctx context.Context, app *appContext) error {
	instances := app.store.List()

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tMICROVM ID\tSTATE\tIMAGE\tCREATED")
	for _, inst := range instances {
		s := refreshState(ctx, app, inst)
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", inst.Name, inst.MicrovmId, s, inst.ImageIdentifier, inst.CreatedAt.Format("2006-01-02 15:04:05"))
	}
	return w.Flush()
}

func refreshState(ctx context.Context, app *appContext, inst state.Instance) string {
	out, err := app.svc.GetMicrovm(ctx, inst.MicrovmId)
	if err != nil {
		return "UNKNOWN"
	}
	return string(out.State)
}

func lsImages(ctx context.Context, app *appContext) error {
	items, err := app.svc.ListImages(ctx)
	if err != nil {
		return err
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATE\tLATEST ACTIVE VERSION\tCREATED")
	for _, img := range items {
		name, latestVersion := "", ""
		if img.Name != nil {
			name = *img.Name
		}
		if img.LatestActiveImageVersion != nil {
			latestVersion = *img.LatestActiveImageVersion
		}
		createdAt := ""
		if img.CreatedAt != nil {
			createdAt = img.CreatedAt.Format("2006-01-02 15:04:05")
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", name, img.State, latestVersion, createdAt)
	}
	return w.Flush()
}
