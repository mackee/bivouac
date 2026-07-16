package main

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms"
	"github.com/aws/aws-sdk-go-v2/service/lambdamicrovms/types"

	"github.com/mackee/bivouac/internal/state"
)

func TestParseCpArgs(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		dst     string
		want    cpRequest
		wantErr string // substring; empty means success expected
	}{
		{
			name: "download",
			src:  "dev:/etc/hosts",
			dst:  "hosts.txt",
			want: cpRequest{instance: "dev", remotePath: "/etc/hosts", localPath: "hosts.txt", upload: false},
		},
		{
			name: "upload",
			src:  "./a.tar.gz",
			dst:  "dev:/root/a.tar.gz",
			want: cpRequest{instance: "dev", remotePath: "/root/a.tar.gz", localPath: "./a.tar.gz", upload: true},
		},
		{
			name: "local path containing a colon stays local when prefixed with ./",
			src:  "./weird:name",
			dst:  "dev:/tmp/weird",
			want: cpRequest{instance: "dev", remotePath: "/tmp/weird", localPath: "./weird:name", upload: true},
		},
		{
			name:    "neither side remote",
			src:     "a.txt",
			dst:     "b.txt",
			wantErr: "neither SRC nor DST",
		},
		{
			name:    "both sides remote",
			src:     "dev:/a",
			dst:     "dev2:/b",
			wantErr: "both SRC and DST",
		},
		{
			name:    "empty remote path",
			src:     "dev:",
			dst:     "a.txt",
			wantErr: "must not be empty",
		},
		{
			name:    "relative remote path",
			src:     "dev:etc/hosts",
			dst:     "a.txt",
			wantErr: "must be absolute",
		},
		{
			name:    "empty local path",
			src:     "",
			dst:     "dev:/a",
			wantErr: "local path must not be empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseCpArgs(tt.src, tt.dst)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("parseCpArgs(%q, %q) = %+v, want error containing %q", tt.src, tt.dst, got, tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseCpArgs(%q, %q): %v", tt.src, tt.dst, err)
			}
			if got != tt.want {
				t.Fatalf("parseCpArgs(%q, %q) = %+v, want %+v", tt.src, tt.dst, got, tt.want)
			}
		})
	}
}

func TestSplitCpArg(t *testing.T) {
	tests := []struct {
		arg          string
		wantInstance string
		wantPath     string
	}{
		{"dev:/a/b", "dev", "/a/b"},
		{"plain.txt", "", "plain.txt"},
		{"/abs/path", "", "/abs/path"},
		{"./has:colon", "", "./has:colon"},
		{"/abs/has:colon", "", "/abs/has:colon"},
		{"dev:", "dev", ""},
	}
	for _, tt := range tests {
		inst, p := splitCpArg(tt.arg)
		if inst != tt.wantInstance || p != tt.wantPath {
			t.Errorf("splitCpArg(%q) = (%q, %q), want (%q, %q)", tt.arg, inst, p, tt.wantInstance, tt.wantPath)
		}
	}
}

func TestWebdavURL(t *testing.T) {
	tests := []struct {
		endpoint string
		path     string
		want     string
	}{
		{"abc.example.com", "/etc/hosts", "https://abc.example.com/etc/hosts"},
		{"abc.example.com", "//etc//hosts", "https://abc.example.com/etc/hosts"},
		{"abc.example.com", "/dir/with space/f.txt", "https://abc.example.com/dir/with%20space/f.txt"},
		{"abc.example.com", "/a/b/../c", "https://abc.example.com/a/c"},
	}
	for _, tt := range tests {
		if got := webdavURL(tt.endpoint, tt.path); got != tt.want {
			t.Errorf("webdavURL(%q, %q) = %q, want %q", tt.endpoint, tt.path, got, tt.want)
		}
	}
}

// TestWebdavClientNewRequestSetsProxyPortHeader guards the fix for the
// live-verified ingress routing rule (see cpProxyPortHeader's doc comment):
// every request the webdavClient builds must carry cpProxyPortHeader set to
// cpWebdavPort, since AWS's HTTP_INGRESS/ALL_INGRESS proxy otherwise routes
// to its hardcoded default port 8080 regardless of the auth token's
// AllowedPorts, producing 403 Forbidden against a token scoped to any other
// single port.
func TestWebdavClientNewRequestSetsProxyPortHeader(t *testing.T) {
	c := &webdavClient{
		endpoint:   "abc.example.com",
		proxyToken: "tok-123",
		user:       "u",
		pass:       "p",
	}
	req, err := c.newRequest(context.Background(), "GET", "/etc/hosts", nil)
	if err != nil {
		t.Fatalf("newRequest: %v", err)
	}
	if got := req.Header.Get(cpProxyPortHeader); got != strconv.Itoa(cpWebdavPort) {
		t.Errorf("%s header = %q, want %q", cpProxyPortHeader, got, strconv.Itoa(cpWebdavPort))
	}
	if got := req.Header.Get(shellAuthTokenHeader); got != "tok-123" {
		t.Errorf("%s header = %q, want %q", shellAuthTokenHeader, got, "tok-123")
	}
	if user, pass, ok := req.BasicAuth(); !ok || user != "u" || pass != "p" {
		t.Errorf("BasicAuth() = (%q, %q, %v), want (u, p, true)", user, pass, ok)
	}
}

// putTestInstance stores a tracked instance with the given HttpIngress state
// (nil = unknown, i.e. a state file from before the field existed).
func putTestInstance(t *testing.T, app *appContext, httpIngress *bool) state.Instance {
	t.Helper()
	inst := state.Instance{
		Name:        "dev",
		MicrovmId:   "mv-123",
		Endpoint:    "abc.lambda-microvms.example.com",
		Region:      "ap-northeast-1",
		HttpIngress: httpIngress,
	}
	if err := app.store.Put(inst); err != nil {
		t.Fatalf("store.Put: %v", err)
	}
	return inst
}

func TestCpUnknownInstance(t *testing.T) {
	app := newTestApp(t, &fakeMicrovmsAPI{})
	err := runCp(context.Background(), app, cpRequest{instance: "nope", remotePath: "/a", localPath: "b"})
	if err == nil || !strings.Contains(err.Error(), "no locally tracked instance") {
		t.Fatalf("expected unknown-instance error, got %v", err)
	}
}

func TestCpFailsFastWithoutHttpIngress(t *testing.T) {
	fake := &fakeMicrovmsAPI{}
	app := newTestApp(t, fake)
	off := false
	putTestInstance(t, app, &off)

	err := runCp(context.Background(), app, cpRequest{instance: "dev", remotePath: "/a", localPath: t.TempDir() + "/a"})
	if err == nil || !strings.Contains(err.Error(), "--http-ingress") {
		t.Fatalf("expected --http-ingress error, got %v", err)
	}
	if fake.createAuthTokenIn != nil {
		t.Fatal("CreateMicrovmAuthToken was called despite the fast-fail check")
	}
}

// An instance whose HttpIngress state is unknown (pre-existing state file)
// must not fail fast: cp proceeds and requests a port auth token.
func TestCpUnknownHttpIngressAttempts(t *testing.T) {
	fake := &fakeMicrovmsAPI{} // default output carries no token map
	app := newTestApp(t, fake)
	putTestInstance(t, app, nil)

	err := runCp(context.Background(), app, cpRequest{instance: "dev", remotePath: "/a", localPath: t.TempDir() + "/a"})
	if err == nil || !strings.Contains(err.Error(), "auth token response did not include") {
		t.Fatalf("expected missing-token error after passing the fast-fail check, got %v", err)
	}
	if fake.createAuthTokenIn == nil {
		t.Fatal("CreateMicrovmAuthToken was not called")
	}
}

func TestCpUploadRejectsLocalDirectory(t *testing.T) {
	fake := &fakeMicrovmsAPI{}
	app := newTestApp(t, fake)
	on := true
	putTestInstance(t, app, &on)

	err := runCp(context.Background(), app, cpRequest{
		instance: "dev", remotePath: "/tmp/x", localPath: t.TempDir(), upload: true,
	})
	if err == nil || !strings.Contains(err.Error(), "is a directory") {
		t.Fatalf("expected directory error, got %v", err)
	}
}

func TestServiceCreateAuthToken(t *testing.T) {
	fake := &fakeMicrovmsAPI{
		createAuthTokenOut: &lambdamicrovms.CreateMicrovmAuthTokenOutput{
			AuthToken: map[string]string{shellAuthTokenHeader: "tok-123"},
		},
	}
	app := newTestApp(t, fake)

	tokens, err := app.svc.CreateAuthToken(context.Background(), "mv-123", cpWebdavPort, cpTokenExpirationMinutes)
	if err != nil {
		t.Fatalf("CreateAuthToken: %v", err)
	}
	if got := tokens[shellAuthTokenHeader]; got != "tok-123" {
		t.Fatalf("token = %q, want %q", got, "tok-123")
	}

	in := fake.createAuthTokenIn
	if in == nil {
		t.Fatal("CreateMicrovmAuthToken input was not captured")
	}
	if in.MicrovmIdentifier == nil || *in.MicrovmIdentifier != "mv-123" {
		t.Errorf("MicrovmIdentifier = %v, want mv-123", in.MicrovmIdentifier)
	}
	if in.ExpirationInMinutes == nil || *in.ExpirationInMinutes != cpTokenExpirationMinutes {
		t.Errorf("ExpirationInMinutes = %v, want %d", in.ExpirationInMinutes, cpTokenExpirationMinutes)
	}
	if len(in.AllowedPorts) != 1 {
		t.Fatalf("AllowedPorts has %d entries, want 1", len(in.AllowedPorts))
	}
	port, ok := in.AllowedPorts[0].(*types.PortSpecificationMemberPort)
	if !ok {
		t.Fatalf("AllowedPorts[0] is %T, want *types.PortSpecificationMemberPort", in.AllowedPorts[0])
	}
	if port.Value != cpWebdavPort {
		t.Errorf("port = %d, want %d", port.Value, cpWebdavPort)
	}
}
