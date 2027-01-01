# hermes
[![Go Report Card](https://goreportcard.com/badge/github.com/soerenschneider/hermes)](https://goreportcard.com/report/github.com/soerenschneider/hermes)
![test-workflow](https://github.com/soerenschneider/hermes/actions/workflows/test.yaml/badge.svg)
![release-workflow](https://github.com/soerenschneider/hermes/actions/workflows/release-container.yaml/badge.svg)
![golangci-lint-workflow](https://github.com/soerenschneider/hermes/actions/workflows/golangci-lint.yaml/badge.svg)

Accepts notifications via multiple adapters and routes notifications to upstream services

## Features

📣 Accepts notifications via event sources and routes them to various notification systems<br/>
🏰 Built-in resiliency for different failure scenarios<br/>
🔭 Observability through Prometheus metrics

## Why would I need it?

📌 You have some appliances that are only able to send notifications via SMTP<br/>

## Installation

### Docker / Podman
```shell
$ docker pull ghcr.io/soerenschneider/hermes:latest
```
Images are built for `linux/amd64` and `linux/arm64`. `latest` follows `main`, releases are tagged with their version.

### Binaries
Head over to the [prebuilt binaries](https://github.com/soerenschneider/hermes/releases) and download the correct binary
for your system. The binaries are statically linked and run on any Linux distribution (`amd64` and `aarch64`).

#### Verifying a release
Every release ships `checksum.sha256`, signed keyless with [cosign](https://github.com/sigstore/cosign) by the
release workflow:

```shell
cosign verify-blob checksum.sha256 \
  --bundle checksum.sha256.sigstore.json \
  --certificate-identity "https://github.com/soerenschneider/hermes/.github/workflows/release-please.yml@refs/heads/main" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com"
sha256sum -c checksum.sha256 --ignore-missing
```

Releases may additionally carry `checksum.sha256.sig`, a [signify](https://man.openbsd.org/signify) signature of the
checksums, added after verifying the cosign signature.

Release container images are signed the same way and have an SBOM and build provenance attached:

```shell
cosign verify ghcr.io/soerenschneider/hermes:<version> \
  --certificate-identity "https://github.com/soerenschneider/hermes/.github/workflows/release-please.yml@refs/heads/main" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com"
```

### From Source
hermes uses SQLite via cgo, so a C compiler is required. Build a binary for your system with:
```shell
$ git clone https://github.com/soerenschneider/hermes && cd hermes
$ make build
```

## Configuration
Head over to the [configuration section](docs/configuration.md) to see more details.


## Observability
Head over to the [metrics](docs/metrics.md) to see more details.

## Changelog
The changelog can be found [here](CHANGELOG.md)
