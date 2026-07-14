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

RUN dnf install -y \
      curl \
      unzip \
      tar \
      gzip \
      git \
      ca-certificates \
      which \
    && dnf clean all

# aqua: https://aquaproj.github.io/docs/tutorial/quick-start/
ARG AQUA_INSTALLER_VERSION=v3.0.1
RUN curl -sSfL -o /tmp/aqua-installer \
      "https://raw.githubusercontent.com/aquaproj/aqua-installer/${AQUA_INSTALLER_VERSION}/aqua-installer" \
    && chmod +x /tmp/aqua-installer \
    && /tmp/aqua-installer \
    && rm /tmp/aqua-installer

# mise: https://mise.jdx.dev/getting-started.html
RUN curl -sSfL https://mise.run | sh

ENV PATH="/root/.local/share/aquaproj-aqua/bin:/root/.local/bin:/root/.local/share/mise/shims:${PATH}"

CMD ["sleep", "infinity"]
