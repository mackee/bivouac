// Package mvm is a thin domain layer over the AWS Lambda MicroVMs and Lambda
// Core SDK clients: building images, running/listing/terminating MicroVMs,
// and polling their asynchronous state transitions to completion.
package mvm

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms"
	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms/types"

	"github.com/mackee/bivouac/internal/awsclient"
)

// Service wraps the AWS SDK clients bivouac needs.
type Service struct {
	clients *awsclient.Clients
}

// New builds a Service from the given AWS clients.
func New(clients *awsclient.Clients) *Service {
	return &Service{clients: clients}
}

// pollInterval is how often bivouac re-checks an asynchronous resource's
// state (image build progress, MicroVM startup).
const pollInterval = 3 * time.Second

// BuildImageParams configures CreateMicrovmImage.
type BuildImageParams struct {
	Name             string
	CodeArtifactURI  string // s3://bucket/key.zip, already uploaded by the caller
	BuildRoleArn     string
	BaseImageArn     string
	BaseImageVersion string // optional
}

// BuildResult is the outcome of a completed (successful or failed) image build.
type BuildResult struct {
	ImageArn     string
	ImageVersion string
}

// CreateImage calls CreateMicrovmImage and returns immediately; use
// WaitForVersion to block until the build finishes.
func (s *Service) CreateImage(ctx context.Context, p BuildImageParams) (*lambdamicrovms.CreateMicrovmImageOutput, error) {
	out, err := s.clients.MicroVMs.CreateMicrovmImage(ctx, &lambdamicrovms.CreateMicrovmImageInput{
		Name:             &p.Name,
		BaseImageArn:     &p.BaseImageArn,
		BuildRoleArn:     &p.BuildRoleArn,
		BaseImageVersion: nilIfEmpty(p.BaseImageVersion),
		CodeArtifact: &types.CodeArtifactMemberUri{
			Value: p.CodeArtifactURI,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create microvm image %q: %w", p.Name, err)
	}
	return out, nil
}

// WaitForVersion polls GetMicrovmImageVersion until it reaches a terminal
// state (SUCCESSFUL or FAILED), invoking onTick after each poll so callers
// can report progress.
func (s *Service) WaitForVersion(ctx context.Context, imageIdentifier, imageVersion string, onTick func(state types.MicrovmImageVersionState)) (*BuildResult, error) {
	for {
		out, err := s.clients.MicroVMs.GetMicrovmImageVersion(ctx, &lambdamicrovms.GetMicrovmImageVersionInput{
			ImageIdentifier: &imageIdentifier,
			ImageVersion:    &imageVersion,
		})
		if err != nil {
			return nil, fmt.Errorf("get microvm image version %s/%s: %w", imageIdentifier, imageVersion, err)
		}

		if onTick != nil {
			onTick(out.State)
		}

		switch out.State {
		case types.MicrovmImageVersionStateSuccessful:
			return &BuildResult{ImageArn: derefOr(out.ImageArn, imageIdentifier), ImageVersion: imageVersion}, nil
		case types.MicrovmImageVersionStateFailed:
			reason := derefOr(out.StateReason, "unknown reason")
			return nil, fmt.Errorf("microvm image build failed: %s", reason)
		}

		if err := sleepCtx(ctx, pollInterval); err != nil {
			return nil, err
		}
	}
}

// RunParams configures RunMicrovm.
type RunParams struct {
	ImageIdentifier          string
	IdlePolicy               *types.IdlePolicy
	MaximumDurationInSeconds *int32
	IngressConnectorArns     []string
	EgressConnectorArns      []string
	ExecutionRoleArn         string
}

// Run starts a new MicroVM from an image.
func (s *Service) Run(ctx context.Context, p RunParams) (*lambdamicrovms.RunMicrovmOutput, error) {
	out, err := s.clients.MicroVMs.RunMicrovm(ctx, &lambdamicrovms.RunMicrovmInput{
		ImageIdentifier:          &p.ImageIdentifier,
		IdlePolicy:               p.IdlePolicy,
		MaximumDurationInSeconds: p.MaximumDurationInSeconds,
		IngressNetworkConnectors: p.IngressConnectorArns,
		EgressNetworkConnectors:  p.EgressConnectorArns,
		ExecutionRoleArn:         nilIfEmpty(p.ExecutionRoleArn),
	})
	if err != nil {
		return nil, fmt.Errorf("run microvm from image %q: %w", p.ImageIdentifier, err)
	}
	return out, nil
}

// WaitRunning polls GetMicrovm until the MicroVM reaches RUNNING, invoking
// onTick after each poll. It returns an error if the MicroVM transitions to
// TERMINATING/TERMINATED before becoming RUNNING (e.g. the /run hook failed).
func (s *Service) WaitRunning(ctx context.Context, microvmId string, onTick func(state types.MicrovmState)) (*lambdamicrovms.GetMicrovmOutput, error) {
	for {
		out, err := s.clients.MicroVMs.GetMicrovm(ctx, &lambdamicrovms.GetMicrovmInput{
			MicrovmIdentifier: &microvmId,
		})
		if err != nil {
			return nil, fmt.Errorf("get microvm %s: %w", microvmId, err)
		}

		if onTick != nil {
			onTick(out.State)
		}

		switch out.State {
		case types.MicrovmStateRunning:
			return out, nil
		case types.MicrovmStateTerminating, types.MicrovmStateTerminated:
			reason := derefOr(out.StateReason, "unknown reason")
			return nil, fmt.Errorf("microvm %s terminated before becoming ready: %s", microvmId, reason)
		}

		if err := sleepCtx(ctx, pollInterval); err != nil {
			return nil, err
		}
	}
}

// ListMicrovms returns every tracked-by-AWS MicroVM (all pages).
func (s *Service) ListMicrovms(ctx context.Context) ([]types.MicrovmItem, error) {
	var items []types.MicrovmItem
	var nextToken *string
	for {
		out, err := s.clients.MicroVMs.ListMicrovms(ctx, &lambdamicrovms.ListMicrovmsInput{NextToken: nextToken})
		if err != nil {
			return nil, fmt.Errorf("list microvms: %w", err)
		}
		items = append(items, out.Items...)
		if out.NextToken == nil {
			return items, nil
		}
		nextToken = out.NextToken
	}
}

// GetMicrovm fetches the current state of a single MicroVM.
func (s *Service) GetMicrovm(ctx context.Context, microvmId string) (*lambdamicrovms.GetMicrovmOutput, error) {
	out, err := s.clients.MicroVMs.GetMicrovm(ctx, &lambdamicrovms.GetMicrovmInput{MicrovmIdentifier: &microvmId})
	if err != nil {
		return nil, fmt.Errorf("get microvm %s: %w", microvmId, err)
	}
	return out, nil
}

// ListImages returns every MicroVM image (all pages).
func (s *Service) ListImages(ctx context.Context) ([]types.MicrovmImageSummary, error) {
	var items []types.MicrovmImageSummary
	var nextToken *string
	for {
		out, err := s.clients.MicroVMs.ListMicrovmImages(ctx, &lambdamicrovms.ListMicrovmImagesInput{NextToken: nextToken})
		if err != nil {
			return nil, fmt.Errorf("list microvm images: %w", err)
		}
		items = append(items, out.Items...)
		if out.NextToken == nil {
			return items, nil
		}
		nextToken = out.NextToken
	}
}

// Terminate stops and releases a MicroVM.
func (s *Service) Terminate(ctx context.Context, microvmId string) error {
	if _, err := s.clients.MicroVMs.TerminateMicrovm(ctx, &lambdamicrovms.TerminateMicrovmInput{
		MicrovmIdentifier: &microvmId,
	}); err != nil {
		return fmt.Errorf("terminate microvm %s: %w", microvmId, err)
	}
	return nil
}

// DeleteImage removes every version of a MicroVM image and then the image
// itself. AWS bills storage for image versions independently of whether a
// MicroVM is running, so versions are cleaned up explicitly rather than
// relying on DeleteMicrovmImage to cascade.
func (s *Service) DeleteImage(ctx context.Context, imageIdentifier string) error {
	var nextToken *string
	for {
		out, err := s.clients.MicroVMs.ListMicrovmImageVersions(ctx, &lambdamicrovms.ListMicrovmImageVersionsInput{
			ImageIdentifier: &imageIdentifier,
			NextToken:       nextToken,
		})
		if err != nil {
			return fmt.Errorf("list versions of image %s: %w", imageIdentifier, err)
		}
		for _, v := range out.Items {
			if v.ImageVersion == nil {
				continue
			}
			if _, err := s.clients.MicroVMs.DeleteMicrovmImageVersion(ctx, &lambdamicrovms.DeleteMicrovmImageVersionInput{
				ImageIdentifier: &imageIdentifier,
				ImageVersion:    v.ImageVersion,
			}); err != nil {
				return fmt.Errorf("delete image %s version %s: %w", imageIdentifier, *v.ImageVersion, err)
			}
		}
		if out.NextToken == nil {
			break
		}
		nextToken = out.NextToken
	}

	if _, err := s.clients.MicroVMs.DeleteMicrovmImage(ctx, &lambdamicrovms.DeleteMicrovmImageInput{
		ImageIdentifier: &imageIdentifier,
	}); err != nil {
		return fmt.Errorf("delete image %s: %w", imageIdentifier, err)
	}
	return nil
}

// CreateShellAuthToken issues a JWE token scoped to the given MicroVM for use
// with the SHELL_INGRESS WebSocket endpoint.
func (s *Service) CreateShellAuthToken(ctx context.Context, microvmId string, expirationMinutes int32) (map[string]string, error) {
	out, err := s.clients.MicroVMs.CreateMicrovmShellAuthToken(ctx, &lambdamicrovms.CreateMicrovmShellAuthTokenInput{
		MicrovmIdentifier:   &microvmId,
		ExpirationInMinutes: &expirationMinutes,
	})
	if err != nil {
		return nil, fmt.Errorf("create shell auth token for %s: %w", microvmId, err)
	}
	return out.AuthToken, nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func derefOr(s *string, fallback string) string {
	if s == nil {
		return fallback
	}
	return *s
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
