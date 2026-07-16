package mvm

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms"
	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms/types"
)

// fakeMicrovmsAPI is a hand-written stand-in for *lambdamicrovms.Client that
// records calls and lets tests script canned responses without touching AWS.
type fakeMicrovmsAPI struct {
	// getMicrovmImageVersionResponses is consumed in order by successive
	// GetMicrovmImageVersion calls (one entry per poll).
	getMicrovmImageVersionResponses []*lambdamicrovms.GetMicrovmImageVersionOutput
	getMicrovmImageVersionErr       error
	getMicrovmImageVersionCalls     int

	// getMicrovmResponses is consumed in order by successive GetMicrovm calls.
	getMicrovmResponses []*lambdamicrovms.GetMicrovmOutput
	getMicrovmErr       error
	getMicrovmCalls     int

	runMicrovmIn  *lambdamicrovms.RunMicrovmInput
	runMicrovmOut *lambdamicrovms.RunMicrovmOutput
	runMicrovmErr error

	// listMicrovmsPages is consumed in order by successive ListMicrovms calls.
	listMicrovmsPages []*lambdamicrovms.ListMicrovmsOutput
	listMicrovmsErr   error
	listMicrovmsCalls int

	// listMicrovmImagesPages is consumed in order by successive
	// ListMicrovmImages calls.
	listMicrovmImagesPages []*lambdamicrovms.ListMicrovmImagesOutput
	listMicrovmImagesErr   error
	listMicrovmImagesCalls int

	deleteMicrovmImageIn  *lambdamicrovms.DeleteMicrovmImageInput
	deleteMicrovmImageErr error

	// getMicrovmImageResponses is consumed in order by successive
	// GetMicrovmImage calls (used to poll for deletion completing). If unset
	// and getMicrovmImageErr is nil, GetMicrovmImage returns a
	// ResourceNotFoundException, i.e. "already fully deleted" -- the common
	// case for tests that don't care about the polling itself.
	getMicrovmImageResponses []*lambdamicrovms.GetMicrovmImageOutput
	getMicrovmImageErr       error
	getMicrovmImageCalls     int

	createShellAuthTokenOut *lambdamicrovms.CreateMicrovmShellAuthTokenOutput
	createShellAuthTokenErr error
	createShellAuthTokenIn  *lambdamicrovms.CreateMicrovmShellAuthTokenInput

	createAuthTokenOut *lambdamicrovms.CreateMicrovmAuthTokenOutput
	createAuthTokenErr error
	createAuthTokenIn  *lambdamicrovms.CreateMicrovmAuthTokenInput

	createMicrovmImageIn  *lambdamicrovms.CreateMicrovmImageInput
	createMicrovmImageErr error

	updateMicrovmImageIn  *lambdamicrovms.UpdateMicrovmImageInput
	updateMicrovmImageErr error
}

func (f *fakeMicrovmsAPI) CreateMicrovmImage(ctx context.Context, params *lambdamicrovms.CreateMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.CreateMicrovmImageOutput, error) {
	f.createMicrovmImageIn = params
	if f.createMicrovmImageErr != nil {
		return nil, f.createMicrovmImageErr
	}
	return &lambdamicrovms.CreateMicrovmImageOutput{ImageArn: strptr("created-arn"), ImageVersion: strptr("1.0")}, nil
}

func (f *fakeMicrovmsAPI) UpdateMicrovmImage(ctx context.Context, params *lambdamicrovms.UpdateMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.UpdateMicrovmImageOutput, error) {
	f.updateMicrovmImageIn = params
	if f.updateMicrovmImageErr != nil {
		return nil, f.updateMicrovmImageErr
	}
	return &lambdamicrovms.UpdateMicrovmImageOutput{ImageArn: params.ImageIdentifier, ImageVersion: strptr("2.0")}, nil
}

func (f *fakeMicrovmsAPI) GetMicrovmImageVersion(ctx context.Context, params *lambdamicrovms.GetMicrovmImageVersionInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.GetMicrovmImageVersionOutput, error) {
	if f.getMicrovmImageVersionErr != nil {
		return nil, f.getMicrovmImageVersionErr
	}
	i := f.getMicrovmImageVersionCalls
	f.getMicrovmImageVersionCalls++
	if i >= len(f.getMicrovmImageVersionResponses) {
		i = len(f.getMicrovmImageVersionResponses) - 1
	}
	return f.getMicrovmImageVersionResponses[i], nil
}

func (f *fakeMicrovmsAPI) RunMicrovm(ctx context.Context, params *lambdamicrovms.RunMicrovmInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.RunMicrovmOutput, error) {
	f.runMicrovmIn = params
	if f.runMicrovmErr != nil {
		return nil, f.runMicrovmErr
	}
	if f.runMicrovmOut != nil {
		return f.runMicrovmOut, nil
	}
	return &lambdamicrovms.RunMicrovmOutput{MicrovmId: strptr("mvm-fake")}, nil
}

func (f *fakeMicrovmsAPI) GetMicrovm(ctx context.Context, params *lambdamicrovms.GetMicrovmInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.GetMicrovmOutput, error) {
	if f.getMicrovmErr != nil {
		return nil, f.getMicrovmErr
	}
	i := f.getMicrovmCalls
	f.getMicrovmCalls++
	if i >= len(f.getMicrovmResponses) {
		i = len(f.getMicrovmResponses) - 1
	}
	return f.getMicrovmResponses[i], nil
}

func (f *fakeMicrovmsAPI) ListMicrovms(ctx context.Context, params *lambdamicrovms.ListMicrovmsInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.ListMicrovmsOutput, error) {
	if f.listMicrovmsErr != nil {
		return nil, f.listMicrovmsErr
	}
	i := f.listMicrovmsCalls
	f.listMicrovmsCalls++
	if i >= len(f.listMicrovmsPages) {
		return &lambdamicrovms.ListMicrovmsOutput{}, nil
	}
	return f.listMicrovmsPages[i], nil
}

func (f *fakeMicrovmsAPI) ListMicrovmImages(ctx context.Context, params *lambdamicrovms.ListMicrovmImagesInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.ListMicrovmImagesOutput, error) {
	if f.listMicrovmImagesErr != nil {
		return nil, f.listMicrovmImagesErr
	}
	i := f.listMicrovmImagesCalls
	f.listMicrovmImagesCalls++
	if i >= len(f.listMicrovmImagesPages) {
		return &lambdamicrovms.ListMicrovmImagesOutput{}, nil
	}
	return f.listMicrovmImagesPages[i], nil
}

func (f *fakeMicrovmsAPI) TerminateMicrovm(ctx context.Context, params *lambdamicrovms.TerminateMicrovmInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.TerminateMicrovmOutput, error) {
	return nil, nil
}

func (f *fakeMicrovmsAPI) DeleteMicrovmImage(ctx context.Context, params *lambdamicrovms.DeleteMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.DeleteMicrovmImageOutput, error) {
	f.deleteMicrovmImageIn = params
	if f.deleteMicrovmImageErr != nil {
		return nil, f.deleteMicrovmImageErr
	}
	return &lambdamicrovms.DeleteMicrovmImageOutput{}, nil
}

func (f *fakeMicrovmsAPI) GetMicrovmImage(ctx context.Context, params *lambdamicrovms.GetMicrovmImageInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.GetMicrovmImageOutput, error) {
	f.getMicrovmImageCalls++
	if len(f.getMicrovmImageResponses) == 0 && f.getMicrovmImageErr == nil {
		return nil, &types.ResourceNotFoundException{Message: strptr("not found")}
	}
	if f.getMicrovmImageErr != nil {
		return nil, f.getMicrovmImageErr
	}
	i := f.getMicrovmImageCalls - 1
	if i >= len(f.getMicrovmImageResponses) {
		i = len(f.getMicrovmImageResponses) - 1
	}
	return f.getMicrovmImageResponses[i], nil
}

func (f *fakeMicrovmsAPI) CreateMicrovmShellAuthToken(ctx context.Context, params *lambdamicrovms.CreateMicrovmShellAuthTokenInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.CreateMicrovmShellAuthTokenOutput, error) {
	f.createShellAuthTokenIn = params
	if f.createShellAuthTokenErr != nil {
		return nil, f.createShellAuthTokenErr
	}
	return f.createShellAuthTokenOut, nil
}

func (f *fakeMicrovmsAPI) CreateMicrovmAuthToken(ctx context.Context, params *lambdamicrovms.CreateMicrovmAuthTokenInput, optFns ...func(*lambdamicrovms.Options)) (*lambdamicrovms.CreateMicrovmAuthTokenOutput, error) {
	f.createAuthTokenIn = params
	if f.createAuthTokenErr != nil {
		return nil, f.createAuthTokenErr
	}
	return f.createAuthTokenOut, nil
}

func newTestService(fake *fakeMicrovmsAPI) *Service {
	return &Service{clients: fake, pollInterval: time.Millisecond}
}

func strptr(s string) *string { return &s }

func TestCreateImage_CreatesWhenNameIsNew(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		listMicrovmImagesPages: []*lambdamicrovms.ListMicrovmImagesOutput{{}}, // no existing image named this
	}
	svc := newTestService(fake)

	started, err := svc.CreateImage(context.Background(), BuildImageParams{
		Name:            "my-image",
		CodeArtifactURI: "s3://bucket/key.zip",
		BuildRoleArn:    "role-arn",
		BaseImageArn:    "base-arn",
	})
	if err != nil {
		t.Fatalf("CreateImage: %v", err)
	}
	if started.Updated {
		t.Error("Updated = true, want false for a brand new image name")
	}
	if fake.createMicrovmImageIn == nil {
		t.Fatal("expected CreateMicrovmImage to be called")
	}
	if fake.updateMicrovmImageIn != nil {
		t.Error("UpdateMicrovmImage should not have been called")
	}
	if *fake.createMicrovmImageIn.Name != "my-image" {
		t.Errorf("Name = %q, want my-image", *fake.createMicrovmImageIn.Name)
	}
}

func TestCreateImage_UpdatesWhenNameAlreadyExists(t *testing.T) {
	// Regression test: `bivouac build -t NAME` used to always call
	// CreateMicrovmImage, which fails with "A MicroVM image with the name
	// '...' already exists in this account" on a second run with the same
	// tag -- exactly the case `docker build -t` handles by just updating.
	existingArn := "arn:aws:lambda:us-east-1:123456789012:microvm-image:my-image"
	fake := &fakeMicrovmsAPI{
		listMicrovmImagesPages: []*lambdamicrovms.ListMicrovmImagesOutput{
			{Items: []types.MicrovmImageSummary{{Name: strptr("my-image"), ImageArn: strptr(existingArn)}}},
		},
	}
	svc := newTestService(fake)

	started, err := svc.CreateImage(context.Background(), BuildImageParams{
		Name:            "my-image",
		CodeArtifactURI: "s3://bucket/key.zip",
		BuildRoleArn:    "role-arn",
		BaseImageArn:    "base-arn",
	})
	if err != nil {
		t.Fatalf("CreateImage: %v", err)
	}
	if !started.Updated {
		t.Error("Updated = false, want true when an image with this name already exists")
	}
	if fake.createMicrovmImageIn != nil {
		t.Error("CreateMicrovmImage should not have been called")
	}
	if fake.updateMicrovmImageIn == nil {
		t.Fatal("expected UpdateMicrovmImage to be called")
	}
	if got := *fake.updateMicrovmImageIn.ImageIdentifier; got != existingArn {
		t.Errorf("UpdateMicrovmImage ImageIdentifier = %q, want %q (the existing image's ARN)", got, existingArn)
	}
}

func TestWaitForVersion_SuccessAfterTransitions(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		getMicrovmImageVersionResponses: []*lambdamicrovms.GetMicrovmImageVersionOutput{
			{State: types.MicrovmImageVersionStatePending, ImageArn: strptr("arn:image")},
			{State: types.MicrovmImageVersionStateInProgress, ImageArn: strptr("arn:image")},
			{State: types.MicrovmImageVersionStateSuccessful, ImageArn: strptr("arn:image")},
		},
	}
	svc := newTestService(fake)

	var seen []types.MicrovmImageVersionState
	result, err := svc.WaitForVersion(context.Background(), "my-image", "1", func(s types.MicrovmImageVersionState) {
		seen = append(seen, s)
	})
	if err != nil {
		t.Fatalf("WaitForVersion: %v", err)
	}
	if result.ImageArn != "arn:image" || result.ImageVersion != "1" {
		t.Errorf("result = %+v, want ImageArn=arn:image ImageVersion=1", result)
	}

	want := []types.MicrovmImageVersionState{
		types.MicrovmImageVersionStatePending,
		types.MicrovmImageVersionStateInProgress,
		types.MicrovmImageVersionStateSuccessful,
	}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("onTick states = %v, want %v", seen, want)
	}
	if fake.getMicrovmImageVersionCalls != 3 {
		t.Errorf("GetMicrovmImageVersion calls = %d, want 3", fake.getMicrovmImageVersionCalls)
	}
}

func TestWaitForVersion_Failed(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		getMicrovmImageVersionResponses: []*lambdamicrovms.GetMicrovmImageVersionOutput{
			{State: types.MicrovmImageVersionStatePending},
			{State: types.MicrovmImageVersionStateFailed, StateReason: strptr("out of memory")},
		},
	}
	svc := newTestService(fake)

	_, err := svc.WaitForVersion(context.Background(), "my-image", "1", nil)
	if err == nil {
		t.Fatalf("expected error on FAILED state")
	}
	if got := err.Error(); got != "microvm image build failed: out of memory" {
		t.Errorf("err = %q, want mention of failure reason", got)
	}
}

func TestWaitRunning_Success(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		getMicrovmResponses: []*lambdamicrovms.GetMicrovmOutput{
			{State: types.MicrovmStatePending},
			{State: types.MicrovmStateRunning, Endpoint: strptr("mvm.example.com")},
		},
	}
	svc := newTestService(fake)

	var seen []types.MicrovmState
	out, err := svc.WaitRunning(context.Background(), "mvm-1", func(s types.MicrovmState) {
		seen = append(seen, s)
	})
	if err != nil {
		t.Fatalf("WaitRunning: %v", err)
	}
	if *out.Endpoint != "mvm.example.com" {
		t.Errorf("Endpoint = %q, want mvm.example.com", *out.Endpoint)
	}
	want := []types.MicrovmState{types.MicrovmStatePending, types.MicrovmStateRunning}
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("onTick states = %v, want %v", seen, want)
	}
}

func TestWaitRunning_Terminated(t *testing.T) {
	// WaitRunning returns as soon as it observes TERMINATING or TERMINATED --
	// it never reaches a later TERMINATED poll, so the reason it must
	// propagate is whatever is attached to the first terminal state seen.
	fake := &fakeMicrovmsAPI{
		getMicrovmResponses: []*lambdamicrovms.GetMicrovmOutput{
			{State: types.MicrovmStatePending},
			{State: types.MicrovmStateTerminating, StateReason: strptr("run hook failed")},
		},
	}
	svc := newTestService(fake)

	_, err := svc.WaitRunning(context.Background(), "mvm-1", nil)
	if err == nil {
		t.Fatalf("expected error when microvm terminates before running")
	}
	if got := err.Error(); !strings.Contains(got, "run hook failed") {
		t.Errorf("err = %q, want it to mention the state reason %q", got, "run hook failed")
	}
	if fake.getMicrovmCalls != 2 {
		t.Errorf("GetMicrovm calls = %d, want 2 (should stop polling at TERMINATING)", fake.getMicrovmCalls)
	}
}

func TestResolveImageArn_AlreadyArn(t *testing.T) {
	fake := &fakeMicrovmsAPI{}
	svc := newTestService(fake)

	arn := "arn:aws:lambda:us-east-1:123456789012:microvm-image:my-image"
	got, err := svc.resolveImageArn(context.Background(), arn)
	if err != nil {
		t.Fatalf("resolveImageArn: %v", err)
	}
	if got != arn {
		t.Errorf("got %q, want %q unchanged", got, arn)
	}
	if fake.listMicrovmImagesCalls != 0 {
		t.Errorf("ListMicrovmImages calls = %d, want 0 (an ARN shouldn't need resolving)", fake.listMicrovmImagesCalls)
	}
}

func TestResolveImageArn_ByName(t *testing.T) {
	want := "arn:aws:lambda:us-east-1:123456789012:microvm-image:my-image"
	fake := &fakeMicrovmsAPI{
		listMicrovmImagesPages: []*lambdamicrovms.ListMicrovmImagesOutput{
			{Items: []types.MicrovmImageSummary{
				// NameFilter is a substring match on AWS's side, so the exact-match
				// check has to happen on our side too -- this decoy exercises that.
				{Name: strptr("my-image-2"), ImageArn: strptr("arn:aws:lambda:us-east-1:123456789012:microvm-image:my-image-2")},
				{Name: strptr("my-image"), ImageArn: strptr(want)},
			}},
		},
	}
	svc := newTestService(fake)

	got, err := svc.resolveImageArn(context.Background(), "my-image")
	if err != nil {
		t.Fatalf("resolveImageArn: %v", err)
	}
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResolveImageArn_NotFound(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		listMicrovmImagesPages: []*lambdamicrovms.ListMicrovmImagesOutput{{}},
	}
	svc := newTestService(fake)

	if _, err := svc.resolveImageArn(context.Background(), "missing-image"); err == nil {
		t.Fatal("expected an error when no image matches the given name")
	}
}

func TestRun_ResolvesImageNameToArn(t *testing.T) {
	want := "arn:aws:lambda:us-east-1:123456789012:microvm-image:my-image"
	fake := &fakeMicrovmsAPI{
		listMicrovmImagesPages: []*lambdamicrovms.ListMicrovmImagesOutput{
			{Items: []types.MicrovmImageSummary{{Name: strptr("my-image"), ImageArn: strptr(want)}}},
		},
		runMicrovmOut: &lambdamicrovms.RunMicrovmOutput{MicrovmId: strptr("mvm-1")},
	}
	svc := newTestService(fake)

	if _, err := svc.Run(context.Background(), RunParams{ImageIdentifier: "my-image"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if fake.runMicrovmIn == nil {
		t.Fatal("expected RunMicrovm to be called")
	}
	if got := *fake.runMicrovmIn.ImageIdentifier; got != want {
		t.Errorf("RunMicrovm ImageIdentifier = %q, want %q (the resolved ARN, not the bare name)", got, want)
	}
}

func TestListMicrovms_Pagination(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		listMicrovmsPages: []*lambdamicrovms.ListMicrovmsOutput{
			{
				Items:     []types.MicrovmItem{{MicrovmId: strptr("mvm-1")}, {MicrovmId: strptr("mvm-2")}},
				NextToken: strptr("page2"),
			},
			{
				Items: []types.MicrovmItem{{MicrovmId: strptr("mvm-3")}},
			},
		},
	}
	svc := newTestService(fake)

	items, err := svc.ListMicrovms(context.Background())
	if err != nil {
		t.Fatalf("ListMicrovms: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3", len(items))
	}
	var ids []string
	for _, it := range items {
		ids = append(ids, *it.MicrovmId)
	}
	want := []string{"mvm-1", "mvm-2", "mvm-3"}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if fake.listMicrovmsCalls != 2 {
		t.Errorf("ListMicrovms calls = %d, want 2", fake.listMicrovmsCalls)
	}
}

func TestListImages_Pagination(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		listMicrovmImagesPages: []*lambdamicrovms.ListMicrovmImagesOutput{
			{
				Items:     []types.MicrovmImageSummary{{Name: strptr("img-a")}},
				NextToken: strptr("page2"),
			},
			{
				Items:     []types.MicrovmImageSummary{{Name: strptr("img-b")}},
				NextToken: strptr("page3"),
			},
			{
				Items: []types.MicrovmImageSummary{{Name: strptr("img-c")}},
			},
		},
	}
	svc := newTestService(fake)

	items, err := svc.ListImages(context.Background())
	if err != nil {
		t.Fatalf("ListImages: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3", len(items))
	}
	var names []string
	for _, it := range items {
		names = append(names, *it.Name)
	}
	want := []string{"img-a", "img-b", "img-c"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("names = %v, want %v", names, want)
	}
	if fake.listMicrovmImagesCalls != 3 {
		t.Errorf("ListMicrovmImages calls = %d, want 3", fake.listMicrovmImagesCalls)
	}
}

func TestDeleteImage_ResolvesNameAndDeletes(t *testing.T) {
	// DeleteMicrovmImageVersion refuses to delete an image's last remaining
	// version ("This is the last version. Please delete the entire image"),
	// so DeleteImage must not try to delete versions individually -- it
	// should resolve the name to an ARN and call DeleteMicrovmImage directly.
	want := "arn:aws:lambda:us-east-1:123456789012:microvm-image:my-image"
	fake := &fakeMicrovmsAPI{
		listMicrovmImagesPages: []*lambdamicrovms.ListMicrovmImagesOutput{
			{Items: []types.MicrovmImageSummary{{Name: strptr("my-image"), ImageArn: strptr(want)}}},
		},
	}
	svc := newTestService(fake)

	if err := svc.DeleteImage(context.Background(), "my-image"); err != nil {
		t.Fatalf("DeleteImage: %v", err)
	}

	if fake.deleteMicrovmImageIn == nil {
		t.Fatal("expected DeleteMicrovmImage to be called")
	}
	if got := *fake.deleteMicrovmImageIn.ImageIdentifier; got != want {
		t.Errorf("DeleteMicrovmImage ImageIdentifier = %q, want %q (the resolved ARN)", got, want)
	}
}

func TestDeleteImage_WaitsForActualDeletion(t *testing.T) {
	// DeleteMicrovmImage returning success only means deletion has started;
	// the image's name isn't free for reuse until it actually finishes.
	// Regression test for `bivouac rmi` declaring success too early and a
	// subsequent `bivouac build` with the same name then failing with
	// "A MicroVM image with the name '...' already exists".
	fake := &fakeMicrovmsAPI{
		listMicrovmImagesPages: []*lambdamicrovms.ListMicrovmImagesOutput{
			{Items: []types.MicrovmImageSummary{{Name: strptr("my-image"), ImageArn: strptr("my-image")}}},
		},
		getMicrovmImageResponses: []*lambdamicrovms.GetMicrovmImageOutput{
			{State: types.MicrovmImageStateDeleting},
			{State: types.MicrovmImageStateDeleting},
			{State: types.MicrovmImageStateDeleted},
		},
	}
	svc := newTestService(fake)

	if err := svc.DeleteImage(context.Background(), "my-image"); err != nil {
		t.Fatalf("DeleteImage: %v", err)
	}
	if fake.getMicrovmImageCalls != 3 {
		t.Errorf("GetMicrovmImage calls = %d, want 3 (should poll until DELETED)", fake.getMicrovmImageCalls)
	}
}

func TestDeleteImage_ResourceNotFoundMeansAlreadyDeleted(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		listMicrovmImagesPages: []*lambdamicrovms.ListMicrovmImagesOutput{
			{Items: []types.MicrovmImageSummary{{Name: strptr("my-image"), ImageArn: strptr("my-image")}}},
		},
		getMicrovmImageErr: &types.ResourceNotFoundException{Message: strptr("gone")},
	}
	svc := newTestService(fake)

	if err := svc.DeleteImage(context.Background(), "my-image"); err != nil {
		t.Fatalf("DeleteImage: %v, want nil (ResourceNotFoundException means already fully deleted)", err)
	}
}

func TestDeleteImage_DeleteFailedStateIsAnError(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		listMicrovmImagesPages: []*lambdamicrovms.ListMicrovmImagesOutput{
			{Items: []types.MicrovmImageSummary{{Name: strptr("my-image"), ImageArn: strptr("my-image")}}},
		},
		getMicrovmImageResponses: []*lambdamicrovms.GetMicrovmImageOutput{
			{State: types.MicrovmImageStateDeleteFailed},
		},
	}
	svc := newTestService(fake)

	if err := svc.DeleteImage(context.Background(), "my-image"); err == nil {
		t.Fatal("expected an error when the image reaches DELETE_FAILED")
	}
}

func TestDeleteImage_PropagatesDeleteError(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		listMicrovmImagesPages: []*lambdamicrovms.ListMicrovmImagesOutput{
			{Items: []types.MicrovmImageSummary{{Name: strptr("my-image"), ImageArn: strptr("my-image")}}},
		},
		deleteMicrovmImageErr: fmt.Errorf("boom"),
	}
	svc := newTestService(fake)

	if err := svc.DeleteImage(context.Background(), "my-image"); err == nil {
		t.Fatal("expected DeleteImage to propagate the DeleteMicrovmImage error")
	}
}

func TestCreateShellAuthToken(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		createShellAuthTokenOut: &lambdamicrovms.CreateMicrovmShellAuthTokenOutput{
			AuthToken: map[string]string{"X-aws-proxy-auth": "jwe-token-value"},
		},
	}
	svc := newTestService(fake)

	tokens, err := svc.CreateShellAuthToken(context.Background(), "mvm-1", 60)
	if err != nil {
		t.Fatalf("CreateShellAuthToken: %v", err)
	}
	if tokens["X-aws-proxy-auth"] != "jwe-token-value" {
		t.Errorf("tokens = %v, want X-aws-proxy-auth=jwe-token-value", tokens)
	}

	if fake.createShellAuthTokenIn == nil {
		t.Fatalf("expected CreateMicrovmShellAuthToken to be called")
	}
	if *fake.createShellAuthTokenIn.MicrovmIdentifier != "mvm-1" {
		t.Errorf("MicrovmIdentifier = %q, want mvm-1", *fake.createShellAuthTokenIn.MicrovmIdentifier)
	}
	if *fake.createShellAuthTokenIn.ExpirationInMinutes != 60 {
		t.Errorf("ExpirationInMinutes = %d, want 60", *fake.createShellAuthTokenIn.ExpirationInMinutes)
	}
}

func TestCreateAuthToken(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		createAuthTokenOut: &lambdamicrovms.CreateMicrovmAuthTokenOutput{
			AuthToken: map[string]string{"X-aws-proxy-auth": "jwe-port-token"},
		},
	}
	svc := newTestService(fake)

	tokens, err := svc.CreateAuthToken(context.Background(), "mvm-1", 8384, 60)
	if err != nil {
		t.Fatalf("CreateAuthToken: %v", err)
	}
	if tokens["X-aws-proxy-auth"] != "jwe-port-token" {
		t.Errorf("tokens = %v, want X-aws-proxy-auth=jwe-port-token", tokens)
	}

	in := fake.createAuthTokenIn
	if in == nil {
		t.Fatalf("expected CreateMicrovmAuthToken to be called")
	}
	if *in.MicrovmIdentifier != "mvm-1" {
		t.Errorf("MicrovmIdentifier = %q, want mvm-1", *in.MicrovmIdentifier)
	}
	if *in.ExpirationInMinutes != 60 {
		t.Errorf("ExpirationInMinutes = %d, want 60", *in.ExpirationInMinutes)
	}
	if len(in.AllowedPorts) != 1 {
		t.Fatalf("AllowedPorts has %d entries, want 1", len(in.AllowedPorts))
	}
	port, ok := in.AllowedPorts[0].(*types.PortSpecificationMemberPort)
	if !ok {
		t.Fatalf("AllowedPorts[0] is %T, want *types.PortSpecificationMemberPort", in.AllowedPorts[0])
	}
	if port.Value != 8384 {
		t.Errorf("port = %d, want 8384", port.Value)
	}
}
