// Copy this file to $XDG_CONFIG_HOME/bivouac/config.jsonnet (or
// ~/.bivouac/config.jsonnet) and adapt it. See README.md for the IAM
// permissions build_role_arn/execution_role_arn need.
//
// Three native functions are available beyond standard Jsonnet/std:
//   env(name, default)   - environment variable, or default if unset
//   must_env(name)       - environment variable, error if unset
//   tfstate(address)     - a value from Terraform state, looked up by
//                          resource/output address (e.g. "aws_s3_bucket.build.bucket",
//                          "output.build_role_arn"). Requires the
//                          BIVOUAC_TFSTATE environment variable to point at
//                          the state: a local path, or an s3://, gs://,
//                          azurerm:// or Terraform Cloud/Enterprise
//                          "remote://" URL. See
//                          https://github.com/fujiwara/tfstate-lookup

{
  // One of the regions Lambda MicroVMs is available in:
  // us-east-1, us-east-2, us-west-2, eu-west-1, ap-northeast-1
  region: std.native('env')('AWS_REGION', 'ap-northeast-1'),

  // Plain values work exactly as they would in the old TOML config:
  // build_bucket: 'my-bivouac-build-artifacts',
  // build_role_arn: 'arn:aws:iam::123456789012:role/bivouac-build-role',

  // ...or pull them straight out of Terraform state so this config never
  // drifts from what your infra module actually created:
  build_bucket: std.native('tfstate')('aws_s3_bucket.bivouac_build.bucket'),
  build_role_arn: std.native('tfstate')('aws_iam_role.bivouac_build.arn'),

  // Optional. Leave unset (omit the field) if you don't need it.
  execution_role_arn: std.native('env')('BIVOUAC_EXECUTION_ROLE_ARN', null),

  // Default base image for `bivouac build`. See:
  //   aws lambda-microvms list-managed-microvm-images
  base_image_arn: 'arn:aws:lambda:%s:aws:microvm-image:al2023-1' % self.region,

  // Injected as `export KEY="VALUE"` at the start of every SHELL_INGRESS
  // session (both `attach` and the aqua/mise provisioning session in
  // `run`). Confirmed experimentally (not just Dockerfile ENV, but also
  // Lambda's own image-level EnvironmentVariables field): neither reaches
  // that shell, so anything your image needs on PATH (or any other env var)
  // has to be set here instead. Values may reference other shell variables
  // (e.g. "$HOME/...:$PATH") -- they're expanded by the remote shell, not
  // by bivouac. Adjust these paths to match whatever your own
  // images/base/Dockerfile actually installs; bivouac has no built-in
  // knowledge of aqua/mise or any other specific tool.
  session_env: {
    // aqua resolves its shim directory as $AQUA_ROOT_DIR, falling back to
    // $XDG_DATA_HOME/aquaproj-aqua, falling back to ~/.local/share/aquaproj-aqua
    // -- mirror that fallback chain here rather than assuming the default.
    PATH: '${AQUA_ROOT_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/aquaproj-aqua}/bin:$HOME/.local/share/mise/shims:$HOME/.local/bin:$PATH',
  },

  // Optional. If set, bivouac `exec`s this at the end of the session
  // bootstrap (after session_env is applied, so it inherits those exports).
  // Running bash as a login shell additionally sources /etc/profile and
  // ~/.bash_profile -- a second, standard place to configure the
  // environment, on top of session_env. Leave unset to skip this and stay
  // in whatever shell SHELL_INGRESS itself started.
  attach_shell: 'bash --login',
}
