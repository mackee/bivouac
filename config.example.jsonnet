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
}
