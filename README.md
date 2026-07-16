# bivouac

English | [日本語](README.ja.md)

`bivouac` creates and manages temporary development and execution
environments on [AWS Lambda MicroVMs](https://aws.amazon.com/lambda/lambda-microvms/).
It provides a Docker-like workflow for building an image, starting an isolated
Firecracker microVM, attaching a shell, and copying files.

Instead of baking every development tool into an image, the reference image
contains only an OS, [aqua](https://aquaproj.github.io/),
[mise](https://mise.jdx.dev/), and [rclone](https://rclone.org/). When a
MicroVM starts, `bivouac run` uploads the current project's `aqua.yaml` and/or
mise configuration and installs the requested tools inside the VM. Image
rebuilds are therefore needed only when the base environment changes.

> [!NOTE]
> AWS Lambda MicroVMs launched in June 2026. Check AWS availability, pricing,
> quotas, and regional support before using bivouac in production workflows.

## Features

- Build or update Lambda MicroVM images from a Dockerfile.
- Start disposable MicroVMs in the foreground or background.
- Attach an interactive PTY over AWS-managed `SHELL_INGRESS`.
- Provision aqua and mise tools after boot.
- Copy a single file to or from a VM with `bivouac cp`.
- List and remove running MicroVMs and images.
- Read configuration from Jsonnet, environment variables, or Terraform state.

`build`, `run`, `attach`, `cp`, `ls`, `rm`, and `rmi` are implemented. The
`cp` command currently supports regular files only, not directories.

## Quick start

### 1. Install bivouac

Download the archive for your operating system and CPU from
[GitHub Releases](https://github.com/mackee/bivouac/releases/latest), extract
it, and place `bivouac` (`bivouac.exe` on Windows) somewhere on `PATH`.
Release archives are available for:

| Operating system | Architectures | Archive |
| --- | --- | --- |
| macOS | amd64, arm64 | `tar.gz` |
| Linux | amd64, arm64 | `tar.gz` |
| Windows | amd64, arm64 | `zip` |

Verify the installation:

```console
$ bivouac --version
```

Alternatively, build from source with Go 1.26.1 or later:

```sh
git clone https://github.com/mackee/bivouac.git
cd bivouac
go build -o bivouac ./cmd/bivouac
```

### 2. Prepare AWS

You need:

- An AWS account with Lambda MicroVMs enabled in a supported region.
- An S3 bucket used to stage image build archives.
- An IAM role that Lambda can assume while building an image.
- Local AWS credentials with access to the bucket and Lambda MicroVM APIs.

See [AWS prerequisites](#aws-prerequisites) for the required permissions.

### 3. Create a config file

Copy the example distributed in the release archive or repository:

```sh
mkdir -p ~/.bivouac
cp config.example.jsonnet ~/.bivouac/config.jsonnet
```

On Windows, the default location is
`%USERPROFILE%\.bivouac\config.jsonnet`. Set `BIVOUAC_CONFIG_DIR` or pass
`--config` to use another directory or file.

For a minimal configuration without Terraform, replace the bucket and role
ARN placeholders with your own values:

```jsonnet
{
  region: 'ap-northeast-1',
  build_bucket: 'YOUR_BUILD_BUCKET',
  build_role_arn: 'arn:aws:iam::123456789012:role/bivouac-build-role',
  base_image_arn: 'arn:aws:lambda:%s:aws:microvm-image:al2023-1' % self.region,
  session_env: {
    PATH: '${AQUA_ROOT_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/aquaproj-aqua}/bin:$HOME/.local/share/mise/shims:$HOME/.local/bin:$PATH',
  },
  attach_shell: 'bash --login',
}
```

### 4. Build and run

The release archive and repository include a reference Dockerfile:

```sh
bivouac build -t bivouac-base images/base
bivouac run --name dev bivouac-base
```

The second command starts a MicroVM, provisions the current directory's aqua
or mise configuration when present, and attaches an interactive shell. Press
Ctrl-] to detach without stopping the VM.

```sh
bivouac attach dev   # attach again
bivouac rm dev       # terminate the VM
bivouac rmi bivouac-base
```

## AWS prerequisites

Lambda MicroVMs are currently available in `us-east-1`, `us-east-2`,
`us-west-2`, `eu-west-1`, and `ap-northeast-1`.

The build role needs a trust policy allowing `lambda.amazonaws.com` to call
`sts:AssumeRole` and `sts:TagSession`. At minimum, it also needs permission to
read the staged build archive and write build logs:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": { "Service": "lambda.amazonaws.com" },
      "Action": ["sts:AssumeRole", "sts:TagSession"]
    }
  ]
}
```

Attach a permissions policy such as:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": "s3:GetObject",
      "Resource": "arn:aws:s3:::YOUR_BUILD_BUCKET/*"
    },
    {
      "Effect": "Allow",
      "Action": [
        "logs:CreateLogGroup",
        "logs:CreateLogStream",
        "logs:PutLogEvents"
      ],
      "Resource": "arn:aws:logs:*:*:*"
    }
  ]
}
```

The local credentials selected by the AWS SDK default credential chain
(`AWS_PROFILE`, environment variables, and so on) need:

- `s3:PutObject` for `bivouac build`.
- The `lambda` actions used by the CLI. `lambda:*` is the simplest policy
  while evaluating bivouac; narrow it to the MicroVM image, instance, token,
  and list operations for production use.
- `iam:PassRole` for the configured build role and optional execution role.
- `lambda:PassNetworkConnector` for connectors passed to `RunMicrovm`.

bivouac does not create custom network connectors. If you use
`--egress-connector`, create the connector separately and pass its ARN. The
default `INTERNET_EGRESS`, `SHELL_INGRESS`, and `HTTP_INGRESS` connectors are
AWS-managed.

See AWS's [Security and permissions](https://docs.aws.amazon.com/lambda/latest/dg/microvms-security.html)
reference when replacing the broad evaluation policy with least privilege.

## Configuration

The default config file is `~/.bivouac/config.jsonnet`. If
`BIVOUAC_CONFIG_DIR` is set, bivouac uses
`$BIVOUAC_CONFIG_DIR/config.jsonnet`. A specific file can be selected with
`--config`.

The Jsonnet result must contain `region`, `build_bucket`, `build_role_arn`,
and `base_image_arn`. `execution_role_arn`, `session_env`, and `attach_shell`
are optional. See [config.example.jsonnet](config.example.jsonnet) for a full
example.

Three native functions are available in addition to standard Jsonnet:

- `std.native('env')(name, default)` reads an environment variable.
- `std.native('must_env')(name)` reads a required environment variable.
- `std.native('tfstate')(address)` reads a Terraform resource or output from
  the state selected by `BIVOUAC_TFSTATE`.

`BIVOUAC_TFSTATE` accepts a local path or an `s3://`, `gs://`, `azurerm://`,
or Terraform Cloud/Enterprise `remote://` URL through
[tfstate-lookup](https://github.com/fujiwara/tfstate-lookup).

### Shell environment

An AWS `SHELL_INGRESS` shell does not inherit all environment variables from
the MicroVM image. bivouac handles this in two stages:

1. It re-exports PID 1's environment from `/proc/1/environ` when the remote
   shell is bash.
2. It applies `session_env`, then optionally executes `attach_shell`.

Use `session_env` for paths or variables that every attached and provisioning
session needs. The reference image's aqua and mise paths are shown in the
example configuration.

## Commands

```sh
# Build or update an image
bivouac build -t my-image path/to/context

# Start and attach
bivouac run --name dev my-image

# Start in the background
bivouac run --name dev -d my-image

# Reattach
bivouac attach dev

# List instances or images
bivouac ls
bivouac ls --images

# Remove an instance or image
bivouac rm dev
bivouac rmi my-image
```

`bivouac run` discovers `aqua.yaml`/`aqua.yml` and
`.mise.toml`/`mise.toml`/`.config/mise/config.toml` in the current directory.
Use `--aqua` or `--mise` to select another file. If neither configuration is
found, the VM starts without a provisioning shell session.

Every command accepts `--debug`. Debug output includes AWS calls and session
or transfer lifecycle details, but does not log authentication tokens,
WebDAV credentials, command lines, or environment values.

### Copying files

`bivouac cp` copies one regular file between the local machine and a running
MicroVM. Start the VM with `--http-ingress` first:

```sh
bivouac run --name dev --http-ingress bivouac-base
bivouac cp ./local.tar.gz dev:/root/local.tar.gz
bivouac cp dev:/var/log/app.log ./app.log
```

Each transfer starts a temporary `rclone serve webdav` process inside the VM,
protected by one-time WebDAV credentials and a short-lived AWS port-scoped
token. `rclone` must be available at `/usr/local/bin/rclone`; the reference
image installs it there.

The AWS ingress proxy routes to port 8080 by default. bivouac sends
`X-aws-proxy-port: 8384` and requests an auth token restricted to port 8384,
following AWS's documented
[MicroVM port-routing behavior](https://docs.aws.amazon.com/lambda/latest/dg/microvms-launching.html#microvms-launching-port-routing).

## Local state

bivouac stores its local name-to-MicroVM mapping in
`~/.bivouac/state.json`, or `$BIVOUAC_CONFIG_DIR/state.json` when that
variable is set. This file contains MicroVM IDs and endpoints and should not
be committed to a repository.

## Development and releases

Run the test suite with:

```sh
go test ./...
```

To validate the GoReleaser configuration and build all release artifacts
without publishing them:

```sh
goreleaser check
goreleaser release --snapshot --clean
```

Pushing a semantic-version tag such as `v0.1.0` triggers the GitHub Actions
release workflow. It tests the code, builds the six platform/architecture
targets, publishes archives to GitHub Releases, and uploads
`checksums.txt`.

Release binaries are not currently code-signed or notarized. Compare a
download's SHA-256 digest with `checksums.txt`; macOS or Windows may also ask
you to approve the unsigned executable before first use.

## License

[MIT](LICENSE)
