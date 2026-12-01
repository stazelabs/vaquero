# The image built by .github/workflows/release.yml for fly.io and other
# container hosts (VAQ-296, docs/superpowers/specs/2026-12-01-fly-hosting-design.md).
# It holds only the release binary: the workflow unpacks each platform's
# release archive into $TARGETPLATFORM/ (linux/amd64, linux/arm64) beside this
# file, so the image carries the very bytes of the archive, CGO off.
#
# The base is pinned by digest (the index of gcr.io/distroless/static-debian12,
# tag nonroot, which holds both platforms); bump it by hand and say why.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG TARGETPLATFORM
COPY --chmod=0755 ${TARGETPLATFORM}/vaquero /vaquero
USER nonroot:nonroot
ENTRYPOINT ["/vaquero"]
CMD ["serve"]
