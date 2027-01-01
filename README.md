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
````shell
$ docker pull ghcr.io/soerenschneider/hermes:main
````

### Binaries
Head over to the [prebuilt binaries](https://github.com/soerenschneider/hermes/releases) and download the correct binary for your system.

### From Source
As a prerequisite, you need to have [Golang SDK](https://go.dev/dl/) installed. After that, you can install hermes from source by invoking:
```text
$ go install github.com/soerenschneider/hermes@latest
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

## Observability
Head over to the [metrics](docs/metrics.md) to see more details.

## Changelog
The changelog can be found [here](CHANGELOG.md)
