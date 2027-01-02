<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- SPDX-FileCopyrightText: 2027 Aryan Ameri <github@aryan.ameri.coffee> -->

# The reverse proxy

This page is for an operator. Pisati serves plain HTTP on port 8080 and
does not do TLS itself. A reverse proxy in front of it takes the
visitors' `https` connections and sends their requests on to Pisati.
This page says what Pisati needs from that proxy.

The [Docker example](install-docker.md) has Caddy as its proxy, already
set up as this page describes.

## The site's address

`server.base_url` is the address visitors use, such as
`https://blog.example.org`. Pisati makes every link from it, and knows
from it that the site is served over `https`.

Pisati does not read the `X-Forwarded-Proto` or `X-Forwarded-Host`
headers. What the proxy says about the scheme and the host changes
nothing.

## Trusted proxies

Behind a proxy, every connection Pisati gets comes from the proxy's
address. Pisati limits how many requests one visitor can send. To do
that, it needs each visitor's own address, which the proxy passes on in
the `X-Forwarded-For` header.

Pisati believes that header only when the connection comes from an
address that `server.trusted_proxies` names. The setting takes IP
addresses and ranges, not host names:

```text
PISATI_SERVER_TRUSTED_PROXIES=172.30.77.2
```

**If you do not set it**, Pisati sees the proxy's address as the address
of every visitor. All visitors then share the limit that is meant for
one: when they send more requests together than one visitor may, Pisati
answers all of them with status 429, "Too Many Requests". Pisati warns
about this at each start, with the log line `no trusted proxy is set`.

**Which address to give.** Give the address that the proxy's connections
to Pisati come from, as Pisati sees it:

- In the Docker example, that is Caddy's fixed address on the network of
  the two containers, `172.30.77.2`. The example already sets it.
- With the Podman example, the proxy runs outside the container, and the
  address Pisati sees depends on how Podman's network is set up. It is
  often not `127.0.0.1`.

**Pisati does not show you this address.** Its log holds no addresses,
on purpose, so you cannot read the right value from it, and nothing
tells you that a value you set is wrong. The warning at start only
tells you that the setting is empty. Find the address from your
container engine's network settings.

**What the proxy must do.** The proxy must write the address it heard
from into `X-Forwarded-For`, and must not pass on a value that a visitor
sent. Caddy's `reverse_proxy` does both by default. Pisati reads the
header from the right: it takes the last address that is not a trusted
proxy. So with two proxies in a row, name both in
`server.trusted_proxies`.

From a trusted proxy, Pisati also reads the trace headers `traceparent`
and `tracestate`: see [Logs and metrics](logs-and-metrics.md#traces).

## Compression

Pisati does not compress what it sends. Turn compression on in the
proxy. In Caddy, that is one line, which the example has:

```text
encode zstd gzip
```

## HSTS

Over `https`, Pisati sends the `Strict-Transport-Security` header, which
tells browsers to use only `https` for the site, for two years.
`server.hsts` says how far it reaches:

| Value | The header covers |
|---|---|
| `include-subdomains` | The site's host and every name under it. This is the default. |
| `host-only` | The site's host alone. Use it if a name under the site's host serves plain `http`. |
| `preload` | As `include-subdomains`, with the word `preload` added, which the browsers' preload list asks for before it takes a site. |

## The ports

- **8080** is the site. Send the proxy's requests here.
- **8081** serves `/healthz`, `/metrics` and, when `telemetry.pprof` is
  on, the profiler. It has no sign-in, and by default nothing outside the
  container can reach it. Never publish it, and never send the proxy's
  requests to it.

## Unknown paths

Port 8080 answers a path the site has no page for with the site's own
HTML "not found" page, with status 404. That also holds for `/healthz`
and `/metrics`, which only port 8081 serves.

Under `/api/v1`, a path that the API does not have is answered with
status 404 and a JSON body of the type `application/problem+json`. That
holds while the setting `api` is on, as it is on a new site. While it is
off, every path under `/api/v1` gets the HTML "not found" page.

## Time limits

Pisati's own limits are these. Limits in the proxy that are shorter cut
requests off earlier.

| Limit | Time |
|---|---|
| To read a request's headers | 10 seconds |
| To read a whole request | 30 seconds |
| To write a response | 60 seconds |
| An idle connection | 120 seconds |

The download of an export may take up to 30 minutes: see
[Logs and metrics](logs-and-metrics.md#exports-stop-after-30-minutes).
