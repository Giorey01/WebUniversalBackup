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
| Dove | Una cartella per dispositivo (`WUB_LIBRARY_DIR/<email>/<dispositivo>/`) | Repository restic dell'utente |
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

### Backup smart dal telefono via cavo

Con il telefono collegato via cavo a questo computer, la card in **Connessi ora**
dice cosa manca nel backup («Da salvare: 120 foto/video, 3 documenti · 1,2 GB»).
*Avvia backup* apre la finestra con:

- **Dove salvare**: *Sul server* (copia semplice o cifrato) oppure *Su questo PC*,
  in una cartella scelta da te (Chrome o Edge). Nella cartella del PC il programma
  crea una sottocartella per dispositivo e tiene l'indice `.wub-local.json`: le
  volte dopo copia solo i file nuovi o cambiati.
- **Cosa salvare**: foto e video, media delle chat, documenti, download, audio;
  *Seleziona tutto ciò che manca* sceglie le sezioni non ancora salvate.
- **Opzioni**: tipo di backup sul server e foto per album o tutte insieme.

Il telefono viene solo letto: il programma non scrive e non cancella mai niente
sul telefono. Il backup continua se cambi pagina; la card mostra l'avanzamento e
*Mostra backup* riapre la finestra.

### Dove sono i file

Le copie semplici stanno in `WUB_LIBRARY_DIR/<la tua email>/<dispositivo>/` (le
cartelle create con versioni precedenti, che avevano l'id dell'utente, vengono
rinominate all'avvio). In *Archivio*, «Dove si trova questo backup» mostra il
percorso sul server, la cartella scelta su questo PC e quale cartella del telefono
finisce dove: le foto di `DCIM`, `Pictures` e `Movies` vanno in `Foto/<album>/`
(o `Foto/<anno>/<mese>/`), WhatsApp e Telegram in `WhatsApp/` e `Telegram/`,
`Documents` in `Documenti/`, `Download` in `Download/`, la musica e le registrazioni
in `Audio/`.

La barra in basso a sinistra mostra quanto occupano i tuoi backup e lo spazio
libero sul disco; l'occupazione dell'intero disco la vede l'admin in *Impostazioni*.

### Archivio: sfogliare e vedere i file

*Archivio* è un file manager in sola lettura delle copie semplici: cartelle con il
percorso cliccabile, griglia di miniature o elenco, ordinamento per nome, data o
dimensione, ricerca in tutto il dispositivo e selezione multipla (scarica in zip o
elimina dal server). Un clic apre l'anteprima a schermo intero (foto, anche HEIC,
video, audio, PDF e testo); le frecce passano al file vicino e *i* mostra le
informazioni: data dello scatto, fotocamera, risoluzione, luogo (con link alla
mappa), percorso sull'archivio, sul telefono e sul server, checksum e versioni
precedenti, che si possono vedere o scaricare.

Le miniature le prepara il server con ffmpeg e heif-convert e le tiene in
`WUB_DATA_DIR/cache/thumbs` (si possono cancellare: vengono ricreate). Dopo ogni
backup quelle di foto e video si preparano in sottofondo. Il server mostra nel
browser solo i tipi che riconosce dal contenuto, non dal nome: un file HTML
chiamato `.jpg` si può solo scaricare.

### Media e Foto

*Media e Foto* mostra tutte le foto e i video delle copie semplici di tutti i
telefoni e i cloud insieme (o di uno solo), mese per mese, dal più recente; la
colonna a destra salta a un mese. La data è quella dello scatto, letta dai dati
della foto (EXIF) o del video; se manca, quella nel nome del file
(`IMG-20231014-WA0002.jpg`, `Screenshot_20240512-…`); altrimenti la data del file.
Dopo un backup il server legge le date in sottofondo e la pagina si riordina da
sola.

### Eliminare backup

- **Singoli file**: in *Archivio* selezionali e premi *Elimina*. Spariscono dal
  server con le loro versioni precedenti.
- **Un dispositivo intero**: nella Panoramica, l'icona del cestino sulla card del
  dispositivo. Scegli se eliminare la copia semplice, i backup cifrati o entrambi
  (e togliere il dispositivo dall'elenco); per confermare scrivi il suo nome.

Il telefono non viene toccato. L'eliminazione non si può annullare.

### Servizi Cloud (iCloud, Google Drive, OneDrive, Dropbox)

La pagina **Servizi Cloud** collega un account e il server lo copia nell'archivio
con [rclone](https://rclone.org) (già nell'immagine Docker). Ogni account compare
nell'archivio come un dispositivo con il suo nome, in copia semplice: i file
cambiati sul cloud sostituiscono quelli vecchi, che restano in `.wub/versions/`.
Il server **non cancella mai niente**, né sul cloud né nell'archivio.

- **iCloud Foto e iCloud Drive**: Apple ID e password, poi il codice di verifica
  che arriva sui dispositivi Apple. Sull'iPhone devono essere attivo *Accedi ai
  dati di iCloud sul web* e disattivata la *Protezione avanzata dei dati*. Apple
  chiede di ripetere l'accesso ogni qualche settimana.
- **Google Drive, OneDrive, Dropbox**: se l'admin ha registrato l'app del servizio
  (vedi sotto), basta *Accedi con Google* (o Microsoft, Dropbox): si accede nella
  pagina del servizio, si consente la sola lettura e si torna all'app già
  collegati. Senza app, la pagina mostra un comando `rclone authorize …` da
  lanciare su un computer con rclone installato e si incolla il risultato.
- **Google Foto**: non disponibile, perché Google non permette più alle app di
  scaricare la libreria. Usa Google Takeout e carica l'archivio da *Carica*.

**Accesso dal browser (admin).** In *Impostazioni › Accesso ai cloud dal
browser* l'admin inserisce client ID e secret di un'app registrata su Google
Cloud Console, Microsoft Entra e Dropbox App Console (la pagina ha la guida
passo passo) e registra lì l'URI di reindirizzamento
`<WUB_PUBLIC_URL>/v1/cloud/oauth/callback`. Google e Dropbox lo vogliono https
(o `localhost`); l'indirizzo deve solo essere raggiungibile dal browser, non da
internet. L'app Google va messa *In produzione*: senza verifica Google mostra un
avviso («app non verificata», si prosegue da *Avanzate*) e accetta fino a 100
utenti, mentre in *Test* l'accesso scade dopo 7 giorni. L'accesso chiesto è in
sola lettura. Il ritorno dal servizio è valido solo nello stesso browser in cui
si è iniziato il collegamento ed entro 15 minuti.

Le credenziali restano sul server cifrate con la master key; la password Apple
serve solo al collegamento. *Backup ora* avvia la copia (lavoro `cloud_backup`);
*Cartella* limita la copia a una cartella dell'account.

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

Altri lavori partono dalla loro risorsa: `upload_backup` (`POST /v1/uploads/{id}/commit`),
`device_erase` (`POST /v1/devices/{id}/erase`) e `cloud_backup`
(`POST /v1/cloud/accounts/{id}/backup`).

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
| `WUB_LIBRARY_DISPLAY_DIR` | `WUB_LIBRARY_DIR` | Come mostrare nell'app il percorso delle copie semplici: in Docker, la cartella dell'host montata su `WUB_LIBRARY_DIR` |
| `WUB_RCLONE_BIN` | `rclone` | Eseguibile rclone per i Servizi Cloud (nell'immagine Docker c'è già); se manca i Servizi Cloud sono disattivati |
| `WUB_FFMPEG_BIN`, `WUB_FFPROBE_BIN` | `ffmpeg`, `ffprobe` | Miniature e informazioni di video e audio nell'Archivio (nell'immagine Docker ci sono già); senza, i video mostrano solo l'icona |
| `WUB_HEIF_CONVERT_BIN` | `heif-convert` | Miniature e anteprime delle foto HEIC (iPhone); senza, si usa ffmpeg |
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
