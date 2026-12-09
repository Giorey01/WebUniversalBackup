# WebUniversalBackup

Backup di smartphone Android e iPhone/iPad su un server self-hosted, completi o
granulari, comandati interamente da API. La webapp e l'agente desktop sono client
dell'API come qualsiasi script.

> **Stato: fase 1 di 5.** Il server, gli account, i token e il motore dei lavori
> funzionano. I backup veri arrivano nelle fasi successive (vedi [Piano](#piano)).

## Avvio con Docker

Serve un host con Docker, un nome di dominio che punta a quell'host e le porte
80 e 443 raggiungibili da internet. Caddy ottiene da solo il certificato HTTPS.

```bash
cp .env.example .env        # imposta WUB_DOMAIN
docker compose up -d --build
docker compose exec server wub-server create-admin --email tu@example.com
```

Per una prova sulla tua macchina usa `WUB_DOMAIN=localhost` e apri
`https://localhost` accettando il certificato locale di Caddy.

## Usare l'API

Il contratto completo è in [`api/openapi.yaml`](api/openapi.yaml), servito anche
su `/v1/openapi.yaml`.

```bash
# Accedi: ottieni un token di sessione
curl -s https://backup.example.com/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"tu@example.com","password":"..."}'

# Crea un token API con nome, per script e agenti (il segreto si vede una volta sola)
curl -s https://backup.example.com/v1/tokens -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name":"portatile"}'

# Avvia un lavoro e seguilo in tempo reale
curl -s https://backup.example.com/v1/jobs -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -H 'Idempotency-Key: prova-1' \
  -d '{"kind":"diagnostics"}'
curl -N https://backup.example.com/v1/jobs/$JOB_ID/events -H "Authorization: Bearer $TOKEN"
```

Creare altri utenti (solo amministratori):

```bash
curl -s https://backup.example.com/v1/users -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"email":"giulia@example.com","password":"almeno 12 caratteri"}'
```

### Lavori

Ogni operazione lunga è un lavoro persistente in SQLite: sopravvive alla chiusura
del browser, e se il server si ferma a metà il lavoro risulta `interrupted`, mai
`running` per sempre.

| Stato | Significato |
|---|---|
| `queued`, `running`, `canceling` | In attesa, in corso, annullamento richiesto |
| `succeeded` | Completato |
| `succeeded_with_exclusions` | Completato, ma alcune cose non sono state incluse: `result.exclusions` dice quali e perché |
| `failed`, `canceled`, `interrupted` | Fallito, annullato, server fermato durante il lavoro |

## Configurazione

| Variabile | Default | Descrizione |
|---|---|---|
| `WUB_PUBLIC_URL` | `http://localhost:8080` | URL pubblico; con `https` i cookie sono `Secure` e si invia HSTS |
| `WUB_LISTEN` | `:8080` | Indirizzo di ascolto |
| `WUB_DATA_DIR` | `/data` | Database e dati del server |
| `WUB_RESTIC_BIN` | `restic` | Eseguibile restic |
| `WUB_WORKERS` | `2` | Lavori eseguiti in parallelo |
| `WUB_TRUST_PROXY_HEADERS` | `false` | Usa `X-Forwarded-For` per l'IP del client (solo dietro un proxy fidato) |
| `WUB_SESSION_TTL` | `720h` | Durata delle sessioni |
| `WUB_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

## Sicurezza

- Password con Argon2id; token e sessioni salvati solo come hash SHA-256.
- Dopo 5 accessi falliti, per IP o per account, il login risponde 429 per 15 minuti.
- Con il cookie di sessione, le richieste che modificano dati devono avere l'`Origin` del sito.
- Ogni utente vede solo i propri lavori e token.
- Il container gira come utente non root, con filesystem in sola lettura e nessuna capability.

## Sviluppo

```bash
go test -race ./...
go run ./cmd/wub-server serve      # con WUB_DATA_DIR=./data
```

Ogni endpoint deve comparire in `api/openapi.yaml`: `TestRoutesMatchContract`
fallisce se codice e contratto divergono.

## Piano

1. **Server e API**: account, token, lavori persistenti, Docker. *Fatto.*
2. Upload granulare dal browser del telefono, archiviazione restic per utente, ripristino scaricando i file.
3. Agente desktop: associazione all'account e backup Android via MTP.
4. Agente: backup completo cifrato di iPhone/iPad e prova di ripristino.
5. iCloud Foto, Google Takeout e storage remoto (S3, SFTP, rclone).
