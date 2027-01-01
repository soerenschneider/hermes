# Keep in sync with the toolchain in go.mod, otherwise the build downloads that toolchain.
# cgo needs a C compiler for the target, so the build stage runs on the target platform.
FROM golang:1.27.5 AS build

ARG VERSION=dev
ARG COMMIT_HASH=unknown

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# Same flags as the release binaries built with the Makefile.
RUN make compile VERSION="${VERSION}" COMMIT_HASH="${COMMIT_HASH}" OUTPUT=/hermes


FROM alpine:3.22.0

LABEL maintainer="soerenschneider"
COPY --from=build /hermes /hermes

USER 65534:65534

ENTRYPOINT ["/hermes"]
