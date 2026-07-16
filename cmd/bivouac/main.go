// Command bivouac creates and manages temporary development environments
// backed by AWS Lambda MicroVMs.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/spf13/cobra"

	"github.com/mackee/bivouac/internal/awsclient"
	"github.com/mackee/bivouac/internal/config"
	"github.com/mackee/bivouac/internal/mvm"
	"github.com/mackee/bivouac/internal/state"
)

// version is replaced by GoReleaser at build time.
var version = "dev"

// appContext bundles the shared, lazily-initialized dependencies every
// subcommand needs: configuration, AWS clients, the MicroVM domain layer,
// and the local name->MicrovmId state store.
type appContext struct {
	configPath string
	debug      bool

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
		Use:     "bivouac",
		Short:   "Create and manage temporary environments on AWS Lambda MicroVMs",
		Version: version,
		// Errors returned from RunE are printed exactly once, by main().
		// Leaving SilenceErrors false would make cobra's Execute print them
		// a second time.
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			setupLogging(app.debug)
			return app.init(cmd.Context())
		},
	}

	root.PersistentFlags().StringVar(&app.configPath, "config", "", "path to config file (default: $BIVOUAC_CONFIG_DIR/config.jsonnet or ~/.bivouac/config.jsonnet)")
	root.PersistentFlags().BoolVar(&app.debug, "debug", false, "enable debug-level logging to stderr")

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

// setupLogging configures the process-global slog default logger. Normally
// only warnings and errors surface; --debug lowers the level so the
// slog.Debug seams throughout cmd/bivouac and the internal packages (mvm,
// shellsession) become visible on stderr.
func setupLogging(debug bool) {
	level := slog.LevelWarn
	if debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
}
