# Reference base image for `bivouac build`.
#
# This intentionally installs only aqua and mise themselves, not any tools
# they manage -- `bivouac run` pushes your project's aqua.yaml/mise config
# into the MicroVM after boot and runs `aqua install`/`mise install` there.
# Baking specific tool versions into this image would require a full
# `bivouac build` (2-3 minutes, no layer cache) every time a project's
# toolset changes; deferring installation to run time means this image only
# needs to be rebuilt when the OS layer or aqua/mise themselves change.
#
# rclone is the one deliberate exception to that rule: it's infrastructure
# for the `bivouac cp` file-transfer command (started on demand inside the
# MicroVM as `rclone serve webdav`), not a project-managed tool, so it's
# baked in directly below and must work without any aqua/mise provisioning
# having run.
#
# No HTTP server is started here: interaction happens entirely over the
# AWS-managed SHELL_INGRESS connector, so the CMD just keeps the MicroVM's
# init process alive.
FROM public.ecr.aws/lambda/microvms:al2023-minimal

# curl is intentionally omitted: the base image already ships curl-8.17.0,
# and installing the "curl" package here conflicts with it (dnf refuses to
# swap in a different curl-minimal/curl build over the one that's already
# present).
RUN dnf install -y \
      unzip \
      tar \
      gzip \
      git \
      ca-certificates \
      which \
    && dnf clean all

# aqua: https://aquaproj.github.io/docs/tutorial/quick-start/
#
# Installed via a direct checksum-verified download rather than the official
# aqua-installer script. That script bootstraps an old aqua binary (v2.27.4)
# and has it self-update to AQUA_VERSION via `aqua update-aqua`, which
# invokes aqua's bundled slsa-verifier to check the newer release's
# provenance -- verification of every release after v2.27.4 fails ("could
# not find a matching valid signature entry") regardless of target version,
# seemingly because that old slsa-verifier can't validate current releases'
# attestation format. Downloading the release tarball plus its published
# aqua_<version>_checksums.txt and verifying with plain sha256sum sidesteps
# that broken code path while still checking integrity.
ARG AQUA_VERSION=v2.61.0
RUN set -eu; \
      version_num="${AQUA_VERSION#v}"; \
      mkdir -p /tmp/aqua-dl /root/.local/share/aquaproj-aqua/bin; \
      cd /tmp/aqua-dl; \
      curl -fsSL -O "https://github.com/aquaproj/aqua/releases/download/${AQUA_VERSION}/aqua_linux_arm64.tar.gz"; \
      curl -fsSL -O "https://github.com/aquaproj/aqua/releases/download/${AQUA_VERSION}/aqua_${version_num}_checksums.txt"; \
      grep 'aqua_linux_arm64\.tar\.gz$' "aqua_${version_num}_checksums.txt" | sha256sum -c -; \
      tar xzf aqua_linux_arm64.tar.gz -C /root/.local/share/aquaproj-aqua/bin aqua; \
      chmod +x /root/.local/share/aquaproj-aqua/bin/aqua; \
      cd / && rm -rf /tmp/aqua-dl

# mise: https://mise.jdx.dev/getting-started.html
RUN curl -sSfL https://mise.run | sh

# rclone: https://rclone.org/downloads/
#
# Unlike aqua/mise, this is not deferred to `bivouac run` -- rclone backs
# the `bivouac cp` command (launched inside the MicroVM on demand as
# `rclone serve webdav`), so it must be present in the image itself and
# must not depend on any aqua.yaml/mise config being pushed or installed
# first. Installed the same way as aqua above: a direct checksum-verified
# download of the official release zip, verified against rclone's
# published SHA256SUMS, rather than the `curl | sh` installer script.
ARG RCLONE_VERSION=v1.74.4
RUN set -eu; \
      mkdir -p /tmp/rclone-dl /opt/rclone; \
      cd /tmp/rclone-dl; \
      curl -fsSL -O "https://downloads.rclone.org/${RCLONE_VERSION}/rclone-${RCLONE_VERSION}-linux-arm64.zip"; \
      echo "97685285c9ad6a0cf17d5844115d2a67245af6444db672187074bd9c358de419  rclone-${RCLONE_VERSION}-linux-arm64.zip" | sha256sum -c -; \
      unzip -q "rclone-${RCLONE_VERSION}-linux-arm64.zip"; \
      install -m 0755 "rclone-${RCLONE_VERSION}-linux-arm64/rclone" /opt/rclone/rclone; \
      cd / && rm -rf /tmp/rclone-dl

# Symlinked into /usr/local/bin (already on every shell's default PATH on
# this image -- confirmed via `echo $PATH` on the base image) rather than
# relying on this Dockerfile's ENV PATH being honored. The SHELL_INGRESS
# session appears to spawn its shell independently of the container's own
# process environment, so an image-level ENV PATH entry is not enough to
# make aqua/mise/rclone available there.
RUN ln -sf /root/.local/share/aquaproj-aqua/bin/aqua /usr/local/bin/aqua \
    && ln -sf /root/.local/bin/mise /usr/local/bin/mise \
    && ln -sf /opt/rclone/rclone /usr/local/bin/rclone

CMD ["sleep", "infinity"]
