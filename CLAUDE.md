# WebUniversalBackup

Self-hosted server (Go, SQLite, restic) that backs up Android and iOS phones,
in full or selectively. Every feature goes through the HTTP API; the web app
and the desktop agent are only clients of it.

## Architecture (layers, outer depends on inner)

- `internal/domain`: entities, `domain.Error` (Kind + stable Code + Message), policies
  such as `ValidatePassword`. Imports nothing from the project.
- `internal/service`: application logic. Each service declares the small interfaces
  (ports) it needs, e.g. `UserRepository`; it never imports `store` or `net/http`.
  Return `*domain.Error` for anything the caller can act on.
- `internal/store`: SQLite repositories implementing those ports; returns
  `domain.ErrNotFound`/`ErrConflict`, which services translate.
- `internal/jobs`: job engine; depends on its own `jobs.Store` interface.
- Adapters: `internal/vault` (master key), `internal/restic` (CLI wrapper), `internal/auth` (crypto primitives).
- `internal/httpapi`: thin controllers (`*_controller.go`), one per resource. They decode,
  call a service through the interfaces in `ports.go`, and map errors with `srv.fail`.
  DTOs live in `dto.go`; never encode a domain entity directly.
- `cmd/wub-server`: composition root; the only place that wires concrete types.

## Rules

- API first: a new operation is added to `api/openapi.yaml` and to
  `Server.Routes()` together. `TestRoutesMatchContract` checks both match.
- Long work is a job (`internal/jobs`): register a `Handler`, never block an
  HTTP request on a backup. Handlers must stop promptly when their context is canceled.
- A backup that skips anything ends as `succeeded_with_exclusions` and lists what
  was skipped. Never report a partial backup as complete.
- Every query on user data filters by the signed-in user's id.
- Never log tokens, passwords, request bodies or file names.
- Code, comments and API messages are in English; README is in Italian.

## Commands

- Test: `go test -race ./...` (integration tests need `restic` on PATH, else they skip)
- Web tests: `npm test` in `web/` (Vitest + jsdom; `src/test/fakeApi.ts` fakes the API)
- Web app (`web/`, Vue 3 + TS + Vite): `npm run gen:api` after every change to
  `api/openapi.yaml` (CI runs `npm run check:api`), `npm run build` before `go build`
  to embed it. UI text is Italian.
- Vue code follows the `vue-best-practices` skill (`.claude/skills`): `<script setup lang="ts">`,
  `shallowRef` for primitives, derived state in `computed`, composables return read-only
  state, component-specific CSS in `<style scoped>`. The CSP forbids inline styles:
  use classes or `:style` bindings, never a static `style="..."` attribute.
- Image: `docker build -t webuniversalbackup:dev .` (needs BuildKit/buildx)
  In the cloud sandbox add: `--network host --build-arg HTTPS_PROXY="$HTTPS_PROXY"
  --secret id=extra_ca,src=/root/.ccr/ca-bundle.crt --build-arg REGISTRY=mirror.gcr.io/`
  (Docker Hub rate-limits anonymous pulls there).
