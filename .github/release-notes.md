## This is a release candidate

- The image is `ghcr.io/pisati-platform/pisati:{{version}}`. The tag
  `rc` always names the newest candidate.
- The image is signed. The install pages say how to check its
  signature, its build record and its list of contents: see
  "Check the image" in
  [install with Podman](https://github.com/pisati-platform/pisati/blob/main/docs/operators/install-podman.md)
  or
  [install with Docker](https://github.com/pisati-platform/pisati/blob/main/docs/operators/install-docker.md).
- Your data may be lost between candidates and before version 1.0.0.
  A candidate does not upgrade a database that an older candidate
  made.
- `/api/v1` may still change before version 1.0.0.
- The tag `latest` does not exist yet. Where the guide's examples
  say `latest`, write `{{version}}` or `rc`.
