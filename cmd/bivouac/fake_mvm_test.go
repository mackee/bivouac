package main

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms"
	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms/types"
)

// fakeMicrovmsAPI is a minimal hand-written fake covering every method
// mvm.Service calls, so it can be handed to mvm.NewForTest to build an
// *mvm.Service without touching AWS. Individual tests only populate the
// fields relevant to the code path under test.
type fakeMicrovmsAPI struct {
	getMicrovmOut *lambdamicrovms.GetMicrovmOutput
	getMicrovmErr error

	listImagesOut *lambdamicrovms.ListMicrovmImagesOutput
	listImagesErr error

	createAuthTokenOut *lambdamicrovms.CreateMicrovmAuthTokenOutput
	createAuthTokenErr error
	createAuthTokenIn  *lambdamicrovms.CreateMicrovmAuthTokenInput // captured last input

	terminateMicrovmErr error
}

func strPtr(s string) *string { return &s }

func (f *fakeMicrovmsAPI) CreateMicrovmImage(ctx context.Context, params *lambdamicrovms.CreateMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.CreateMicrovmImageOutput, error) {
	return &lambdamicrovms.CreateMicrovmImageOutput{ImageArn: params.Name, ImageVersion: strPtr("1.0")}, nil
}

func (f *fakeMicrovmsAPI) UpdateMicrovmImage(ctx context.Context, params *lambdamicrovms.UpdateMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.UpdateMicrovmImageOutput, error) {
	return &lambdamicrovms.UpdateMicrovmImageOutput{ImageArn: params.ImageIdentifier, ImageVersion: strPtr("2.0")}, nil
}

func (f *fakeMicrovmsAPI) GetMicrovmImageVersion(ctx context.Context, params *lambdamicrovms.GetMicrovmImageVersionInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.GetMicrovmImageVersionOutput, error) {
	return &lambdamicrovms.GetMicrovmImageVersionOutput{}, nil
}

func (f *fakeMicrovmsAPI) RunMicrovm(ctx context.Context, params *lambdamicrovms.RunMicrovmInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.RunMicrovmOutput, error) {
	return &lambdamicrovms.RunMicrovmOutput{}, nil
}

func (f *fakeMicrovmsAPI) GetMicrovm(ctx context.Context, params *lambdamicrovms.GetMicrovmInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.GetMicrovmOutput, error) {
	if f.getMicrovmErr != nil {
		return nil, f.getMicrovmErr
	}
	if f.getMicrovmOut != nil {
		return f.getMicrovmOut, nil
	}
	return &lambdamicrovms.GetMicrovmOutput{}, nil
}

func (f *fakeMicrovmsAPI) ListMicrovms(ctx context.Context, params *lambdamicrovms.ListMicrovmsInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.ListMicrovmsOutput, error) {
	return &lambdamicrovms.ListMicrovmsOutput{}, nil
}

func (f *fakeMicrovmsAPI) ListMicrovmImages(ctx context.Context, params *lambdamicrovms.ListMicrovmImagesInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.ListMicrovmImagesOutput, error) {
	if f.listImagesErr != nil {
		return nil, f.listImagesErr
	}
	if f.listImagesOut != nil {
		return f.listImagesOut, nil
	}
	return &lambdamicrovms.ListMicrovmImagesOutput{}, nil
}

func (f *fakeMicrovmsAPI) TerminateMicrovm(ctx context.Context, params *lambdamicrovms.TerminateMicrovmInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.TerminateMicrovmOutput, error) {
	if f.terminateMicrovmErr != nil {
		return nil, f.terminateMicrovmErr
	}
	return &lambdamicrovms.TerminateMicrovmOutput{}, nil
}

func (f *fakeMicrovmsAPI) ListMicrovmImageVersions(ctx context.Context, params *lambdamicrovms.ListMicrovmImageVersionsInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.ListMicrovmImageVersionsOutput, error) {
	return &lambdamicrovms.ListMicrovmImageVersionsOutput{}, nil
}

func (f *fakeMicrovmsAPI) DeleteMicrovmImageVersion(ctx context.Context, params *lambdamicrovms.DeleteMicrovmImageVersionInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.DeleteMicrovmImageVersionOutput, error) {
	return &lambdamicrovms.DeleteMicrovmImageVersionOutput{}, nil
}

func (f *fakeMicrovmsAPI) DeleteMicrovmImage(ctx context.Context, params *lambdamicrovms.DeleteMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.DeleteMicrovmImageOutput, error) {
	return &lambdamicrovms.DeleteMicrovmImageOutput{}, nil
}

func (f *fakeMicrovmsAPI) GetMicrovmImage(ctx context.Context, params *lambdamicrovms.GetMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.GetMicrovmImageOutput, error) {
	// Default to "already fully deleted" so DeleteImage's post-delete polling
	// resolves immediately for tests that don't care about it.
	return nil, &types.ResourceNotFoundException{}
}

func (f *fakeMicrovmsAPI) CreateMicrovmShellAuthToken(ctx context.Context, params *lambdamicrovms.CreateMicrovmShellAuthTokenInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.CreateMicrovmShellAuthTokenOutput, error) {
	return &lambdamicrovms.CreateMicrovmShellAuthTokenOutput{}, nil
}

func (f *fakeMicrovmsAPI) CreateMicrovmAuthToken(ctx context.Context, params *lambdamicrovms.CreateMicrovmAuthTokenInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.CreateMicrovmAuthTokenOutput, error) {
	f.createAuthTokenIn = params
	if f.createAuthTokenErr != nil {
		return nil, f.createAuthTokenErr
	}
	if f.createAuthTokenOut != nil {
		return f.createAuthTokenOut, nil
	}
	return &lambdamicrovms.CreateMicrovmAuthTokenOutput{}, nil
}
