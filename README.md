# debuginfod

[![CI](https://github.com/mkacmar/debuginfod/actions/workflows/ci.yml/badge.svg)](https://github.com/mkacmar/debuginfod/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/go.kacmar.sk/debuginfod.svg)](https://pkg.go.dev/go.kacmar.sk/debuginfod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

> **Note**: This is a v0 release, API may change.

A Go client library for [debuginfod](https://sourceware.org/elfutils/Debuginfod.html) servers.

Queries every configured server in parallel and returns the first successful response. An optional companion package provides on-disk caching.

## Installation

```sh
go get go.kacmar.sk/debuginfod
```

## Usage

```go
import (
    "go.kacmar.sk/debuginfod"
    "go.kacmar.sk/debuginfod/key"
)

var logger *slog.Logger

client, err := debuginfod.NewClient(debuginfod.Options{
    ServerURLs: []string{"https://debuginfod.elfutils.org"},
    Logger:     logger,
})
if err != nil {
    return err
}

resp, err := client.Fetch(ctx, key.DebugInfo(buildID))
if err != nil {
    return err
}
defer resp.Close()
```

### Error handling

If any configured server has the artifact, it is returned immediately. Otherwise the error says why none did:

- `ErrNotFound`: all configured servers reported the artifact missing (404 or 410).
- `ErrInconclusive`: at least one configured server could not answer, for example because of a network error, a 5xx or a 401, so the artifact may exist. Don't treat it as missing. The error message lists each server's result.

### Retries

Retries are off by default.

```go
backoff, err := debuginfod.ExponentialBackoff(time.Second, 30*time.Second)
if err != nil {
    return err
}

client, err := debuginfod.NewClient(debuginfod.Options{
    ServerURLs: []string{"https://debuginfod.elfutils.org"},
    HTTP: debuginfod.HTTPOptions{
        MaxRetries: 3,
        Backoff:    backoff,
    },
})
```

### Timeouts

There are no timeouts beyond the default transport's dial and TLS handshake limits. Set a deadline on the context:

```go
ctx, cancel := context.WithTimeout(ctx, time.Minute)
defer cancel()

resp, err := client.Fetch(ctx, key.DebugInfo(buildID))
```

A miss waits for every server, so it takes as long as the slowest one, including its retries. The deadline also cuts off the body stream, so size it for the largest artifact. For per-attempt limits, pass your own `http.Client` via `HTTPOptions.Client`.

### Authentication

For private servers, pass an `http.Client` whose transport adds the credentials. For shared or public servers, set `UserAgent` to identify your tool to the operators.

```go
var authTransport http.RoundTripper

client, err := debuginfod.NewClient(debuginfod.Options{
    ServerURLs: []string{"https://debuginfod.example.com"},
    HTTP: debuginfod.HTTPOptions{
        Client:    &http.Client{Transport: authTransport},
        UserAgent: "my-tool/1.0",
    },
})
```

### Caching

The `cache` subpackage provides an optional on-disk cache.

```go
import (
    "go.kacmar.sk/debuginfod/cache"
    "go.kacmar.sk/debuginfod/key"
)

userCacheDir, err := os.UserCacheDir()
if err != nil {
    return err
}

disk, err := cache.NewDiskCache(cache.DiskCacheOptions{
    Client: client,
    Dir:    filepath.Join(userCacheDir, "debuginfod"),
})
if err != nil {
    return err
}
defer disk.Close()

entry, err := disk.Get(ctx, key.DebugInfo(buildID))
if err != nil {
    return err
}
defer entry.Close()
```

### Section requests

A `key.Section` fetch calls the server's `/section` endpoint, which not every server implements. There is no fallback to a full debuginfo download, so extract the section with `debug/elf` yourself if the server lacks it.

## License

MIT License - see [LICENSE](LICENSE) for details.
