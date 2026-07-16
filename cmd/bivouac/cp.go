package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/mackee/bivouac/internal/shellsession"
	"github.com/mackee/bivouac/internal/state"
)

// cpWebdavPort is the fixed in-VM port the on-demand rclone WebDAV daemon
// listens on during a `bivouac cp` transfer. The port auth token issued for
// the transfer is scoped to exactly this port. Defined once here; nothing at
// `run` time needs it (RunMicrovmInput has no port configuration -- the
// HTTP_INGRESS connector is attached as a bare ARN). This port-scoping via
// CreateMicrovmAuthToken's AllowedPorts is orthogonal to which named ingress
// connector (HTTP_INGRESS vs. the mutually-exclusive-with-SHELL_INGRESS
// ALL_INGRESS) is attached to the MicroVM, so it is unaffected by which one
// `run` chooses.
//
// It does NOT need to be 8080 (Lambda's default in-VM target port): every
// request also carries the cpProxyPortHeader header naming this exact port,
// which always overrides the default. See that constant for the verified
// routing rule.
const cpWebdavPort = 8384

// cpProxyPortHeader is the AWS-reserved header that selects which in-VM port
// the HTTP_INGRESS/ALL_INGRESS proxy forwards a request to, overriding the
// service's default of port 8080.
//
// Verified against the live service (2026-07-16, ap-northeast-1): Lambda
// picks the target port in-VM by this priority order -- (1) this header,
// (2) a "lambda-microvms.port.<N>" WebSocket subprotocol (not applicable to
// plain HTTPS), (3) a hardcoded default of port 8080. The chosen port must
// also be within the auth token's AllowedPorts or the proxy replies 403
// Forbidden ("Access to port denied") regardless of what the header says.
// This matches AWS's own docs: "By default, Lambda routes inbound traffic to
// port 8080 within your MicroVM. To route to a different port, include the
// X-aws-proxy-port header in your request." --
// https://docs.aws.amazon.com/lambda/latest/dg/microvms-launching.html#microvms-launching-port-routing
// and https://docs.aws.amazon.com/lambda/latest/dg/microvms-networking.html#microvms-networking-port-routing
//
// Confirmed empirically: a token scoped to AllowedPorts=[8384] plus a plain
// request with no port header reproducibly got 403 Forbidden ("Access to
// port denied") -- the previous bug this constant fixes, since the request
// was silently defaulting to port 8080 while rclone listened on 8384 and
// 8080 wasn't an allowed port. Adding this header (value "8384") against the
// exact same token instead reproducibly got 200 OK from rclone itself, and a
// PUT+GET round trip through the proxy with this header returned the
// uploaded bytes back byte-for-byte.
const cpProxyPortHeader = "X-aws-proxy-port"

// cpTokenExpirationMinutes matches the SDK-documented maximum (60 minutes);
// the token only needs to outlive a single transfer.
const cpTokenExpirationMinutes = 60

// rcloneBinPath is where images/base/Dockerfile installs rclone, the
// file-transfer daemon `cp` starts on demand inside the MicroVM.
const rcloneBinPath = "/usr/local/bin/rclone"

// In-VM scratch files for the per-transfer rclone daemon.
const (
	cpWebdavPidPath = "/tmp/bivouac-webdav.pid"
	cpWebdavLogPath = "/tmp/bivouac-webdav.log"
)

// Readiness polling for the WebDAV daemon as seen through the ingress proxy.
const (
	cpReadyTimeout  = 15 * time.Second
	cpReadyInterval = 300 * time.Millisecond
)

func newCpCmd(app *appContext) *cobra.Command {
	return &cobra.Command{
		Use:   "cp SRC DST",
		Short: "Copy a single file between the local machine and a MicroVM (INSTANCE:PATH on exactly one side)",
		Long: `Copy a single regular file between the local machine and a running MicroVM,
scp-style: exactly one of SRC/DST must be INSTANCE:PATH (remote paths must be
absolute). Requires the instance to have been started with
` + "`bivouac run --http-ingress`" + `, and rclone baked into the image (images/base
does this). Directories are not supported yet.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := parseCpArgs(args[0], args[1])
			if err != nil {
				return err
			}
			return runCp(cmd.Context(), app, req)
		},
	}
}

// cpRequest is a parsed, validated pair of `cp` arguments.
type cpRequest struct {
	instance   string
	remotePath string
	localPath  string
	upload     bool // true: local -> MicroVM, false: MicroVM -> local
}

// splitCpArg splits an scp-style argument into an instance prefix and a
// path. A colon marks a remote path only when it appears before any slash;
// this keeps local paths containing colons usable via the same escape hatch
// as scp (prefix with ./ or an absolute directory).
func splitCpArg(arg string) (instance, p string) {
	i := strings.Index(arg, ":")
	if i < 0 || strings.Contains(arg[:i], "/") {
		return "", arg
	}
	return arg[:i], arg[i+1:]
}

// parseCpArgs validates that exactly one side references an instance and
// that the remote path is a non-empty absolute path.
func parseCpArgs(src, dst string) (cpRequest, error) {
	srcInst, srcPath := splitCpArg(src)
	dstInst, dstPath := splitCpArg(dst)

	var req cpRequest
	switch {
	case srcInst == "" && dstInst == "":
		return cpRequest{}, fmt.Errorf("neither SRC nor DST references an instance; exactly one side must be INSTANCE:PATH")
	case srcInst != "" && dstInst != "":
		return cpRequest{}, fmt.Errorf("both SRC and DST reference an instance; copying between two MicroVMs is not supported")
	case srcInst != "":
		req = cpRequest{instance: srcInst, remotePath: srcPath, localPath: dstPath, upload: false}
	default:
		req = cpRequest{instance: dstInst, remotePath: dstPath, localPath: srcPath, upload: true}
	}

	if req.remotePath == "" {
		return cpRequest{}, fmt.Errorf("remote path after %q must not be empty", req.instance+":")
	}
	if !strings.HasPrefix(req.remotePath, "/") {
		return cpRequest{}, fmt.Errorf("remote path %q must be absolute (the MicroVM side has no notion of a working directory)", req.remotePath)
	}
	if req.localPath == "" {
		return cpRequest{}, fmt.Errorf("local path must not be empty")
	}
	return req, nil
}

// webdavURL builds the HTTPS URL for remotePath on the MicroVM's endpoint
// (as stored in state, scheme-less). url.URL handles per-segment escaping.
// The endpoint has no separate per-port host/URL form -- the in-VM port is
// selected purely via cpProxyPortHeader, set on every request by
// webdavClient.newRequest; see cpProxyPortHeader's doc comment for the
// verified routing rule and evidence.
func webdavURL(endpoint, remotePath string) string {
	u := url.URL{Scheme: "https", Host: endpoint, Path: path.Clean("/" + remotePath)}
	return u.String()
}

func runCp(ctx context.Context, app *appContext, req cpRequest) error {
	inst, ok := app.store.Get(req.instance)
	if !ok {
		return fmt.Errorf("no locally tracked instance named %q (see `bivouac ls`)", req.instance)
	}
	// Fail fast only when we know for sure the connector is missing; nil
	// means the instance predates HttpIngress tracking, so attempt anyway.
	if inst.HttpIngress != nil && !*inst.HttpIngress {
		return fmt.Errorf("instance %q was started without --http-ingress; re-run with --http-ingress to enable cp (start a new instance with `bivouac run --http-ingress`)", req.instance)
	}

	var localFile *os.File
	var localSize int64
	localDst := req.localPath
	if req.upload {
		f, err := os.Open(req.localPath)
		if err != nil {
			return fmt.Errorf("open local file: %w", err)
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			return fmt.Errorf("stat %s: %w", req.localPath, err)
		}
		if fi.IsDir() {
			return fmt.Errorf("%s is a directory; `bivouac cp` only supports single regular files", req.localPath)
		}
		localFile, localSize = f, fi.Size()
	} else {
		// scp behavior: an existing local directory as DST means "put the
		// file inside it under its remote base name".
		if fi, err := os.Stat(req.localPath); err == nil && fi.IsDir() {
			localDst = filepath.Join(req.localPath, path.Base(req.remotePath))
		}
	}

	// Issue the port auth token up front so an instance whose HTTP_INGRESS
	// state is unknown fails here, before a daemon is started.
	tokens, err := app.svc.CreateAuthToken(ctx, inst.MicrovmId, cpWebdavPort, cpTokenExpirationMinutes)
	if err != nil {
		return err
	}
	proxyToken, ok := tokens[shellAuthTokenHeader]
	if !ok {
		return fmt.Errorf("auth token response did not include %q", shellAuthTokenHeader)
	}
	slog.Debug("created port auth token",
		"microvm_id", inst.MicrovmId,
		"port", cpWebdavPort,
		"expiration_minutes", cpTokenExpirationMinutes,
		"token_present", proxyToken != "")

	sess, err := dialShellSession(ctx, app, inst)
	if err != nil {
		return err
	}
	defer sess.Close()

	user, err := randomHex(16)
	if err != nil {
		return err
	}
	pass, err := randomHex(16)
	if err != nil {
		return err
	}

	if err := cpRemotePreflight(ctx, sess, req); err != nil {
		return err
	}

	if err := startWebdavDaemon(ctx, sess, user, pass); err != nil {
		return err
	}
	defer func() {
		// Best-effort kill, on a fresh context so it still runs when ctx
		// was canceled mid-transfer.
		killCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		kill := fmt.Sprintf("kill $(cat %s) 2>/dev/null; rm -f %s", cpWebdavPidPath, cpWebdavPidPath)
		code, err := sess.RunAndWait(killCtx, kill, io.Discard)
		slog.Debug("webdav daemon kill finished", "exit_code", code, "error", err)
	}()

	dav := &webdavClient{
		endpoint:   inst.Endpoint,
		proxyToken: proxyToken,
		user:       user,
		pass:       pass,
	}
	if err := dav.waitReady(ctx); err != nil {
		return err
	}

	if req.upload {
		if err := dav.upload(ctx, req.remotePath, localFile, localSize); err != nil {
			return err
		}
		fmt.Printf("Uploaded %s -> %s:%s (%d bytes)\n", req.localPath, req.instance, req.remotePath, localSize)
		return nil
	}

	n, err := dav.download(ctx, req.remotePath, localDst)
	if err != nil {
		return err
	}
	fmt.Printf("Downloaded %s:%s -> %s (%d bytes)\n", req.instance, req.remotePath, localDst, n)
	return nil
}

// dialShellSession opens a bootstrapped SHELL_INGRESS session to inst, the
// same sequence attach/provision use.
func dialShellSession(ctx context.Context, app *appContext, inst state.Instance) (*shellsession.Session, error) {
	tokens, err := app.svc.CreateShellAuthToken(ctx, inst.MicrovmId, shellTokenExpirationMinutes)
	if err != nil {
		return nil, err
	}
	token, ok := tokens[shellAuthTokenHeader]
	if !ok {
		return nil, fmt.Errorf("shell auth token response did not include %q", shellAuthTokenHeader)
	}
	slog.Debug("created shell auth token",
		"microvm_id", inst.MicrovmId,
		"expiration_minutes", shellTokenExpirationMinutes,
		"token_present", token != "")

	sess, err := shellsession.Dial(ctx, inst.Endpoint, token)
	if err != nil {
		return nil, err
	}
	if err := sendSessionBootstrap(ctx, sess, app.cfg.SessionEnv, app.cfg.AttachShell); err != nil {
		sess.Close()
		return nil, err
	}
	return sess, nil
}

// cpRemotePreflight checks the remote side over the shell session before any
// daemon is started: for a download the remote path must be a regular file
// (not a directory -- v1 limitation); for an upload the destination must not
// be an existing directory, and its parent directory is created.
//
// The check runs in a subshell (parentheses) deliberately: RunAndWait sends
// commands to the session's one long-lived interactive shell, so a bare
// `exit` would terminate that shell itself. AWS's SHELL_INGRESS endpoint
// does not close the WebSocket when the shell process dies (see
// shellsession.ErrDetached's doc comment), so the resulting failure mode was
// not an error but RunAndWait blocking forever waiting for a completion
// marker no shell was left alive to print (observed live: every download
// hung indefinitely, since the success path was `exit 0` in the current
// shell). A subshell's exit only ends the subshell and becomes its exit
// status, which RunAndWait's marker then reports normally.
func cpRemotePreflight(ctx context.Context, sess *shellsession.Session, req cpRequest) error {
	var check string
	if req.upload {
		check = fmt.Sprintf(`( if [ -d %q ]; then exit 21; fi; mkdir -p "$(dirname %q)" )`, req.remotePath, req.remotePath)
	} else {
		check = fmt.Sprintf(`( if [ -d %q ]; then exit 21; elif [ -f %q ]; then exit 0; else exit 22; fi )`, req.remotePath, req.remotePath)
	}

	code, err := sess.RunAndWait(ctx, check, io.Discard)
	if err != nil {
		return fmt.Errorf("check remote path %s: %w", req.remotePath, err)
	}
	switch code {
	case 0:
		return nil
	case 21:
		return fmt.Errorf("%s is a directory on the MicroVM; `bivouac cp` only supports single regular files", req.remotePath)
	case 22:
		return fmt.Errorf("%s: no such file on the MicroVM", req.remotePath)
	default:
		return fmt.Errorf("check remote path %s exited with status %d", req.remotePath, code)
	}
}

// startWebdavDaemon launches rclone's WebDAV server in the background inside
// the MicroVM, serving the filesystem root so absolute remote paths map
// directly to URL paths. It binds 0.0.0.0 rather than loopback because the
// AWS ingress proxy reaches the MicroVM from outside the guest; whether it
// targets loopback is undocumented, so all interfaces is the safe choice
// (the port is unreachable except through the proxy, and the per-transfer
// random credentials gate access regardless).
func startWebdavDaemon(ctx context.Context, sess *shellsession.Session, user, pass string) error {
	start := fmt.Sprintf(
		"nohup %s serve webdav --addr 0.0.0.0:%d --user %s --pass %s / </dev/null >%s 2>&1 & echo $! > %s",
		rcloneBinPath, cpWebdavPort, user, pass, cpWebdavLogPath, cpWebdavPidPath,
	)
	// Deliberately not logging the start command string: it embeds the
	// per-transfer WebDAV credentials.
	code, err := sess.RunAndWait(ctx, start, io.Discard)
	slog.Debug("webdav daemon start finished", "port", cpWebdavPort, "exit_code", code, "error", err)
	if err != nil {
		return fmt.Errorf("start webdav daemon: %w", err)
	}
	if code != 0 {
		return fmt.Errorf("start webdav daemon exited with status %d (is rclone present at %s in the image?)", code, rcloneBinPath)
	}
	return nil
}

// webdavClient performs the actual HTTP transfer against the per-transfer
// rclone daemon through the AWS ingress proxy. Every request carries both
// the proxy auth token (X-aws-proxy-auth) and the daemon's one-off basic
// auth credentials.
type webdavClient struct {
	endpoint   string
	proxyToken string
	user       string
	pass       string
	client     http.Client
}

func (c *webdavClient) newRequest(ctx context.Context, method, remotePath string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, webdavURL(c.endpoint, remotePath), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set(shellAuthTokenHeader, c.proxyToken)
	req.Header.Set(cpProxyPortHeader, strconv.Itoa(cpWebdavPort))
	req.SetBasicAuth(c.user, c.pass)
	return req, nil
}

// do executes req, logging method, URL, and response status at debug level.
// Headers are never logged: they carry the proxy auth token and the WebDAV
// basic-auth credentials.
func (c *webdavClient) do(req *http.Request) (*http.Response, error) {
	resp, err := c.client.Do(req)
	if err != nil {
		slog.Debug("webdav request failed", "method", req.Method, "url", req.URL.String(), "error", err)
		return nil, err
	}
	slog.Debug("webdav request", "method", req.Method, "url", req.URL.String(), "status", resp.StatusCode)
	return resp, nil
}

// waitReady polls the daemon's root through the proxy until any HTTP
// response other than a gateway error comes back. Connection failures and
// 502/503/504 mean "daemon or proxy route not up yet"; anything else (200,
// 404, ...) proves the request reached rclone.
func (c *webdavClient) waitReady(ctx context.Context) error {
	deadline := time.Now().Add(cpReadyTimeout)
	var lastErr error
	for attempt := 1; ; attempt++ {
		req, err := c.newRequest(ctx, http.MethodGet, "/", nil)
		if err != nil {
			return err
		}
		resp, err := c.do(req)
		if err == nil {
			status := resp.StatusCode
			resp.Body.Close()
			switch status {
			case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
				lastErr = fmt.Errorf("proxy returned %s", resp.Status)
			default:
				slog.Debug("webdav daemon ready", "attempt", attempt, "status", status)
				return nil
			}
		} else {
			lastErr = err
		}
		slog.Debug("webdav daemon not ready yet", "attempt", attempt, "reason", lastErr)

		if time.Now().After(deadline) {
			return fmt.Errorf("webdav daemon did not become reachable through the ingress proxy within %s: %w", cpReadyTimeout, lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(cpReadyInterval):
		}
	}
}

func (c *webdavClient) upload(ctx context.Context, remotePath string, body io.Reader, size int64) error {
	req, err := c.newRequest(ctx, http.MethodPut, remotePath, body)
	if err != nil {
		return err
	}
	req.ContentLength = size

	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("upload to %s: %w", remotePath, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return httpStatusError("upload to "+remotePath, resp)
	}
	return nil
}

// download GETs remotePath and streams it to a temp file next to localDst,
// atomically renaming into place only on full success.
func (c *webdavClient) download(ctx context.Context, remotePath, localDst string) (int64, error) {
	req, err := c.newRequest(ctx, http.MethodGet, remotePath, nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.do(req)
	if err != nil {
		return 0, fmt.Errorf("download %s: %w", remotePath, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return 0, httpStatusError("download "+remotePath, resp)
	}

	tmp, err := os.CreateTemp(filepath.Dir(localDst), ".bivouac-cp-*")
	if err != nil {
		return 0, fmt.Errorf("create temp file for download: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	n, err := io.Copy(tmp, resp.Body)
	if err != nil {
		tmp.Close()
		return 0, fmt.Errorf("download %s: %w", remotePath, err)
	}
	if err := tmp.Close(); err != nil {
		return 0, fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, localDst); err != nil {
		return 0, fmt.Errorf("move download into place: %w", err)
	}
	return n, nil
}

// httpStatusError renders a non-2xx response, including (a bounded amount
// of) the body, which carries rclone's or the proxy's actual error message.
func httpStatusError(action string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		return fmt.Errorf("%s: %s", action, resp.Status)
	}
	return fmt.Errorf("%s: %s: %s", action, resp.Status, msg)
}

// randomHex returns n random bytes as a hex string, for the per-transfer
// WebDAV credentials.
func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random credentials: %w", err)
	}
	return hex.EncodeToString(b), nil
}
