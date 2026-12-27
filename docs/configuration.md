# Configuration

All runtime configuration comes from `configs/config.yaml`, resolved relative to the working directory and read once. Values are fetched with dot-notation keys such as `service.http.h3.address.port`.

| Key | Meaning | Default when unset |
| --- | --- | --- |
| `service.http.h3.enabled` | Start the HTTP/3 (QUIC) listener | `false` |
| `service.http.h3.address.ip` / `.port` | HTTP/3 bind address | `""` / `443` |
| `service.http.h1.enabled` | Start the plain HTTP/1.1 listener (advertises `Alt-Svc`) | `false` |
| `service.http.h1.address.ip` / `.port` | HTTP/1.1 bind address | `""` / `443` |
| `service.http.h1_ssl.enabled` | Start the HTTPS listener | `false` |
| `service.http.h1_ssl.address.ip` / `.port` | HTTPS bind address | `""` / `443` |
| `service.tls.generate_if_missing` | Write a self-signed cert when none exists | `true` |
| `service.tls.certificate.path` / `.raw` | Server certificate (file path or inline PEM) | `cert.pem` / empty |
| `service.tls.key.path` / `.raw` | Private key (file path or inline PEM) | `key.pem` / empty |
| `service.mcp.address.ip` / `.port` | MCP listener address (reserved) | `""` / `4432` |
| `service.timeout.default_seconds` | Default handler timeout in seconds for all endpoints | `0` (disabled) |
| `service.timeout.endpoints.<path>` | Per-endpoint handler timeout in seconds, e.g. `endpoints: { /slow: 5 }`, wins over default | inherits default |

Timeouts apply to the handler only (not streaming or WebSocket endpoints) and return `504` when exceeded.

The three listeners can share one port in the examples because HTTP/3 runs over UDP/QUIC while the others run over TCP.

## Certificates

With `generate_if_missing: true` and no usable certificate, `Initialize` creates a one-year RSA self-signed certificate for `localhost`. For anything beyond local development, point `path` (or paste PEM into `raw`) at a CA-issued pair. Clients must trust a self-signed CA explicitly — the exact `curl` and Chrome flags are collected in `notes/HOW-TO-RUN.md`.
