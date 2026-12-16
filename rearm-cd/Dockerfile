FROM --platform=$BUILDPLATFORM golang:1.26.11-alpine3.24@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build-stage
WORKDIR /build
RUN apk add --update --no-cache cosign unzip 
ENV CGO_ENABLED=0
COPY . .
ARG TARGETOS
ARG TARGETARCH
RUN go test ./...
RUN go test -count=1 -tags trustgate -run TestTrustGate ./ci/trust-gate/
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build
ADD https://github.com/bitnami-labs/sealed-secrets/releases/download/v0.41.2/kubeseal-0.41.2-linux-${TARGETARCH}.tar.gz ./kubeseal-0.41.2-linux-${TARGETARCH}.tar.gz
ADD https://github.com/bitnami-labs/sealed-secrets/releases/download/v0.41.2/kubeseal-0.41.2-linux-${TARGETARCH}.tar.gz.sig ./kubeseal-0.41.2-linux-${TARGETARCH}.tar.gz.sig
ADD https://github.com/bitnami-labs/sealed-secrets/releases/download/v0.41.2/cosign.pub ./cosign.pub
ADD https://get.helm.sh/helm-v4.3.2-linux-${TARGETARCH}.tar.gz ./helm-v4.3.2-linux-${TARGETARCH}.tar.gz
ADD https://dl.k8s.io/v1.36.6/bin/linux/${TARGETARCH}/kubectl ./kubectl
# rearm-cli >= 26.07.3 is REQUIRED: cli/deployfailure.go shells out to
# `rearm devops instevent`, which does not exist in earlier releases. On an
# older binary the reporting call just fails and is warn-logged, so deployment
# failures silently stop reaching the Instance view -- bump this pin (and both
# tools.<arch>.sha256 files) whenever a new agent-facing verb is relied upon.
# rearm-cli >= 26.12.4 is REQUIRED for strict image mode: the Helm plug-in
# helm-plugins/rearm-checkimages runs `rearm devops checkimages`; the stage
# strict-gate below runs it.
ADD https://d7ge14utcyki8.cloudfront.net/rearm-download/26.12.4/rearm-26.12.4-linux-${TARGETARCH}.zip ./rearm-26.12.4-linux-${TARGETARCH}.zip
RUN sha256sum -c tools.${TARGETARCH}.sha256
RUN cosign verify-blob --key cosign.pub --signature kubeseal-0.41.2-linux-${TARGETARCH}.tar.gz.sig kubeseal-0.41.2-linux-${TARGETARCH}.tar.gz
RUN tar -xzvf kubeseal-0.41.2-linux-${TARGETARCH}.tar.gz
RUN tar -xzvf helm-v4.3.2-linux-${TARGETARCH}.tar.gz
RUN unzip rearm-26.12.4-linux-${TARGETARCH}.zip
RUN apk add --no-cache openssl && sh ci/trust-gate/selftest.sh
RUN for b in rearm kubectl kubeseal linux-${TARGETARCH}/helm; do go version -m "$b" | head -n 1; done

FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf AS runtime-base
# Upgrade every package: alpine:3.24.4 still ships zlib 1.3.2-r1 (CVE-2026-4738) and libssl3/libcrypto3
# 3.5.9-r0; the build fails unless each reached its fixed release, and unless ca-certificates-bundle is
# the eMudhra-fixed 20261020-r0 or later (a missing package or an incomparable version fails too).
RUN apk upgrade --no-cache && apk add --no-cache openssl && \
    for p in zlib:1.4-r0 libssl3:3.5.9-r1 libcrypto3:3.5.9-r1 ca-certificates-bundle:20261020-r0; do \
        v=$(apk info -e -v "${p%%:*}" | sed "s/^${p%%:*}-//") && \
        apk version -t "$v" "${p#*:}" | grep -qx '[=>]' || { echo "${p%%:*} '$v' is older than ${p#*:}" >&2; exit 1; }; \
    done

# Flattened onto scratch: the image SBOM (cdxgen on the `docker save` tarball, in rearm-docker-action) reads
# every layer, so the base layer's superseded packages would otherwise still be reported after the upgrade
# above. The copy drops Alpine's image config (PATH and CMD ["/bin/sh"]): PATH is restored here, the
# ENTRYPOINT below replaces CMD.
FROM scratch AS release-stage
COPY --from=runtime-base / /
ENV PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
ARG TARGETARCH
ARG CI_ENV=noci
ARG GIT_COMMIT=git_commit_undefined
ARG GIT_BRANCH=git_branch_undefined
ARG VERSION=not_versioned
ENV ARGO_HELM_VERSION=5.51.6
RUN mkdir /app && adduser -u 1000 -D apprunner && chown apprunner:apprunner -R /app
USER apprunner
RUN mkdir -p /app/workspace && mkdir /app/tools
USER root
COPY --from=build-stage --chown=apprunner:apprunner /build/rearm-cd /app/rearm-cd
COPY --from=build-stage --chown=apprunner:apprunner /build/kubeseal /app/tools/kubeseal
COPY --from=build-stage --chown=apprunner:apprunner /build/kubectl /app/tools/kubectl
COPY --from=build-stage --chown=apprunner:apprunner /build/rearm /app/tools/rearm
COPY --from=build-stage --chown=apprunner:apprunner /build/linux-${TARGETARCH}/helm /app/tools/helm
COPY --chown=apprunner:apprunner entrypoint.sh /entrypoint.sh
# The one Helm plug-in directory: the post-renderer rearm-checkimages of strict
# image mode. It is in the image, not on the workspace volume.
COPY helm-plugins/ /app/helm-plugins/
ENV HELM_PLUGINS=/app/helm-plugins

RUN chmod 0550 /entrypoint.sh && chmod 0550 /app/tools/kubectl
USER apprunner
RUN echo "version=$VERSION" > /app/version && echo "commit=$GIT_COMMIT" >> /app/version && echo "branch=$GIT_BRANCH" >> /app/version

LABEL org.opencontainers.image.revision=$GIT_COMMIT
LABEL git_branch=$GIT_BRANCH
LABEL ci_environment=$CI_ENV
LABEL org.opencontainers.image.version=$VERSION

ENTRYPOINT ["/entrypoint.sh"]

# Trust-store gate: the bundle this image ships must refuse the compromised
# eMudhra chains (ci/trust-gate/). The release stage copies the marker, which is
# what makes BuildKit build this stage. The Go probe ran in build-stage.
FROM release-stage AS trust-gate
USER root
RUN apk add --no-cache curl openssl
COPY ci/trust-gate/ /gate/
RUN sh /gate/trust-gate.sh && echo "trust-gate ok $(date -u +%FT%TZ)" > /gate/ok

# Strict image gate: the shipped Helm, plug-in and ReARM CLI judge a fixture
# chart through helm template, without a cluster and without a hub
# (ci/strict-gate/). Run as the agent's user; the release stage copies the
# marker, so the image is not built without it.
FROM release-stage AS strict-gate
USER root
COPY ci/strict-gate/ /gate/
RUN mkdir /gate-out && chown apprunner:apprunner /gate-out
USER apprunner
RUN sh /gate/strict-gate.sh && echo "strict-gate ok $(date -u +%FT%TZ)" > /gate-out/ok

FROM release-stage AS release
COPY --from=trust-gate /gate/ok /trust-gate-ok
COPY --from=strict-gate /gate-out/ok /strict-gate-ok
