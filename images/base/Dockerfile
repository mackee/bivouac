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

# Symlinked into /usr/local/bin (already on every shell's default PATH on
# this image -- confirmed via `echo $PATH` on the base image) rather than
# relying on this Dockerfile's ENV PATH being honored. The SHELL_INGRESS
# session appears to spawn its shell independently of the container's own
# process environment, so an image-level ENV PATH entry is not enough to
# make aqua/mise available there.
RUN ln -sf /root/.local/share/aquaproj-aqua/bin/aqua /usr/local/bin/aqua \
    && ln -sf /root/.local/bin/mise /usr/local/bin/mise

CMD ["sleep", "infinity"]
