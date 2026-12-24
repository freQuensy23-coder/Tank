# Docker builds

CI (`.github/workflows/ci.yml`, job `image`) builds every production image on each push to `main` and pushes it to GHCR as `ghcr.io/frequensy23-coder/tank/<image>:<commit sha>`, in parallel with the tests. The `publish` job adds the `main` tag once all tests and builds passed; the Deploy workflow accepts only a commit whose CI run succeeded. The deploy host only pulls them ([OPERATIONS.md](OPERATIONS.md#deployment)); it never builds.

| Image | Context | Dockerfile |
|---|---|---|
| `tank` | `.` | `Dockerfile` |
| `tank-capture` | `.` | `capture/Dockerfile` |
| `tank-sandbox` | `.` | `deploy/sandbox.Dockerfile` |
| `tank-postgres` | `deploy/postgres` | `deploy/postgres/Dockerfile` |
| `tank-clickhouse` | `deploy/clickhouse` | `deploy/clickhouse/Dockerfile` |

Each image gets the label `org.tank.content`: a hash of the git blob IDs of the paths listed for it in the matrix. For PostgreSQL and ClickHouse a matching label allows Deploy to reuse the running image while Compose reconciles the selected configuration. Add a path to the list when an image starts using it. `GIT_SHA` is the full commit SHA; Tank and capture record it as the version of what they write.

A local build needs only Docker with buildx, for example:

```sh
docker buildx build --load -f Dockerfile -t tank:local .
docker buildx build --load -f capture/Dockerfile -t tank-capture:local .
```

## Tank and capture

The main image is a static Go binary on Debian slim, with the configuration and `rsvg-convert`,
which draws the preview of a token sheet. It contains no Python and no browser. A change of the
configuration does not compile the program again.

Both Go builds keep module downloads and compilation in separate cache mounts.
A source or revision change reuses downloaded modules and unchanged compiled
packages. Go compiles for the requested target architecture on the builder's
native architecture.

## Session container

`deploy/sandbox.Dockerfile` is the image of the session containers ([SANDBOX.md](SANDBOX.md)): Python 3.13 with the analysis libraries, Node.js, `psql`, Playwright 1.64.0 and its Chromium. Compose does not start it as a service; the profile `sandbox` exists so that Deploy pulls it before Tank starts. The browser is installed before the analysis libraries, so a change of these keeps the browser layer. A change of the worker repeats only the copy and the font cache. The ignore file of the image limits its context to the files of the browser worker.

CI keeps this image in GHCR as `tank-sandbox:source-<hash>`, where the hash is the one of `org.tank.content`. Its digest stays the same until its source changes: another digest would add about 4 GB on the production host and replace the container of every open session.

- The tag exists: CI tests that image and gives it the tag of the commit. Nothing is built.
- The tag is missing on `main`: CI builds and tests the image, and tags it unless a parallel build was first; then the commit gets the image of that build. A registry error other than "not found" fails the job.
- The tag is missing in a pull request: CI builds and tests the image and pushes nothing.

New Debian or Python packages reach the session containers only through a change of the source. Do not delete the `source-*` tags.

## Cache and verification

Repeat the same command to check warm builds; `--progress=plain` shows `CACHED`
steps. Avoid `--no-cache` and `--pull` in an ordinary warm-build comparison.
Use them deliberately when refreshing base images or checking a clean rebuild.
Cache mounts and image-layer cache are distinct: an external layer-cache export
does not automatically export package-cache mount contents. Normal local builds
reuse both through the persistent builder.

Use `docker buildx du` to inspect builder cache usage. Avoid global prune commands
on a shared machine; they discard other work and make later builds cold.
The main and sandbox context allowlists reduce available inputs; actual BuildKit
transfer bytes must be measured because it already transfers files lazily.
