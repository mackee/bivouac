// Command bivouac creates and manages temporary development environments
// backed by AWS Lambda MicroVMs.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/mackee/bivouac/internal/awsclient"
	"github.com/mackee/bivouac/internal/config"
	"github.com/mackee/bivouac/internal/mvm"
	"github.com/mackee/bivouac/internal/state"
)

// appContext bundles the shared, lazily-initialized dependencies every
// subcommand needs: configuration, AWS clients, the MicroVM domain layer,
// and the local name->MicrovmId state store.
type appContext struct {
	configPath string

	cfg     *config.Config
	clients *awsclient.Clients
	svc     *mvm.Service
	store   *state.Store
}

func (a *appContext) init(ctx context.Context) error {
	cfg, err := config.Load(ctx, a.configPath)
	if err != nil {
		return err
	}

	clients, err := awsclient.New(ctx, cfg.Region)
	if err != nil {
		return err
	}

	store, err := state.Open("")
	if err != nil {
		return err
	}

	a.cfg = cfg
	a.clients = clients
	a.svc = mvm.New(clients)
	a.store = store
	return nil
}

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	app := &appContext{}

	root := &cobra.Command{
		Use:   "bivouac",
		Short: "Create and manage temporary environments on AWS Lambda MicroVMs",
		// Errors returned from RunE are printed exactly once, by main().
		// Leaving SilenceErrors false would make cobra's Execute print them
		// a second time.
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			return app.init(cmd.Context())
		},
	}

	root.PersistentFlags().StringVar(&app.configPath, "config", "", "path to config file (default: $XDG_CONFIG_HOME/bivouac/config.jsonnet or ~/.bivouac/config.jsonnet)")

	root.AddCommand(
		newBuildCmd(app),
		newRunCmd(app),
		newAttachCmd(app),
		newCpCmd(app),
		newLsCmd(app),
		newRmCmd(app),
		newRmiCmd(app),
	)

	return root
}
