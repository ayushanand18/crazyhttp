# Configuration

All runtime configuration comes from `configs/config.yaml`, resolved relative to the working directory and read once. Values are fetched with dot-notation keys such as `service.http.h3.address.port`.

| Key | Meaning | Default when unset |
| --- | --- | --- |
| `service.http.h3.enabled` | Start the HTTP/3 (QUIC) listener | `false` |
| `service.http.h3.address.ip` / `.port` | HTTP/3 bind address | `""` / `443` |
| `service.http.h1.enabled` | Start the plain HTTP/1.1 listener | `false` |
| `service.http.h1.address.ip` / `.port` | HTTP/1.1 bind address | `""` / `443` |
| `service.http.h1_ssl.enabled` | Start the HTTPS listener | `false` |
| `service.http.h1_ssl.address.ip` / `.port` | HTTPS bind address | `""` / `443` |
| `service.tls.generate_if_missing` | Write a self-signed cert when none exists | `true` |
| `service.tls.certificate.path` / `.raw` | Server certificate (file path or inline PEM) | `cert.pem` / empty |
| `service.tls.key.path` / `.raw` | Private key (file path or inline PEM) | `key.pem` / empty |
| `service.mcp.enabled` | Start the MCP listener (`POST /mcp`) | `false` |
| `service.mcp.address.ip` / `.port` | MCP bind address | `127.0.0.1` / `4432` |
| `service.admin.enabled` | Start the admin listener (`/metrics`, `/debug/pprof/*`, `/debug/loglevel`) | `false` |
| `service.admin.address.ip` / `.port` | Admin bind address | `127.0.0.1` / `9090` |
| `service.timeout.default_seconds` | Default handler timeout in seconds for all endpoints | `0` (disabled) |
| `service.timeout.endpoints.<path>` | Per-endpoint handler timeout in seconds, e.g. `endpoints: { /slow: 5 }`, wins over default | inherits default |
| `service.http.read_timeout_seconds` | Time allowed to read a whole request on the TCP listeners | `0` (disabled) |
| `service.http.write_timeout_seconds` | Time allowed to write a response on the TCP listeners | `0` (disabled) |

With no config file, or with no listener enabled, the server starts but serves nothing and logs a warning.

Handler timeouts apply to the handler only (not streaming, WebSocket or MCP endpoints). The `504` is sent at the deadline, even if the handler ignores its context and keeps running; its eventual result is discarded. To make that possible, the handler of a route with a timeout runs on its own goroutine; routes without a timeout run inline on the connection's goroutine as before.

The read and write timeouts cover the HTTP/1.1 and HTTPS listeners. Streaming responses are exempt from the write timeout, and HTTP/3 connections are bounded by QUIC's idle timeout instead.

When the HTTP/3 listener is enabled, every HTTP/1.1 and HTTPS response carries `Alt-Svc: h3=":<port>"` so clients can discover it. Browsers only act on it over HTTPS.

The three listeners can share one port in the examples because HTTP/3 runs over UDP/QUIC while the others run over TCP.

The admin and MCP listeners speak plain HTTP and bind to the loopback interface by default, because they expose more than the public API does. Put a proxy with TLS and authentication in front of them before binding either to another interface.

## Certificates

With `generate_if_missing: true` and no usable certificate, `Initialize` creates a one-year RSA self-signed certificate for `localhost`. For anything beyond local development, point `path` (or paste PEM into `raw`) at a CA-issued pair. Clients must trust a self-signed CA explicitly — the exact `curl` and Chrome flags are collected in `notes/HOW-TO-RUN.md`.
