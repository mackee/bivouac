// Package awsclient initializes the AWS SDK clients bivouac needs.
package awsclient

import (
	"context"
	"fmt"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/lambdacore"
	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Clients bundles the AWS SDK clients used across bivouac's subcommands.
type Clients struct {
	Region      string
	MicroVMs    *lambdamicrovms.Client
	NetworkCore *lambdacore.Client
	S3          *s3.Client
}

// New loads the default AWS SDK config (respecting AWS_PROFILE, shared
// credentials, etc.) pinned to region, and builds the clients bivouac needs.
func New(ctx context.Context, region string) (*Clients, error) {
	if region == "" {
		return nil, fmt.Errorf("region must not be empty")
	}

	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}

	return &Clients{
		Region:      region,
		MicroVMs:    lambdamicrovms.NewFromConfig(cfg),
		NetworkCore: lambdacore.NewFromConfig(cfg),
		S3:          s3.NewFromConfig(cfg),
	}, nil
}

// Lambda-managed network connectors are referenced by a well-known ARN
// pattern documented at
// https://docs.aws.amazon.com/lambda/latest/dg/microvms-networking.html
// rather than being created by the caller.
const managedConnectorArnFmt = "arn:aws:lambda:%s:aws:network-connector:aws-network-connector:%s"

// ShellIngressConnectorArn returns the AWS-managed ingress connector that
// enables SHELL_INGRESS (PTY-over-WebSocket) access to a MicroVM.
func ShellIngressConnectorArn(region string) string {
	return fmt.Sprintf(managedConnectorArnFmt, region, "SHELL_INGRESS")
}

// AllIngressConnectorArn returns the AWS-managed ingress connector that
// forwards all inbound HTTPS traffic to the MicroVM's configured port.
//
// Per AWS's CreateMicrovmShellAuthToken ValidationException message
// ("ALL_INGRESS cannot be combined with other ingress network connectors;
// use HTTP_INGRESS and/or SHELL_INGRESS instead"), ALL_INGRESS cannot be
// combined with SHELL_INGRESS (or HTTP_INGRESS). It must therefore not be
// used together with `bivouac attach`/`bivouac cp`, both of which require
// SHELL_INGRESS -- use HttpIngressConnectorArn for those instead.
func AllIngressConnectorArn(region string) string {
	return fmt.Sprintf(managedConnectorArnFmt, region, "ALL_INGRESS")
}

// HttpIngressConnectorArn returns the AWS-managed ingress connector that
// forwards inbound HTTPS traffic to the MicroVM's configured port, without
// the ALL_INGRESS/SHELL_INGRESS exclusivity restriction.
//
// HTTP_INGRESS has no enum type or per-value documentation anywhere in the
// AWS SDK for Go v2 (neither the lambdamicrovms nor lambdacore modules model
// an IngressNetworkConnector enum at all -- IngressNetworkConnectors is a
// plain []string on both RunMicrovmInput and the Get/RunMicrovmOutput
// types). Like the other connector name strings here, HTTP_INGRESS is a
// well-known ARN suffix documented only on the AWS docs webpage
// (https://docs.aws.amazon.com/lambda/latest/dg/microvms-networking.html).
// Its coexistence with SHELL_INGRESS is confirmed by the runtime
// ValidationException quoted on AllIngressConnectorArn above, observed when
// a MicroVM was started with ALL_INGRESS instead: HTTP_INGRESS is the
// connector `bivouac cp` must attach alongside SHELL_INGRESS to get both PTY
// shell access and an HTTP path to the in-VM WebDAV daemon.
func HttpIngressConnectorArn(region string) string {
	return fmt.Sprintf(managedConnectorArnFmt, region, "HTTP_INGRESS")
}

// NoIngressConnectorArn returns the AWS-managed connector that disables
// inbound connectivity entirely.
func NoIngressConnectorArn(region string) string {
	return fmt.Sprintf(managedConnectorArnFmt, region, "NO_INGRESS")
}

// InternetEgressConnectorArn returns the AWS-managed egress connector that
// gives the MicroVM public internet access.
func InternetEgressConnectorArn(region string) string {
	return fmt.Sprintf(managedConnectorArnFmt, region, "INTERNET_EGRESS")
}
