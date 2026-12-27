# Getting started

## Install

```sh
go get github.com/ayushanand18/crazyhttp
```

The module requires Go 1.23 or newer. Copy any folder under `examples/` as a starting point — each example is a self-contained `main` package with its own `configs/config.yaml`.

## Project layout

```text
go-project/
├── configs/
│   └── config.yaml   # required: ports, TLS, protocol toggles
├── go.mod
└── main.go
```

The library reads `configs/config.yaml` relative to the working directory. Only `main.go`, `go.mod` and the config file are needed for a plain HTTP/1.1 server; certificates are only needed when TLS or HTTP/3 is enabled.

## Configure

Each shipped example uses the same shape:

```yaml
service:
  http:
    h3:
      enabled: true
      address:
        ip: ""
        port: 4441
    h1:
      enabled: true
      address:
        ip: ""
        port: 4441
    h1_ssl:
      enabled: true
      address:
        ip: ""
        port: 4440
  tls:
    generate_if_missing: false
    certificate:
      raw: ""
      path: configs/cert.pem
    key:
      raw: ""
      path: configs/key.pem
```

Set `generate_if_missing: true` to let the library write a self-signed certificate on first run, or supply your own via `path` / `raw`. See [Configuration](configuration.md) for every key.

## Run

```sh
go run .
```

`NewHttpServer` builds the three listeners, `Initialize` prepares TLS, route calls such as `server.GET("/test").Serve(...)` register handlers, and `ListenAndServe` starts every enabled protocol and blocks on the first server error.

!!! note
    Binding ports below 1024 (for example `443`) needs elevated privileges. The examples use unprivileged ports such as `4441` instead.

## Verify

```sh
curl http://localhost:4441/test
```

For HTTPS with a self-signed certificate, pass the CA file as described in
`notes/HOW-TO-RUN.md` in the repository.
