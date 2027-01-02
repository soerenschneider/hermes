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


## Relaying mail from hosts via SMTP
Hosts can send notifications using the standard `sendmail` interface without storing any
mail account credentials. Hosts authenticate to hermes using x509 client certificates
(mutual TLS), hermes holds the credentials for the upstream notification services.

The local part of each recipient selects the notification service, e.g. mail to
`email@hermes.lan` is routed to the service with `uri: email`. As only configured services
can be addressed, hermes can not be abused as an open relay. The subject of each
notification is prefixed with the verified identity of the client certificate, e.g.
`[vm01.lan] Cron <root@vm01> backup`.

```yaml
events_impl: [smtp]
smtp:
  address: 0.0.0.0:587
  domain: hermes.lan
  tls_cert_file: /etc/hermes/tls.crt
  tls_key_file: /etc/hermes/tls.key
  # CA that issued the client certificates
  tls_client_ca_file: /etc/hermes/client-ca.crt
  # optional: expect TLS right away (port 465) instead of STARTTLS
  implicit_tls: false
  # optional: restrict clients by certificate common name / DNS SAN (path.Match syntax)
  allowed_clients:
    - "*.lan"
```

Certificates are re-read from disk when they change, so short-lived certificates can be
rotated without restarting hermes. Clients need to present a client certificate issued by
`tls_client_ca_file`; connections without TLS or without a valid certificate are rejected.

On the hosts, any sendmail-compatible client that supports TLS client certificates can be
used, e.g. [nullmailer](https://github.com/bruceg/nullmailer) (queues and retries while
hermes is unreachable, only its queue runner needs access to the private key) or
[msmtp](https://marlam.de/msmtp/) (`tls_cert_file` / `tls_key_file`).

## Alerts from Alertmanager and Grafana
The http event source accepts Alertmanager webhooks at `/webhooks/alertmanager/<service>`,
several services separated by commas. Grafana's webhook contact point sends the same
payload, so it works with the same URL. Every request becomes one notification, with a
subject like `[FIRING:2] HighLatency api` and one paragraph per alert (summary,
description, labels, link). While hermes shuts down it answers `503`, so the sender retries.

```yaml
# alertmanager.yml
receivers:
  - name: hermes
    webhook_configs:
      - url: http://hermes:8080/webhooks/alertmanager/telegram,email
        max_alerts: 10
```

## Sending to any HTTP endpoint
The `webhook` provider sends notifications to any HTTP endpoint, which covers services
without a dedicated provider, such as ntfy, Slack, Discord or Matrix bridges. The body is a
[text/template](https://pkg.go.dev/text/template) with `.Subject` and `.Message`; `json`
renders a value as a quoted, escaped JSON string. Any 2xx status counts as delivered.

```yaml
webhook:
  - uri: ntfy
    url: https://ntfy.sh
    bearer_token_file: /etc/hermes/ntfy-token   # optional, or bearer_token
    body_template: '{"topic": "alerts", "title": {{ json .Subject }}, "message": {{ json .Message }}}'

  - uri: slack
    url: https://hooks.slack.com/services/T000/B000/XXXX
    body_template: '{"text": {{ json (printf "*%s*\n%s" .Subject .Message) }}}'

  - uri: custom
    url: https://example.com/hook
    method: PUT               # POST (default), PUT or PATCH
    headers:
      X-Source: hermes        # Content-Type defaults to application/json
    # without body_template: {"subject": "...", "message": "..."}
```

## Deduplication
A notification identical to one accepted within the last 5 minutes (same service, subject
and message) is dropped, e.g. a cron job that fails every minute notifies once every 5
minutes. The window starts at the first occurrence, duplicates do not extend it. Retries
from the queue are never dropped. Dropped notifications are counted in
`hermes_notification_deduplicated_total`; the state is kept in memory.

```yaml
dedup_window: 5m   # default, 0s disables deduplication
```

## Observability
Head over to the [metrics](docs/metrics.md) to see more details.

## Changelog
The changelog can be found [here](CHANGELOG.md)
