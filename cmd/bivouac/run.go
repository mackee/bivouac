package main

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms/types"
	"github.com/spf13/cobra"

	"github.com/mackee/bivouac/internal/awsclient"
	"github.com/mackee/bivouac/internal/mvm"
	"github.com/mackee/bivouac/internal/state"
)

func newRunCmd(app *appContext) *cobra.Command {
	var (
		name            string
		aquaPath        string
		misePath        string
		idleMax         int32
		idleSuspended   int32
		maxDuration     int32
		egressConnector string
		httpIngress     bool
		detach          bool
	)

	cmd := &cobra.Command{
		Use:   "run IMAGE",
		Short: "Start a MicroVM from an image and, by default, attach an interactive shell",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			image := args[0]
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			if _, exists := app.store.Get(name); exists {
				return fmt.Errorf("an instance named %q is already tracked locally; pick another --name or `bivouac rm %s` first", name, name)
			}

			return runRun(cmd.Context(), app, runOpts{
				image:           image,
				name:            name,
				aquaPath:        aquaPath,
				misePath:        misePath,
				idleMax:         idleMax,
				idleSuspended:   idleSuspended,
				maxDuration:     maxDuration,
				egressConnector: egressConnector,
				httpIngress:     httpIngress,
				detach:          detach,
			})
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "local name to track this MicroVM under (required)")
	cmd.Flags().StringVar(&aquaPath, "aqua", "", "path to an aqua.yaml to install after boot (default: aqua.yaml/aqua.yml in the current directory, if present)")
	cmd.Flags().StringVar(&misePath, "mise", "", "path to a mise config to install after boot (default: mise.toml/.mise.toml/.config/mise/config.toml in the current directory, if present)")
	cmd.Flags().Int32Var(&idleMax, "idle-max", 900, "seconds of no traffic before the MicroVM is auto-suspended")
	cmd.Flags().Int32Var(&idleSuspended, "idle-suspended", 1800, "seconds a suspended MicroVM is kept before being auto-terminated")
	cmd.Flags().Int32Var(&maxDuration, "max-duration", 14400, "maximum seconds the MicroVM may exist before it is force-terminated (max 28800)")
	cmd.Flags().StringVar(&egressConnector, "egress-connector", "", "network connector ARN for outbound traffic (default: AWS-managed INTERNET_EGRESS)")
	cmd.Flags().BoolVar(&httpIngress, "http-ingress", false, "also enable the AWS-managed HTTP_INGRESS connector, in addition to SHELL_INGRESS (required for `bivouac cp`)")
	cmd.Flags().BoolVarP(&detach, "detach", "d", false, "run in the background instead of attaching an interactive shell")

	return cmd
}

type runOpts struct {
	image           string
	name            string
	aquaPath        string
	misePath        string
	idleMax         int32
	idleSuspended   int32
	maxDuration     int32
	egressConnector string
	httpIngress     bool
	detach          bool
}

func runRun(ctx context.Context, app *appContext, o runOpts) error {
	region := app.cfg.Region

	ingress := []string{awsclient.ShellIngressConnectorArn(region)}
	if o.httpIngress {
		ingress = append(ingress, awsclient.HttpIngressConnectorArn(region))
	}

	egress := o.egressConnector
	if egress == "" {
		egress = awsclient.InternetEgressConnectorArn(region)
	}

	fmt.Printf("Starting MicroVM from image %q...\n", o.image)
	runOut, err := app.svc.Run(ctx, mvm.RunParams{
		ImageIdentifier:          o.image,
		MaximumDurationInSeconds: &o.maxDuration,
		IngressConnectorArns:     ingress,
		EgressConnectorArns:      []string{egress},
		ExecutionRoleArn:         app.cfg.ExecutionRoleArn,
		IdlePolicy: &types.IdlePolicy{
			AutoResumeEnabled:        boolPtr(true),
			MaxIdleDurationSeconds:   &o.idleMax,
			SuspendedDurationSeconds: &o.idleSuspended,
		},
	})
	if err != nil {
		return err
	}

	var lastState types.MicrovmState
	getOut, err := app.svc.WaitRunning(ctx, *runOut.MicrovmId, func(s types.MicrovmState) {
		if s != lastState {
			fmt.Printf("  microvm state: %s\n", s)
			lastState = s
		}
	})
	if err != nil {
		return err
	}

	inst := state.Instance{
		Name:            o.name,
		MicrovmId:       *runOut.MicrovmId,
		Endpoint:        *getOut.Endpoint,
		ImageIdentifier: o.image,
		ImageVersion:    *runOut.ImageVersion,
		Region:          region,
		CreatedAt:       time.Now(),
		HttpIngress:     boolPtr(o.httpIngress),
	}
	if err := app.store.Put(inst); err != nil {
		return fmt.Errorf("save instance %q to local state: %w", o.name, err)
	}

	fmt.Printf("MicroVM %q is running (id=%s, endpoint=%s)\n", o.name, inst.MicrovmId, inst.Endpoint)

	if err := provisionTools(ctx, app, inst, o.aquaPath, o.misePath); err != nil {
		return fmt.Errorf("provisioning tools on %q (MicroVM is still running; inspect with `bivouac attach %s`): %w", o.name, o.name, err)
	}

	if o.detach {
		fmt.Printf("Detached. Reattach with `bivouac attach %s`.\n", o.name)
		return nil
	}

	return attachInteractive(ctx, app, inst)
}

func boolPtr(b bool) *bool { return &b }
