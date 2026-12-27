![crazyhttp](/assets/logo-startup.png)

# crazyhttp

[![Go Tests](https://github.com/ayushanand18/crazyhttp/actions/workflows/test-examples.yml/badge.svg)](https://github.com/ayushanand18/crazyhttp/actions/workflows/test-examples.yml)

A modern HTTP server library written in pure Go for faster prototyping.

> [!NOTE]
> Faster alternative to FastAPI, natively written in Golang.

## Why use it?
1. Fast prototyping, get started in less than 10 lines of code <- support H/1.1,2,3 without extra LOC.
```go
package main

import (
	"context"
	"log"

	crazyserver "github.com/ayushanand18/crazyhttp/pkg/server"
)

func main() {
	ctx := context.Background()

	server := crazyserver.NewHttpServer(ctx)
	if err := server.Initialize(ctx); err != nil {
		log.Fatalf("Server failed to Initialize: %v", err)
	}

	server.GET("/test").Serve(func(ctx context.Context, request interface{}) (response interface{}, err error) {
			return "Hello World from GET.", nil
		})

	if err := server.ListenAndServe(ctx); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}
```
   The server reads `configs/config.yaml` from the working directory, and no listener starts without it. A minimal one for local use:
```yaml
service:
  http:
    h1:
      enabled: true
      address:
        ip: "127.0.0.1"
        port: 8080
```
   See [Configuration](/docs/configuration.md) for HTTPS, HTTP/3 and the other keys.
2. Built-in MCP server: expose tools, resources and prompts to AI clients from the same process ([guide](/docs/routing-and-handlers.md#mcp-server)).
3. Focus on server performance, benchmark results [here](#benchmark-results)

## Support
1. Supports HTTP v1.1, v2, v3 (+TLS).
2. Supports HTTPS (self-signed/CA issued TLS Certificates) (guide to trust it locally on machine too).
3. Supports streaming HTTP responses (LLM/media use-cases).

## Table of Contents
+ [How to run](/notes/HOW-TO-RUN.md)
+ [See dev pipeline and next feature releases](/notes/TODO.md)
+ [Installation](#installation)
+ [Examples](/examples/)
+ [Performance and Benchmark results](/Performance.md)
+ [Acknowledgement](#acknowledgements)
+ [Documentation](https://ayushanand18.github.io/crazyhttp/) (source in [/docs/](/docs/))

## Installation
> Import the Go package in your service using
```sh
go mod add github.com/ayushanand18/crazyhttp
```

### Benchmark Results
> [!Note]
> More information [here](/notes/PERFORMANCE.md)

Parameter        | crazyhttp::h1   | FastAPI (H/1.1)| crazyhttp::h3  | crazyhttp::h3 [latest]
-----------------|-----------------|----------------|-----------------|---------------------------
Startup Time     | 5 ms            | 681 ms         | 14 ms           | 4.4499 ms
RTT (p50)        |                 |                |                 | 1.751 ms
RTT (p90)        | 6.88 ms         | 7.68 ms        | 4.49 ms         | 3.765 ms
RTT (p95)        | 8.97 ms         | 9.34 ms        | 7.74 ms         | 4.796 ms
RTT (p99)        |                 |                |                 | 7.678 ms

> Tested by using `time` on Linux. These times are an average of 3 consecutive runs so as to
> offset system load irregularities however these figure might (and probably shall) differ on
> each and every run.

- Startup Time: 153x faster than FastAPI.
- 50.97% faster than FastAPI (p90).
- 48.65% faster than FastAPI (p95).

## Examples
This repository includes examples for building a simple server over [HTTP/3](./examples/naive/main.go).

## Acknowledgements
Other performant libraries form the backbone of this repository, and made it possible to build. We 
utilise the following open source libraries for developing `ashttp3lib`
- [cloudflare/quiche](https://github.com/cloudflare/quiche/) - older versions (in C++), not currently used
- [google/boringssl](https://github.com/google/boringssl/) - older versions (in C++), not currently used
- [quic-go](https://github.com/quic-go).

Thanks!
