// Package mvm is a thin domain layer over the AWS Lambda MicroVMs and Lambda
// Core SDK clients: building images, running/listing/terminating MicroVMs,
// and polling their asynchronous state transitions to completion.
package mvm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms"
	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms/types"

	"github.com/mackee/bivouac/internal/awsclient"
)

// microvmsAPI is the subset of *lambdamicrovms.Client that Service calls.
// It exists so tests can substitute a fake implementation without talking to
// AWS; *lambdamicrovms.Client satisfies it structurally, so no change is
// needed at call sites that construct a Service from *awsclient.Clients.
type microvmsAPI interface {
	CreateMicrovmImage(ctx context.Context, params *lambdamicrovms.CreateMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.CreateMicrovmImageOutput, error)
	UpdateMicrovmImage(ctx context.Context, params *lambdamicrovms.UpdateMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.UpdateMicrovmImageOutput, error)
	GetMicrovmImageVersion(ctx context.Context, params *lambdamicrovms.GetMicrovmImageVersionInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.GetMicrovmImageVersionOutput, error)
	RunMicrovm(ctx context.Context, params *lambdamicrovms.RunMicrovmInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.RunMicrovmOutput, error)
	GetMicrovm(ctx context.Context, params *lambdamicrovms.GetMicrovmInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.GetMicrovmOutput, error)
	ListMicrovms(ctx context.Context, params *lambdamicrovms.ListMicrovmsInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.ListMicrovmsOutput, error)
	ListMicrovmImages(ctx context.Context, params *lambdamicrovms.ListMicrovmImagesInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.ListMicrovmImagesOutput, error)
	TerminateMicrovm(ctx context.Context, params *lambdamicrovms.TerminateMicrovmInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.TerminateMicrovmOutput, error)
	GetMicrovmImage(ctx context.Context, params *lambdamicrovms.GetMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.GetMicrovmImageOutput, error)
	DeleteMicrovmImage(ctx context.Context, params *lambdamicrovms.DeleteMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.DeleteMicrovmImageOutput, error)
	CreateMicrovmShellAuthToken(ctx context.Context, params *lambdamicrovms.CreateMicrovmShellAuthTokenInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.CreateMicrovmShellAuthTokenOutput, error)
	CreateMicrovmAuthToken(ctx context.Context, params *lambdamicrovms.CreateMicrovmAuthTokenInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.CreateMicrovmAuthTokenOutput, error)
}

// Service wraps the AWS SDK clients bivouac needs.
type Service struct {
	clients      microvmsAPI
	pollInterval time.Duration
}

// New builds a Service from the given AWS clients.
func New(clients *awsclient.Clients) *Service {
	return &Service{clients: clients.MicroVMs, pollInterval: pollInterval}
}

// NewForTest builds a Service around a caller-supplied MicroVMs API
// implementation (typically a hand-written fake) and poll interval, bypassing
// AWS entirely. It exists as a test seam for other packages (e.g. cmd/bivouac)
// that need an *mvm.Service backed by something other than real AWS clients.
func NewForTest(api microvmsAPI, pollInterval time.Duration) *Service {
	return &Service{clients: api, pollInterval: pollInterval}
}

// pollInterval is how often bivouac re-checks an asynchronous resource's
// state (image build progress, MicroVM startup).
const pollInterval = 3 * time.Second

// BuildImageParams configures CreateMicrovmImage.
type BuildImageParams struct {
	Name                 string
	CodeArtifactURI      string // s3://bucket/key.zip, already uploaded by the caller
	BuildRoleArn         string
	BaseImageArn         string
	BaseImageVersion     string            // optional
	EnvironmentVariables map[string]string // optional, max 50; Lambda's own image-level env vars (distinct from Dockerfile ENV)
}

// BuildResult is the outcome of a completed (successful or failed) image build.
type BuildResult struct {
	ImageArn     string
	ImageVersion string
}

// StartedBuild is the immediate (pre-completion) result of CreateImage:
// enough to poll with WaitForVersion.
type StartedBuild struct {
	ImageArn     string
	ImageVersion string
	Updated      bool // true if an existing image was updated rather than a new one created
}

// CreateImage starts a MicroVM image build and returns immediately; use
// WaitForVersion to block until the build finishes.
//
// If an image named p.Name already exists, this updates it (a new version)
// instead of calling CreateMicrovmImage, which would otherwise fail with
// "A MicroVM image with the name '...' already exists in this account" --
// matching `docker build -t name` being safe to rerun against an existing
// name.
//
// Logging defaults to CloudWatch with an AWS-assigned log group/stream
// (rather than being left unset, which produces no log group at all --
// build failures then surface with an empty StateReason and nothing in
// CloudWatch to diagnose them from).
func (s *Service) CreateImage(ctx context.Context, p BuildImageParams) (*StartedBuild, error) {
	existingArn, found, err := s.findImageArnByName(ctx, p.Name)
	if err != nil {
		return nil, fmt.Errorf("check for an existing image named %q: %w", p.Name, err)
	}

	codeArtifact := &types.CodeArtifactMemberUri{Value: p.CodeArtifactURI}

	if found {
		slog.Debug("aws api call", "op", "UpdateMicrovmImage", "name", p.Name, "image_arn", existingArn)
		out, err := s.clients.UpdateMicrovmImage(ctx, &lambdamicrovms.UpdateMicrovmImageInput{
			ImageIdentifier:      &existingArn,
			BaseImageArn:         &p.BaseImageArn,
			BuildRoleArn:         &p.BuildRoleArn,
			BaseImageVersion:     nilIfEmpty(p.BaseImageVersion),
			CodeArtifact:         codeArtifact,
			Logging:              &types.LoggingMemberCloudWatch{},
			EnvironmentVariables: p.EnvironmentVariables,
		})
		if err != nil {
			return nil, fmt.Errorf("update microvm image %q: %w", p.Name, err)
		}
		return &StartedBuild{ImageArn: *out.ImageArn, ImageVersion: *out.ImageVersion, Updated: true}, nil
	}

	slog.Debug("aws api call", "op", "CreateMicrovmImage", "name", p.Name)
	out, err := s.clients.CreateMicrovmImage(ctx, &lambdamicrovms.CreateMicrovmImageInput{
		Name:                 &p.Name,
		BaseImageArn:         &p.BaseImageArn,
		BuildRoleArn:         &p.BuildRoleArn,
		BaseImageVersion:     nilIfEmpty(p.BaseImageVersion),
		CodeArtifact:         codeArtifact,
		Logging:              &types.LoggingMemberCloudWatch{},
		EnvironmentVariables: p.EnvironmentVariables,
	})
	if err != nil {
		return nil, fmt.Errorf("create microvm image %q: %w", p.Name, err)
	}
	return &StartedBuild{ImageArn: *out.ImageArn, ImageVersion: *out.ImageVersion}, nil
}

// findImageArnByName looks for a MicroVM image with the exact given name.
// Unlike resolveImageArn, it does not error when nothing matches -- found is
// simply false -- since callers use it to decide between creating and
// updating an image.
func (s *Service) findImageArnByName(ctx context.Context, name string) (arn string, found bool, err error) {
	var nextToken *string
	for {
		out, err := s.clients.ListMicrovmImages(ctx, &lambdamicrovms.ListMicrovmImagesInput{
			NameFilter: &name,
			NextToken:  nextToken,
		})
		if err != nil {
			return "", false, fmt.Errorf("list microvm images: %w", err)
		}
		for _, img := range out.Items {
			if img.Name != nil && *img.Name == name && img.ImageArn != nil {
				return *img.ImageArn, true, nil
			}
		}
		if out.NextToken == nil {
			return "", false, nil
		}
		nextToken = out.NextToken
	}
}

// WaitForVersion polls GetMicrovmImageVersion until it reaches a terminal
// state (SUCCESSFUL or FAILED), invoking onTick after each poll so callers
// can report progress.
func (s *Service) WaitForVersion(ctx context.Context, imageIdentifier, imageVersion string, onTick func(state types.MicrovmImageVersionState)) (*BuildResult, error) {
	for {
		out, err := s.clients.GetMicrovmImageVersion(ctx, &lambdamicrovms.GetMicrovmImageVersionInput{
			ImageIdentifier: &imageIdentifier,
			ImageVersion:    &imageVersion,
		})
		if err != nil {
			return nil, fmt.Errorf("get microvm image version %s/%s: %w", imageIdentifier, imageVersion, err)
		}
		slog.Debug("aws api call", "op", "GetMicrovmImageVersion",
			"image_identifier", imageIdentifier, "image_version", imageVersion, "state", out.State)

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

		if err := sleepCtx(ctx, s.pollInterval); err != nil {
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
	imageArn, err := s.resolveImageArn(ctx, p.ImageIdentifier)
	if err != nil {
		return nil, err
	}

	slog.Debug("aws api call", "op", "RunMicrovm", "image_arn", imageArn)
	out, err := s.clients.RunMicrovm(ctx, &lambdamicrovms.RunMicrovmInput{
		ImageIdentifier:          &imageArn,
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
		out, err := s.clients.GetMicrovm(ctx, &lambdamicrovms.GetMicrovmInput{
			MicrovmIdentifier: &microvmId,
		})
		if err != nil {
			return nil, fmt.Errorf("get microvm %s: %w", microvmId, err)
		}
		slog.Debug("aws api call", "op", "GetMicrovm", "microvm_id", microvmId, "state", out.State)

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

		if err := sleepCtx(ctx, s.pollInterval); err != nil {
			return nil, err
		}
	}
}

// ListMicrovms returns every tracked-by-AWS MicroVM (all pages).
func (s *Service) ListMicrovms(ctx context.Context) ([]types.MicrovmItem, error) {
	var items []types.MicrovmItem
	var nextToken *string
	for {
		slog.Debug("aws api call", "op", "ListMicrovms", "paged", nextToken != nil)
		out, err := s.clients.ListMicrovms(ctx, &lambdamicrovms.ListMicrovmsInput{NextToken: nextToken})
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

// resolveImageArn returns nameOrArn unchanged if it already looks like an
// ARN. Otherwise it looks up the image by exact name via ListMicrovmImages.
//
// This exists because, despite AWS's docs describing ImageIdentifier fields
// as accepting "an ARN or ID", several operations (GetMicrovmImageVersion,
// ListMicrovmImageVersions, RunMicrovm) reject a bare image name at runtime
// with ValidationException("Invalid ARN format: ..."). ListMicrovmImages is
// the one identifier-taking-adjacent call that doesn't require an
// identifier at all (only an optional substring NameFilter), so it's used
// here to resolve a name to its ARN before calling the stricter operations.
func (s *Service) resolveImageArn(ctx context.Context, nameOrArn string) (string, error) {
	if strings.HasPrefix(nameOrArn, "arn:") {
		return nameOrArn, nil
	}

	arn, found, err := s.findImageArnByName(ctx, nameOrArn)
	if err != nil {
		return "", fmt.Errorf("resolve image name %q to an ARN: %w", nameOrArn, err)
	}
	if !found {
		return "", fmt.Errorf("no microvm image named %q found", nameOrArn)
	}
	return arn, nil
}

// GetMicrovm fetches the current state of a single MicroVM.
func (s *Service) GetMicrovm(ctx context.Context, microvmId string) (*lambdamicrovms.GetMicrovmOutput, error) {
	slog.Debug("aws api call", "op", "GetMicrovm", "microvm_id", microvmId)
	out, err := s.clients.GetMicrovm(ctx, &lambdamicrovms.GetMicrovmInput{MicrovmIdentifier: &microvmId})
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
		slog.Debug("aws api call", "op", "ListMicrovmImages", "paged", nextToken != nil)
		out, err := s.clients.ListMicrovmImages(ctx, &lambdamicrovms.ListMicrovmImagesInput{NextToken: nextToken})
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
	slog.Debug("aws api call", "op", "TerminateMicrovm", "microvm_id", microvmId)
	if _, err := s.clients.TerminateMicrovm(ctx, &lambdamicrovms.TerminateMicrovmInput{
		MicrovmIdentifier: &microvmId,
	}); err != nil {
		return fmt.Errorf("terminate microvm %s: %w", microvmId, err)
	}
	return nil
}

// DeleteImage removes a MicroVM image and all of its versions.
//
// This used to delete every version explicitly via DeleteMicrovmImageVersion
// before deleting the image itself, on the assumption that
// DeleteMicrovmImage wouldn't cascade. In practice DeleteMicrovmImageVersion
// refuses to delete an image's last remaining version at all ("This is the
// last version. Please delete the entire image"), which only makes sense if
// DeleteMicrovmImage handles removing all versions itself -- so it's called
// directly here instead.
func (s *Service) DeleteImage(ctx context.Context, imageIdentifier string) error {
	imageArn, err := s.resolveImageArn(ctx, imageIdentifier)
	if err != nil {
		return err
	}

	slog.Debug("aws api call", "op", "DeleteMicrovmImage", "image_arn", imageArn)
	if _, err := s.clients.DeleteMicrovmImage(ctx, &lambdamicrovms.DeleteMicrovmImageInput{
		ImageIdentifier: &imageArn,
	}); err != nil {
		return fmt.Errorf("delete image %s: %w", imageIdentifier, err)
	}

	if err := s.waitImageDeleted(ctx, imageArn); err != nil {
		return fmt.Errorf("delete image %s: %w", imageIdentifier, err)
	}
	return nil
}

// waitImageDeleted polls GetMicrovmImage until the image is gone entirely (a
// ResourceNotFoundException) or its state reaches DELETED.
//
// Deletion is asynchronous: DeleteMicrovmImage returning success only means
// deletion has started, not finished. In particular, the image's Name isn't
// freed up for reuse (e.g. by a subsequent CreateMicrovmImage with the same
// name) until deletion actually completes, which can noticeably outlast the
// DeleteMicrovmImage call itself.
func (s *Service) waitImageDeleted(ctx context.Context, imageArn string) error {
	for {
		out, err := s.clients.GetMicrovmImage(ctx, &lambdamicrovms.GetMicrovmImageInput{
			ImageIdentifier: &imageArn,
		})
		if err != nil {
			var notFound *types.ResourceNotFoundException
			if errors.As(err, &notFound) {
				return nil
			}
			return fmt.Errorf("get microvm image %s: %w", imageArn, err)
		}

		switch out.State {
		case types.MicrovmImageStateDeleted:
			return nil
		case types.MicrovmImageStateDeleteFailed:
			return fmt.Errorf("deletion failed")
		}

		if err := sleepCtx(ctx, s.pollInterval); err != nil {
			return err
		}
	}
}

// CreateShellAuthToken issues a JWE token scoped to the given MicroVM for use
// with the SHELL_INGRESS WebSocket endpoint.
func (s *Service) CreateShellAuthToken(ctx context.Context, microvmId string, expirationMinutes int32) (map[string]string, error) {
	// The returned token map is never logged.
	slog.Debug("aws api call", "op", "CreateMicrovmShellAuthToken",
		"microvm_id", microvmId, "expiration_minutes", expirationMinutes)
	out, err := s.clients.CreateMicrovmShellAuthToken(ctx, &lambdamicrovms.CreateMicrovmShellAuthTokenInput{
		MicrovmIdentifier:   &microvmId,
		ExpirationInMinutes: &expirationMinutes,
	})
	if err != nil {
		return nil, fmt.Errorf("create shell auth token for %s: %w", microvmId, err)
	}
	return out.AuthToken, nil
}

// CreateAuthToken issues a token scoped to the given MicroVM and a single
// TCP port, for plain HTTPS requests to the MicroVM endpoint through the
// AWS-managed ingress proxy (the HTTP_INGRESS or ALL_INGRESS connector, per
// whichever was attached at `run` time; this token-issuing call itself does
// not care which one). Like CreateShellAuthToken, the token comes back in a
// map keyed by the header name it must be sent back under
// ("X-aws-proxy-auth"); the map is returned unchanged and callers extract
// the header value themselves.
func (s *Service) CreateAuthToken(ctx context.Context, microvmId string, port int32, expirationMinutes int32) (map[string]string, error) {
	// The returned token map is never logged.
	slog.Debug("aws api call", "op", "CreateMicrovmAuthToken",
		"microvm_id", microvmId, "port", port, "expiration_minutes", expirationMinutes)
	out, err := s.clients.CreateMicrovmAuthToken(ctx, &lambdamicrovms.CreateMicrovmAuthTokenInput{
		MicrovmIdentifier:   &microvmId,
		ExpirationInMinutes: &expirationMinutes,
		AllowedPorts: []types.PortSpecification{
			&types.PortSpecificationMemberPort{Value: port},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create auth token for %s (port %d): %w", microvmId, port, err)
	}
	return out.AuthToken, nil
}

// IsNotFound reports whether err indicates that AWS Lambda MicroVms has no
// record of the requested resource -- e.g. a MicroVM whose TERMINATED record
// AWS has since purged. It unwraps through any %w-wrapping (GetMicrovm and
// Terminate both wrap the underlying SDK error that way), so callers in
// other packages can use it directly on the error returned from this
// package's exported methods.
func IsNotFound(err error) bool {
	var notFound *types.ResourceNotFoundException
	return errors.As(err, &notFound)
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
