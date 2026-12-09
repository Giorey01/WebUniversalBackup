# WebUniversalBackup

Self-hosted server (Go, SQLite, restic) that backs up Android and iOS phones,
in full or selectively. Every feature goes through the HTTP API; the web app
and the desktop agent are only clients of it.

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

- Test: `go test -race ./...`
- Image: `docker build -t webuniversalbackup:dev .`
  In the cloud sandbox add: `--network host --build-arg HTTPS_PROXY="$HTTPS_PROXY"
  --secret id=extra_ca,src=/root/.ccr/ca-bundle.crt --build-arg REGISTRY=mirror.gcr.io/`
  (Docker Hub rate-limits anonymous pulls there).
