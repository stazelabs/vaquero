# The image built by .github/workflows/release.yml for fly.io and other
# container hosts (VAQ-296, docs/superpowers/specs/2026-12-01-fly-hosting-design.md).
# It holds only the release binary: the workflow unpacks each platform's
# release archive into $TARGETPLATFORM/ (linux/amd64, linux/arm64) beside this
# file, so the image carries the very bytes of the archive, CGO off.
#
# The base is pinned by digest (the index of gcr.io/distroless/static-debian12,
# tag latest, which holds both platforms); bump it by hand and say why.
FROM gcr.io/distroless/static-debian12@sha256:d75cdd72874d4790092fcb1b058493ecf6bb5bf2b2b897045b00ff01d91843f2
ARG TARGETPLATFORM
COPY --chmod=0755 ${TARGETPLATFORM}/vaquero /vaquero
# Root, on purpose: a fly volume mounts root-owned, so a non-root user could
# not write /data, and the machine is its own VM with nothing else in it.
USER 0
ENTRYPOINT ["/vaquero"]
CMD ["serve"]
