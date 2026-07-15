package main

import (
	"context"
	"fmt"
	"os"

	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/spf13/cobra"

	"github.com/mackee/bivouac/internal/buildctx"
	"github.com/mackee/bivouac/internal/mvm"
)

func newBuildCmd(app *appContext) *cobra.Command {
	var (
		dockerfile   string
		tag          string
		bucket       string
		buildRoleArn string
		baseImageArn string
		envVars      map[string]string
	)

	cmd := &cobra.Command{
		Use:   "build [DIR]",
		Short: "Build a MicroVM image from a Dockerfile",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			if tag == "" {
				return fmt.Errorf("-t/--tag is required (must be a name unique within your AWS account)")
			}
			if bucket == "" {
				bucket = app.cfg.BuildBucket
			}
			if bucket == "" {
				return fmt.Errorf("no S3 bucket configured: set build_bucket in the config file or pass --bucket")
			}
			if buildRoleArn == "" {
				buildRoleArn = app.cfg.BuildRoleArn
			}
			if buildRoleArn == "" {
				return fmt.Errorf("no build role configured: set build_role_arn in the config file or pass --build-role-arn")
			}
			if baseImageArn == "" {
				baseImageArn = app.cfg.BaseImageArn
			}
			if baseImageArn == "" {
				return fmt.Errorf("no base image configured: set base_image_arn in the config file or pass --base-image-arn (see `aws lambda-microvms list-managed-microvm-images`)")
			}

			return runBuild(cmd.Context(), app, dir, dockerfile, tag, bucket, buildRoleArn, baseImageArn, envVars)
		},
	}

	cmd.Flags().StringVarP(&dockerfile, "dockerfile", "f", "Dockerfile", "path to the Dockerfile, relative to DIR")
	cmd.Flags().StringVarP(&tag, "tag", "t", "", "name for the MicroVM image (required)")
	cmd.Flags().StringVar(&bucket, "bucket", "", "S3 bucket to stage the build artifact in (default: build_bucket from config)")
	cmd.Flags().StringVar(&buildRoleArn, "build-role-arn", "", "IAM role Lambda assumes during the build (default: build_role_arn from config)")
	cmd.Flags().StringVar(&baseImageArn, "base-image-arn", "", "Lambda-managed base MicroVM image ARN (default: base_image_arn from config)")
	cmd.Flags().StringToStringVar(&envVars, "env", nil, "image-level environment variable (Lambda's own EnvironmentVariables field, distinct from Dockerfile ENV), KEY=VALUE, repeatable")

	return cmd
}

func runBuild(ctx context.Context, app *appContext, dir, dockerfile, tag, bucket, buildRoleArn, baseImageArn string, envVars map[string]string) error {
	relDockerfile, err := buildctx.ValidateRelativeDockerfile(dockerfile)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp("", "bivouac-build-*.zip")
	if err != nil {
		return fmt.Errorf("create temp archive: %w", err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	fmt.Printf("Packaging %s (Dockerfile: %s)...\n", dir, relDockerfile)
	if err := buildctx.WriteZip(tmp, dir, relDockerfile); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, 0); err != nil {
		return fmt.Errorf("rewind archive: %w", err)
	}

	key := fmt.Sprintf("bivouac-builds/%s/%s.zip", tag, randomID())
	fmt.Printf("Uploading to s3://%s/%s...\n", bucket, key)
	if _, err := app.clients.S3.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &bucket,
		Key:    &key,
		Body:   tmp,
	}); err != nil {
		return fmt.Errorf("upload build artifact to s3://%s/%s: %w", bucket, key, err)
	}

	codeArtifactURI := fmt.Sprintf("s3://%s/%s", bucket, key)
	fmt.Printf("Building MicroVM image %q from %s...\n", tag, codeArtifactURI)

	started, err := app.svc.CreateImage(ctx, mvm.BuildImageParams{
		Name:                 tag,
		CodeArtifactURI:      codeArtifactURI,
		BuildRoleArn:         buildRoleArn,
		BaseImageArn:         baseImageArn,
		EnvironmentVariables: envVars,
	})
	if err != nil {
		return err
	}
	if started.Updated {
		fmt.Printf("Image %q already exists; updating it with a new version...\n", tag)
	}

	var lastState types.MicrovmImageVersionState
	result, err := app.svc.WaitForVersion(ctx, started.ImageArn, started.ImageVersion, func(state types.MicrovmImageVersionState) {
		if state != lastState {
			fmt.Printf("  build state: %s\n", state)
			lastState = state
		}
	})
	if err != nil {
		return err
	}

	fmt.Printf("Image %q built successfully: %s (version %s)\n", tag, result.ImageArn, result.ImageVersion)
	return nil
}
