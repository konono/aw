# Development

- Run tests: `go test ./...`
- After changing Dockerfiles or OS templates: `go test -v -tags integration -timeout 30m ./internal/image/ -run TestIntegration`
- Before pushing, always run `golangci-lint run ./...` — CI runs staticcheck (SA5011 etc.) and will fail on lint errors
- Common lint pitfall: `if x == nil { t.Fatal(...) }` then `x.Field` → staticcheck SA5011. Add `return` after `t.Fatal` in tests

# Testing Strategy

## 3 layers of tests

| Layer | Command | What it covers | What it doesn't |
|-------|---------|---------------|-----------------|
| Unit | `go test ./...` | Build arg routing, hash calculation, template rendering, profile merge/validate | Real image build, entrypoint behavior |
| Integration | `go test -tags integration` | Image build, tool --version via entrypoint, runtime install | Podman rootless, mounts, SSH, config.yml resolution |
| Manual (aw --) | `aw <profile> -- <cmd>` | Full pipeline: config → profile → build → mount → entrypoint → tool | — |

## When to run which tests

### Go code changes (toolinfo, profile, stage, containerenv, cmd, etc.)

Unit tests are sufficient:

```bash
go test ./...
```

### Kubernetes manifest changes (`internal/manifest/`)

Unit tests are sufficient (golden file comparison, no K8s cluster needed):

```bash
go test ./internal/manifest/...
```

For OpenShift validation (optional):

```bash
aw manifest <profile> --name test | oc apply --dry-run=client -f -
```

### Dockerfile template changes (`internal/image/embed/Dockerfile.tmpl`)

Unit tests + integration Smoke. The rendered Dockerfile of every OS and
variant is pinned in `internal/image/testdata/dockerfile/*.golden`; an
intended change shows up there (rewrite with `-update` and review the diff):

```bash
go test ./...
go test ./internal/image/ -run Golden -update   # only for intended output changes
go test -v -tags integration -timeout 10m ./internal/image/ -run TestIntegration_Smoke
```

If the change affects a specific OS, run that OS:

```bash
go test -v -tags integration -timeout 30m ./internal/image/ -run TestIntegration_ShellPerOS/ubi9
go test -v -tags integration -timeout 30m ./internal/image/ -run TestIntegration_ToolPerOS/ubi9
```

### Entrypoint changes (`internal/image/embed/entrypoint.sh`, `aw-init.sh`, `aw-deps.sh`)

Unit tests + integration E2E (entrypoint is exercised via `runContainerCommand`):

```bash
go test ./...
go test -v -tags integration -timeout 30m ./internal/image/ -run TestIntegration_E2E/debian13
```

### Custom Dockerfile overlay or `aw init dockerfile` changes

Overlay: `internal/image/embed/Dockerfile.overlay.tmpl`, `image.PrepareOverlayContext`, `internal/stage/container_build.go`.
`aw init dockerfile`: `internal/cmd/initdockerfile*.go`, `internal/cmd/embed/Dockerfile.init.tmpl`.

```bash
go test ./...
go test -v -tags integration -timeout 20m ./internal/image/ -run TestIntegration_Overlay
go test -v -tags integration -timeout 20m ./internal/cmd/ -run TestIntegration_InitDockerfileBuilds
```

### New tool addition

Unit tests + full integration:

```bash
go test ./...
go test -v -tags integration -timeout 30m ./internal/image/ -run "TestIntegration_ToolPerOS|TestIntegration_E2E"
```

### Container launch command changes (`internal/launcher/tool.go`)

Unit tests + flag validation integration:

```bash
go test ./...
go test -v -tags integration -timeout 10m ./internal/image/ -run TestIntegration_ContainerLaunchFlags
```

### Mount, SSH, container socket, Podman rootless changes

These are NOT covered by go test. Manual `aw --` testing required:

```bash
aw test-debian13-claude -- claude --version
```

### Pre-release (full matrix)

```bash
go test ./...
go test -v -tags integration -timeout 60m ./internal/image/

# Manual: representative aw -- checks
aw test-debian13-claude -- claude --version
podman images | grep aw-container
```

## Test profiles

`.aw.yml` in the project root defines 21 test profiles (5 OS × 4 tools, plus a debian13 shell profile) for `aw -- <cmd>` manual testing. See `aw profiles` for the full list.

# Architecture: Container Image

AI tools are installed via standalone installers (curl-based install scripts),
giving a ~400 MB image. Templates live in `internal/image/embed/`:
`Dockerfile.tmpl` (one template for every OS; `osSpecs` in `embed.go` sets the
base image and apt vs dnf), rendered via `RenderDockerfile(os, cenv)`,
plus the runtime scripts `entrypoint.sh`, `aw-init.sh` and `aw-deps.sh`, which
are embedded as static files and copied into the image.
`Dockerfile.overlay.tmpl` layers profile settings (`ca_cert`, `packages`,
`kubernetes.session_log`) on top of a custom Dockerfile image.

# Release Rules

- Commit messages MUST follow Conventional Commits: `type(scope): description`
  - `feat:` → minor version bump
  - `fix:` → patch version bump
  - `feat!:` or `BREAKING CHANGE` footer → major version bump
  - `chore:`, `refactor:`, `docs:`, `test:`, `ci:` → no version bump
- All changes to main require a PR with squash merge (PR title = Conventional Commit message)
- CI must pass: Go tests (ubuntu/windows × Go 1.25/1.26, incl. compiling the integration tests), golangci-lint, commitlint, and — when image-related paths change — the integration workflow (smoke, E2E, overlay)
- Releases are automated: release-please creates a Release PR → merge it → GoReleaser builds binaries
