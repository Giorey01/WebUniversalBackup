# WebUniversalBackup

Backup di smartphone Android e iPhone/iPad su un server self-hosted, completi o
granulari, comandati interamente da API. La webapp e l'agente desktop sono client
dell'API come qualsiasi script.

> **Stato: fase 2 di 5.** Funzionano account con 2FA, upload dal browser del telefono
> con ripresa automatica, backup cifrati con restic, navigazione e download dei
> file. L'agente desktop (backup completi) arriva nelle fasi successive (vedi [Piano](#piano)).

## Avvio con Docker

Serve un host con Docker (con il componente **buildx**: su Arch `pacman -S docker-buildx`),
un nome di dominio che punta a quell'host e le porte 80 e 443 raggiungibili da
internet. Caddy ottiene da solo il certificato HTTPS.

```bash
cp .env.example .env        # imposta WUB_DOMAIN
docker compose up -d --build
```

Poi apri `https://<WUB_DOMAIN>`: al primo accesso la webapp chiede di creare
l'account amministratore (in alternativa:
`docker compose exec server wub-server create-admin --email tu@example.com`).

Per una prova sulla tua macchina usa `WUB_DOMAIN=localhost` e apri
`https://localhost` accettando il certificato locale di Caddy.

### ⚠️ Salva la master key

Al primo avvio il server crea `/data/master.key` (lo dice anche nel log). Con
questa chiave sono cifrate le password dei repository di ogni utente: **senza il
file, i backup non si possono più decifrare.** Copiala in un posto sicuro, separato
dal server:

```bash
docker compose cp server:/data/master.key ./master.key   # poi spostala al sicuro
```

Se il file sparisce o viene sostituito da un altro, il server si rifiuta di partire
invece di crearne uno nuovo.

## Come si usa

### Due modi di salvare

| | Copia semplice | Cifrato |
|---|---|---|
| Dove | Una cartella per dispositivo (`WUB_LIBRARY_DIR/<utente>/<dispositivo>/`) | Repository restic dell'utente |
| Si apre | Subito, con qualsiasi programma (anche Immich o un file manager) | Dalla webapp o con restic |
| File cambiati | La versione nuova sostituisce quella vecchia, che resta in `.wub/versions/` | Ogni backup è una versione |
| Cancellazioni | Mai: un file tolto dal telefono resta nel backup | Solo se elimini tu un backup |
| Integrità | `.wub/MANIFEST.sha256`, controllabile con `sha256sum -c` | `restic check` |

Lo scegli a ogni caricamento.

### Simulazioni (come `rsync -n`)

- **Controlla cosa manca** (copia semplice): prima di inviare, il server confronta
  nome, dimensione e data dei file con quelli che ha già (`POST /v1/library/{dispositivo}/plan`)
  e salta quelli già presenti, senza caricarli.
- **Simula**: dopo l'invio, `POST /v1/uploads/{id}/commit` con `{"dry_run": true}`
  calcola i checksum e dice cosa verrebbe aggiunto o sostituito, senza salvare
  niente. L'upload resta aperto per il backup vero.
- **Verifica i checksum**: il lavoro `library_verify` rilegge tutti i file delle
  copie semplici e segnala quelli mancanti o alterati.

### Pagine

- **Carica** (dal telefono): scegli foto, video o una cartella e premi *Invia al
  server*. I file viaggiano a pezzi da 8 MiB: se la connessione cade, il caricamento
  riprende da dove si era fermato, anche dopo aver chiuso la pagina (basta
  riselezionare gli stessi file). Poi *Fai il backup*.
  Un file riprende solo se percorso, dimensione e data di modifica coincidono con
  quelli già sul server. Il confronto usa questi dati, non il contenuto: un file
  modificato senza cambiare né dimensione né data non viene riconosciuto. Se non
  coincidono, o se il caricamento è stato aperto da una versione precedente che
  non registrava la data, il file non viene inviato e la pagina propone un nuovo
  caricamento. Se il backup fallisce, il caricamento resta sul server e la pagina
  propone *Riprova il backup* senza inviare di nuovo i file.
- **Backup**: elenco dei backup; *Sfoglia* per navigare tra cartelle e scaricare un
  file o una cartella intera in zip.
- **Lavori**: lo stato di ogni backup. Se qualcosa non è stato incluso (file
  troppo grande, caricamento non finito), il lavoro termina come *Completato con
  esclusioni* ed elenca cosa manca e perché.
- **Account**: password, autenticazione a due fattori (app tipo Aegis o Google
  Authenticator, più 10 codici di recupero), sessioni aperte, token API.
- **Utenti** (admin): crea, disattiva, reimposta password o 2FA, elimina.

### Rilevamento dei telefoni Android

Come iTunes: appena colleghi il telefono, la panoramica lo mostra in **Connessi ora**
con modello, versione di Android, batteria e memoria, e il pulsante *Avvia backup*.
Il primo telefono visto diventa un dispositivo; se hai già dispositivi senza telefono
associato, scegli tu a quale collegarlo. Tre modi, da *Collega un telefono*:

- **Wi-Fi di casa**: una volta sola, sul telefono *Opzioni sviluppatore › Debug
  wireless › Associa dispositivo con codice QR* e inquadra il QR (o usa il codice a
  sei cifre). Poi il server lo vede da solo ogni volta che il telefono è sul Wi-Fi
  con il debug wireless attivo. Il server deve stare sulla rete di casa: in Docker
  serve `network_mode: host` (mDNS), con `WUB_LISTEN=127.0.0.1:8080` dietro il proxy.
  La chiave adb del server sta in `$WUB_DATA_DIR/android`.
- **Cavo a questo computer** (Chrome o Edge, pagina in HTTPS): *Debug USB* attivo,
  *Scegli il telefono*, poi *Consenti* sul telefono. Le volte dopo basta collegarlo.
- **Cavo a un PC con l'agente**: scarica `wub-agent` dalla stessa finestra, crea un
  token API in *Account*, poi `wub-agent setup` e `wub-agent`. Serve adb
  (Android platform-tools) sul PC.

iPhone: in arrivo.

## Chi può leggere i backup

Ogni utente ha un repository restic separato, cifrato con una password casuale.
Il server tiene quella password cifrata con la master key, così può fare backup e
ripristini senza chiederla all'utente. Di conseguenza **l'amministratore del
server può tecnicamente leggere i backup**. Chi ruba solo il database, senza la
master key, no.

## Usare l'API

Il contratto completo è in [`api/openapi.yaml`](api/openapi.yaml), servito anche
su `/v1/openapi.yaml`.

```bash
# Accedi (con la 2FA attiva aggiungi "totp_code":"123456")
TOKEN=$(curl -s https://backup.example.com/v1/auth/login -H 'Content-Type: application/json' \
  -d '{"email":"tu@example.com","password":"..."}' | jq -r .token)
H="Authorization: Bearer $TOKEN"

# Carica un file e fanne il backup
UP=$(curl -s https://backup.example.com/v1/uploads -H "$H" -H 'Content-Type: application/json' \
  -d '{"device_name":"portatile"}' | jq -r .id)
F=$(curl -s https://backup.example.com/v1/uploads/$UP/files -H "$H" -H 'Content-Type: application/json' \
  -d "{\"path\":\"Documenti/foto.jpg\",\"size\":$(stat -c%s foto.jpg)}" | jq -r .id)
curl -s -X PUT "https://backup.example.com/v1/uploads/$UP/files/$F?offset=0" -H "$H" \
  -H 'Content-Type: application/octet-stream' --data-binary @foto.jpg
JOB=$(curl -s -X POST https://backup.example.com/v1/uploads/$UP/commit -H "$H" | jq -r .id)
curl -N https://backup.example.com/v1/jobs/$JOB/events -H "$H"   # segui il backup

# Elenca i backup e scarica un file
curl -s https://backup.example.com/v1/snapshots -H "$H"
curl -s -OJ "https://backup.example.com/v1/snapshots/<id>/download?path=/Documenti/foto.jpg" -H "$H"
```

### Lavori

Ogni operazione lunga è un lavoro persistente in SQLite: sopravvive alla chiusura
del browser, e se il server si ferma a metà il lavoro risulta `interrupted`, mai
`running` per sempre. Un upload il cui backup fallisce torna aperto, pronto per
un nuovo tentativo.

| Stato | Significato |
|---|---|
| `queued`, `running`, `canceling` | In attesa, in corso, annullamento richiesto |
| `succeeded` | Completato |
| `succeeded_with_exclusions` | Completato, ma alcune cose non sono state incluse: `result.exclusions` dice quali e perché |
| `failed`, `canceled`, `interrupted` | Fallito, annullato, server fermato durante il lavoro |

Tipi avviabili con `POST /v1/jobs`: `diagnostics`, `library_verify` (verifica i
checksum delle copie semplici) e `repo_maintenance` (verifica il repository e, con
`prune: true`, libera lo spazio dei backup eliminati). La
manutenzione non elimina mai backup da sola: con i caricamenti granulari ogni
backup contiene file diversi, e una politica di conservazione automatica farebbe
perdere dati.

## Configurazione

| Variabile | Default | Descrizione |
|---|---|---|
| `WUB_PUBLIC_URL` | `http://localhost:8080` | URL pubblico; con `https` i cookie sono `Secure` e si invia HSTS |
| `WUB_LISTEN` | `:8080` | Indirizzo di ascolto |
| `WUB_DATA_DIR` | `/data` | Database, repository, file in arrivo |
| `WUB_MASTER_KEY_FILE` | `$WUB_DATA_DIR/master.key` | Master key (vedi sopra) |
| `WUB_LIBRARY_DIR` | `$WUB_DATA_DIR/library` | Copie semplici; può stare su un altro disco |
| `WUB_RESTIC_BIN` | `restic` | Eseguibile restic |
| `WUB_WORKERS` | `2` | Lavori eseguiti in parallelo |
| `WUB_REQUIRE_MFA` | `false` | Se `true`, chi non ha la 2FA può solo attivarla |
| `WUB_MAX_FILE_SIZE` | `50GiB` | File più grande accettato dal browser |
| `WUB_STAGING_QUOTA` | `100GiB` | Spazio per utente per i file caricati e non ancora salvati |
| `WUB_MIN_FREE_SPACE` | `2GiB` | Spazio libero da lasciare sul disco: oltre, gli upload sono rifiutati |
| `WUB_UPLOAD_TTL` | `48h` | Dopo quanto un caricamento non confermato viene scartato |
| `WUB_TRUST_PROXY_HEADERS` | `false` | Usa `X-Forwarded-For` per l'IP del client (solo dietro un proxy fidato) |
| `WUB_SESSION_TTL` | `720h` | Durata delle sessioni |
| `WUB_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `WUB_ANDROID_WIFI` | `on` | Cerca i telefoni Android abbinati sul Wi-Fi di casa (serve `adb` e la rete dell'host) |
| `WUB_ADB_BIN` | `adb` | Eseguibile adb (nell'immagine Docker c'è già) |
| `WUB_AGENT_DIR` | `/usr/local/share/wub-agent` | Cartella con l'agente desktop offerto per il download |

## Sicurezza

- Password con Argon2id; token e sessioni salvati solo come hash SHA-256.
- 2FA con TOTP (RFC 6238): ogni codice vale una volta sola; 10 codici di recupero
  monouso, salvati come hash. Il segreto TOTP è cifrato con la master key.
- Limite agli accessi falliti: 5 per IP in 15 minuti, e 50 per account da qualsiasi
  IP, così uno sconosciuto non può bloccarti l'account con pochi tentativi.
- Cambiare password chiude le altre sessioni; un utente disattivato non entra e i
  suoi token smettono di funzionare.
- Con il cookie di sessione, le richieste che modificano dati devono avere l'`Origin` del sito.
- Ogni utente vede solo i propri lavori, upload, backup e token.
- I file scaricati sono sempre allegati (`Content-Disposition: attachment`): un file
  HTML in un backup non può eseguire codice nel sito. La webapp ha una CSP senza
  script inline né risorse esterne.
- Il container gira come utente non root, con filesystem in sola lettura e nessuna capability.

Cosa **non** protegge (dettagli e modello delle minacce in [`docs/architecture.md`](docs/architecture.md)):

- I file appena caricati restano in chiaro in `staging/` finché il backup non parte.
- Le copie semplici non sono cifrate dall'applicazione: usa un disco cifrato se serve.
- Non è cifratura end-to-end: chi amministra il server ha la master key.
- Finché non esiste il primo amministratore, chiunque raggiunga il server può crearlo.

## Sviluppo

```bash
go test -race ./...                 # i test con restic vero si saltano se restic non c'è
go run ./cmd/wub-server serve       # con WUB_DATA_DIR=./data

cd web
npm install
npm run gen:api                     # rigenera i tipi da api/openapi.yaml
npm run dev                         # webapp su :5173, API verso :8080
npm run build                       # build in web/dist, incorporata nel binario Go
```

Struttura del backend (dettagli in `CLAUDE.md` e `docs/architecture.md`, con
stati degli upload, confini transazionali e protocollo di importazione):

| Pacchetto | Ruolo |
|---|---|
| `internal/domain` | Entità ed errori del dominio, senza dipendenze |
| `internal/service` | Logica applicativa; dipende solo da interfacce |
| `internal/store` | SQLite: implementa le interfacce dei service |
| `internal/httpapi` | Controller HTTP sottili, uno per risorsa |
| `internal/jobs` | Motore dei lavori persistenti |
| `internal/restic`, `internal/vault`, `internal/auth` | Adapter: restic, master key, crittografia |
| `cmd/wub-server` | Avvio: collega tutti i pezzi |

Ogni endpoint deve comparire in `api/openapi.yaml`: `TestRoutesMatchContract`
fallisce se codice e contratto divergono, e la CI fallisce se i tipi della webapp
non sono rigenerati.

## Piano

1. **Server e API**: account, token, lavori persistenti, Docker. *Fatto.*
2. **Upload granulare dal browser**, repository restic per utente, ripristino scaricando i file, 2FA, webapp,
   copia semplice con checksum e simulazioni. *Fatto.*
3. Rilevamento Android (Wi-Fi di casa, cavo dal browser, agente desktop). *Fatto.*
   Prossimo: backup smart che legge da solo le cartelle del telefono, vedi
   [docs/roadmap.md](docs/roadmap.md).
4. Agente: backup completo cifrato di iPhone/iPad e prova di ripristino.
5. iCloud Foto letto dal server, Google Takeout e storage remoto (S3, SFTP, rclone).
