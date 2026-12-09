# Architecture

WebUniversalBackup is a modular monolith: one Go process, one SQLite database,
restic as an external tool. It runs as a single instance; locks in memory and
the job queue in SQLite rely on that.

## Packages

```mermaid
flowchart TD
    cmd[cmd/wub-server<br/>composition root] --> httpapi
    cmd --> service
    cmd --> store
    cmd --> jobs
    cmd --> vault
    cmd --> restic
    httpapi[internal/httpapi<br/>controllers, DTOs] --> service
    httpapi --> jobs
    httpapi --> domain
    service[internal/service<br/>use cases, ports] --> domain
    service --> jobs
    service --> auth
    service --> restic
    jobs[internal/jobs<br/>persistent queue, workers] --> domain
    store[internal/store<br/>SQLite] --> domain
    vault[internal/vault<br/>master key] 
    auth[internal/auth<br/>Argon2id, TOTP, limiter]
    restic[internal/restic<br/>CLI adapter]
    domain[internal/domain<br/>entities, errors]
```

- Phone detection: detectors report what they see to `service.Presence`
  (`POST /v1/live/sightings`, or directly for the server's own detector);
  reports expire after 15 s and phones are tied to devices by serial.
  `internal/android` holds the server-side detector (mDNS `_adb-tls-connect`,
  adb CLI) and Wi-Fi pairing (`_adb-tls-pairing`); `cmd/wub-agent` with
  `internal/agent` is the desktop detector; the web app reports WebUSB phones
  (`web/src/lib/webusb.ts`).
- Services declare the interfaces they need (`UserRepository`, `UploadStore`,
  `LibraryStore`, `Archive`...); `store.Store` and `restic.Repo` satisfy them.
- Controllers depend on small per-consumer interfaces in `httpapi/ports.go`
  (`Authenticator`, `SignInService`, `SelfService`, `UserAdminService`, ...).
  `service.Accounts` implements all account ones.
- `service` still uses restic's data types (`restic.Snapshot`, `restic.Node`) in
  the `Archive` port. That is deliberate for now: plain storage and encrypted
  snapshots have different capabilities, and a common "Storage" interface would
  force meaningless methods on both. A neutral model is worth it when a second
  snapshot backend arrives.

## Upload and job states

```mermaid
stateDiagram-v2
    [*] --> open: POST /v1/uploads
    open --> open: files declared, chunks written
    open --> committed: commit (job created, then upload marked)
    open --> aborted: DELETE
    open --> expired: Sweep after WUB_UPLOAD_TTL
    committed --> done: job stored everything it could
    committed --> open: job failed, canceled or interrupted (Sweep / job)
    done --> [*]
    aborted --> [*]
    expired --> [*]
```

A dry-run commit creates a job but leaves the upload `open`.

Job states: `queued → running → succeeded | succeeded_with_exclusions | failed |
canceled | interrupted` (`canceling` while a cancel is pending). Jobs left
`running` by a crash become `interrupted` at the next start.

## Concurrency inside an upload

| Operation | Upload lock | Other locks |
|---|---|---|
| `AddFile` | shared | declare lock (per upload), user lock (quota) |
| `WriteChunk` | shared | file lock |
| `Commit`, `Abort`, `Sweep`, job start (`claim`) | exclusive | — |

Chunks of different files run in parallel. A state change waits for chunks in
flight, and a chunk that starts afterwards sees the new state and is refused.
The quota check and the file's insert happen under the user's lock, so parallel
uploads of one user cannot both take the same space.

## Transaction and recovery boundaries

| Operation | Guarantee |
|---|---|
| Account change (role, disabled, password, 2FA reset, end sessions) | One SQL transaction (`ApplyUserChange`); refused if it removes the last active administrator, checked inside the transaction |
| Password change | New password and the end of other sessions commit together |
| First administrator | `INSERT ... WHERE NOT EXISTS`: only one setup can win |
| Commit → job | Job created first, upload marked second. The job's `claim` waits for the commit; after a crash in between, the job adopts the still-open upload |
| Encrypted backup | Snapshot tagged `wub:upload=<id>`. If the server dies after restic wrote it, the retry finds the tag and reuses the snapshot instead of making another |
| Upload finished | Marked `done` first, staged files deleted second. If marking fails the files stay, and `Sweep` finishes uploads whose job succeeded |
| Plain import | Journaled protocol below |

### Plain import protocol

```mermaid
sequenceDiagram
    participant J as Job
    participant FS as Library disk
    participant DB as SQLite
    J->>FS: 1. copy staged file to .wub/tmp, hash, fsync
    J->>DB: 2. INSERT library_pending
    J->>FS: 3. hard link (or copy) old file to .wub/versions
    J->>FS: 4. rename tmp over the file (same disk: atomic), fsync dir
    J->>DB: 5. one tx: version + file record, DELETE pending
```

Staging and library may be on different disks: the only rename is inside the
library. `Library.Recover` (at startup, and before each import of a device)
reads `library_pending` and looks at the disk: if the file has the new checksum
the import is recorded; otherwise the temporary copy is removed, and the version
copy is removed only while the file still holds that same content. The old
content therefore always exists somewhere, and the staged file is deleted only
after the upload is `done`.

## Threat model

Assets: the backed-up files, account credentials, the master key.

| Who | Can | Cannot |
|---|---|---|
| Server administrator (shell on the host) | Read everything: plain copies, staging, the master key and so every restic repository | — This is not end-to-end encryption |
| Someone with only the database file | Read file names and metadata of plain copies, user emails, job history | Use passwords (Argon2id), sessions or tokens (SHA-256 hashes), TOTP secrets and repository passwords (sealed with the master key) |
| Someone with only `/data/repos` | — | Decrypt backups without the master key |
| A signed-in user | Their own uploads, backups, jobs, tokens | Other users' data: every query filters by user id |
| An attacker on the network | Guess passwords at 5 attempts per IP and 50 per account per 15 minutes, parallel attempts included | Bypass 2FA; use a cookie session cross-origin (Origin check, SameSite=Strict) |

Known limits, documented rather than fixed:

- Staged uploads sit in plain text in `staging/` until the backup job runs.
- Plain copies are not encrypted by the application; use disk encryption.
- The master key is a file: copy it away from the server (see README).
- `POST /v1/setup` works for anyone until the first administrator exists:
  create it right after the first start, before exposing the server.
- `WUB_TRUST_PROXY_HEADERS` trusts `X-Forwarded-For` from any peer: enable it
  only when the server is reachable through the proxy alone (e.g. bound to 127.0.0.1).
- API tokens have no scopes yet: a token can do what its user can.
- The sign-in response also returns the session secret in JSON, besides the
  HttpOnly cookie, for API clients; the web app ignores it.
