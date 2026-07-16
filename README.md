# bivouac

`bivouac` creates and manages temporary development/execution environments on
[AWS Lambda MicroVMs](https://aws.amazon.com/lambda/lambda-microvms/)
(Firecracker microVMs, launched June 2026). Instead of baking every tool
version into the image, a `bivouac` image only needs an OS plus
[aqua](https://aquaproj.github.io/) and [mise](https://mise.jdx.dev/)
themselves; the actual toolset comes from your project's `aqua.yaml`/mise
config and is installed **after** the MicroVM boots, via `bivouac run`. This
sidesteps MicroVM image builds being slow (2-3 minutes) and having no Docker
layer cache -- you rebuild the image rarely (OS/aqua/mise updates only), not
every time your toolset changes. [rclone](https://rclone.org/) is the one
exception, baked directly into the image as the file-transfer daemon behind
the `bivouac cp` command.

Interaction with a running MicroVM (both `bivouac attach`'s interactive shell
and `bivouac run`'s `aqua install`/`mise install` step) goes over AWS's
native `SHELL_INGRESS` connector, a PTY-over-WebSocket channel. No custom
in-VM agent is required.

## Status

`build`, `run`, `attach`, `ls`, `rm`, `rmi`, and `cp` are implemented. `cp`
is limited to single regular files for now (no directories).

## Prerequisites

- An AWS account with Lambda MicroVMs enabled, in one of: `us-east-1`,
  `us-east-2`, `us-west-2`, `eu-west-1`, `ap-northeast-1`.
- An S3 bucket to stage build artifacts in.
- An IAM role for `bivouac build` (the "build role") with at least:

  ```json
  {
    "Version": "2012-10-17",
    "Statement": [
      { "Effect": "Allow", "Action": "s3:GetObject", "Resource": "arn:aws:s3:::YOUR_BUCKET/*" },
      { "Effect": "Allow", "Action": ["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"], "Resource": "arn:aws:logs:*:*:*" }
    ]
  }
  ```

  with a trust policy allowing `lambda.amazonaws.com` to assume it.

- Your local AWS credentials (whatever `aws-sdk-go-v2`'s default credential
  chain picks up -- `AWS_PROFILE`, environment variables, etc.) need
  `lambdamicrovms:*` and `lambdacore:CreateNetworkConnector` (only needed if
  you pass a custom `--egress-connector`; the default `INTERNET_EGRESS`/
  `SHELL_INGRESS` connectors are AWS-managed and need no setup).

## Setup

```sh
go build -o bivouac ./cmd/bivouac
cp config.example.jsonnet ~/.bivouac/config.jsonnet   # then edit it
```

### Config file (Jsonnet)

`~/.bivouac/config.jsonnet` (or `$XDG_CONFIG_HOME/bivouac/config.jsonnet`, or
a path passed via `--config`) must evaluate to a JSON object with `region`,
`build_bucket`, `build_role_arn`, and `base_image_arn` (`execution_role_arn`
is optional). See `config.example.jsonnet` for a full example. Beyond
standard Jsonnet/`std`, three native functions are available, matching the
pattern used by [ecspresso](https://github.com/kayac/ecspresso)/[lambroll](https://github.com/fujiwara/lambroll):

- `std.native('env')(name, default)` -- an environment variable, or `default` if unset.
- `std.native('must_env')(name)` -- an environment variable, erroring if unset.
- `std.native('tfstate')(address)` -- a value looked up from Terraform state
  by resource/output address (e.g. `"aws_s3_bucket.build.bucket"`,
  `"output.build_role_arn"`), via
  [fujiwara/tfstate-lookup](https://github.com/fujiwara/tfstate-lookup). Set
  the `BIVOUAC_TFSTATE` environment variable to the state location -- a local
  file path, or an `s3://`, `gs://`, `azurerm://` or Terraform Cloud/Enterprise
  `remote://` URL -- before running `bivouac`. Without `BIVOUAC_TFSTATE` set,
  calling `tfstate(...)` fails with a message telling you to set it.

```jsonnet
{
  region: std.native('env')('AWS_REGION', 'ap-northeast-1'),
  build_bucket: std.native('tfstate')('aws_s3_bucket.bivouac_build.bucket'),
  build_role_arn: std.native('tfstate')('aws_iam_role.bivouac_build.arn'),
  base_image_arn: 'arn:aws:lambda:%s:aws:microvm-image:al2023-1' % self.region,
  session_env: {
    PATH: '${AQUA_ROOT_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/aquaproj-aqua}/bin:$HOME/.local/share/mise/shims:$HOME/.local/bin:$PATH',
  },
  attach_shell: 'bash --login',
}
```

### `session_env` / `attach_shell`: fixing the environment inside SHELL_INGRESS sessions

AWS's `SHELL_INGRESS` shell does not inherit the MicroVM's configured
environment on its own. This was tested directly, isolating each candidate
mechanism in turn (with bivouac's own bootstrap injection disabled so the
test wasn't self-fulfilling): a Dockerfile `ENV` var was invisible when
attached, and so was a var set via Lambda's own (separate, non-Docker)
`EnvironmentVariables` field on the MicroVM image. Neither is documented by
AWS either way. Without `session_env`, anything not on the OS default PATH
(`/usr/local/bin:/usr/bin`) -- including `aqua`/`mise` and whatever they
install -- won't be found by name once you're actually attached.

bivouac addresses this in two layers, both configured in the config file
rather than assumed by bivouac itself (it has no built-in knowledge of
aqua, mise, or any other specific tool):

- **`session_env`** (an object of env var name to value) is injected as
  `export KEY="VALUE"` at the very start of every `SHELL_INGRESS` session
  bivouac opens -- both `attach` and the aqua/mise provisioning session
  `run` opens internally. Values may reference other shell variables (e.g.
  `"$HOME/...:$PATH"`); they're expanded by the remote shell, not by
  bivouac. Before this runs, bivouac also re-exports the container's real
  environment by reading `/proc/1/environ` (best-effort, requires bash;
  silently skipped otherwise) -- so anything your Dockerfile's `ENV`
  actually set on the running container is picked up automatically, and
  `session_env` only needs to cover what isn't already there.
- **`attach_shell`**, if set, is `exec`'d at the end of that bootstrap (after
  `session_env`, so it inherits those exports). Running e.g. `bash --login`
  additionally sources the shell's own startup files (`/etc/profile`,
  `~/.bash_profile`) as a second, standard place to configure the session --
  confirmed this doesn't clobber a PATH already exported before the exec
  (AL2023's `/etc/profile` only prepends missing directories). Leave unset
  to skip this and stay in whatever shell `SHELL_INGRESS` itself started.

The example above matches `images/base/Dockerfile`'s own aqua/mise install
locations.

Build the reference base image once:

```sh
./bivouac build -t bivouac-base images/base
```

## Usage

```sh
# Build a custom image (or reuse images/base/Dockerfile as-is)
bivouac build -t my-image path/to/context

# Start a MicroVM, push ./aqua.yaml and/or ./mise.toml if present, install,
# then attach an interactive shell (like `docker run -it`)
bivouac run --name dev bivouac-base

# Same, but stay in the background instead of attaching
bivouac run --name dev -d bivouac-base

# Reattach later
bivouac attach dev

# Copy a single file to/from a MicroVM (scp-style; requires --http-ingress at
# run time, and remote paths must be absolute)
bivouac run --name dev --http-ingress bivouac-base
bivouac cp ./local.tar.gz dev:/root/local.tar.gz
bivouac cp dev:/var/log/app.log ./app.log

# List running instances / images
bivouac ls
bivouac ls --images

# Tear down
bivouac rm dev
bivouac rmi my-image
```

Every command accepts a global `--debug` flag that prints debug-level logs to
stderr (AWS API calls, shell-session and WebDAV transfer internals; tokens and
credentials are never logged).

`bivouac run` looks for `aqua.yaml`/`aqua.yml` and
`.mise.toml`/`mise.toml`/`.config/mise/config.toml` in the current directory
by default; use `--aqua`/`--mise` to point elsewhere. If neither is found, no
shell session is opened for provisioning at all -- `run` is a plain MicroVM
boot.

### `bivouac cp`

`cp` copies a **single regular file** between your machine and a running
MicroVM, scp-style: exactly one of SRC/DST is `INSTANCE:PATH`, and remote
paths must be absolute. Directories aren't supported yet.

Under the hood, each `cp` opens a short-lived `SHELL_INGRESS` session to
start `rclone serve webdav` inside the MicroVM (with one-off random
credentials, serving the filesystem root so absolute paths map directly),
performs the transfer as a plain HTTPS PUT/GET against the MicroVM's
endpoint, and kills the daemon when done. This has two requirements:

- The instance must have been started with `bivouac run --http-ingress`, so
  the AWS-managed `HTTP_INGRESS` connector can route the HTTPS request to the
  in-VM daemon (note: `ALL_INGRESS` cannot be combined with `SHELL_INGRESS`,
  which `cp` also needs for its rclone-over-PTY session, so `HTTP_INGRESS` is
  used instead). `cp` fails fast with a clear error when it knows the
  connector is missing (instances started by older bivouac versions are
  attempted anyway). Each transfer authenticates to the ingress proxy with a
  short-lived port-scoped token (`CreateMicrovmAuthToken`, sent as
  `X-aws-proxy-auth`) in addition to the WebDAV credentials.
- `rclone` must exist at `/usr/local/bin/rclone` in the image
  (`images/base/Dockerfile` installs it).

**Port routing (verified against the live service, 2026-07-16):** the
in-VM port a request reaches is *not* implied by the URL or by the auth
token's `AllowedPorts` alone. AWS's ingress proxy always forwards to a
hardcoded default of port 8080 unless the request carries an
`X-aws-proxy-port` header naming a different port -- and even then, that
port must also be listed in the token's `AllowedPorts` or the proxy replies
`403 Forbidden: Access to port denied`. `cp` therefore sends
`X-aws-proxy-port: 8384` (rclone's fixed listening port) on every WebDAV
request, alongside a token scoped to `AllowedPorts: [8384]`. This matches
AWS's documented behavior ("By default, Lambda routes inbound traffic to
port 8080 within your MicroVM. To route to a different port, include the
`X-aws-proxy-port` header in your request." --
[Connecting to a MicroVM](https://docs.aws.amazon.com/lambda/latest/dg/microvms-launching.html#microvms-launching-port-routing)),
and was confirmed end-to-end with a live PUT+GET round trip through the
proxy.

## Local state

`bivouac` tracks running instances by name in `~/.bivouac/state.json`
(`$XDG_CONFIG_HOME/bivouac/state.json` if that's set), since AWS Lambda
MicroVMs has no name for a running MicroVM -- only an opaque `MicrovmId`.
MicroVM *images* do have a native, unique `Name`, so no local tracking is
needed for `build`/`rmi`/`ls --images`.

## Verifying against real AWS

This was implemented and unit-tested (`go test ./...`, pure logic like the
shell-output marker scanner) without access to a real AWS account from this
environment. Before relying on it, run the full loop yourself in a region
above:

```sh
bivouac build -t bivouac-base images/base
bivouac run --name smoke-test --http-ingress bivouac-base
# ... poke around in the attached shell, Ctrl-D to exit ...
bivouac cp /etc/hosts smoke-test:/tmp/hosts
bivouac cp smoke-test:/tmp/hosts ./hosts.back
bivouac ls
bivouac rm smoke-test
bivouac rmi bivouac-base
```
