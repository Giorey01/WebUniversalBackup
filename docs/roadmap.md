# Roadmap: backup smart dei telefoni

Obiettivo: colleghi il telefono e WebUniversalBackup sa già cosa salvare. Niente
più selezione manuale di file e cartelle: il sistema legge le cartelle giuste del
telefono, mostra cosa c'è di nuovo e, con un clic, ne fa il backup.

## Dove siamo (dicembre 2026)

- [x] Rilevamento Android: Wi-Fi di casa (server + adb), cavo al PC dal browser
      (WebUSB), cavo al PC con l'agente `wub-agent`.
- [x] Card «Connessi ora»: modello, Android, batteria, memoria, collegamento.
- [x] Backup dal browser scegliendo i file a mano (copia semplice o cifrato),
      con ripresa, simulazione e recupero dopo un errore.
- [x] Backup smart via cavo al PC dal browser (WebUSB): scansione automatica delle
      sezioni, proposta su «Connessi ora», finestra «Che backup vuoi fare?» con
      preferenze ricordate per dispositivo, simulazione e upload diretto via adb.
- [x] Scelta della destinazione: sul server oppure in una cartella di questo PC
      (File System Access API, copia incrementale con indice `.wub-local.json`).
- [x] Il backup continua cambiando pagina; avanzamento sulla card e nella Panoramica.
- [x] Eliminazione di file dall'Archivio e di interi dispositivi dalla Panoramica
      (copia semplice, backup cifrati, voce nell'elenco).
- [x] Servizi Cloud con rclone: iCloud Foto, iCloud Drive (2FA), Google Drive,
      OneDrive, Dropbox (token da `rclone authorize`); copia nell'archivio come dispositivo.
- [ ] Backup smart senza browser aperto (agente `wub-agent` e Wi-Fi dal server).

## Decisioni prese

| Tema | Scelta |
|---|---|
| Al collegamento | **Proposta**, non backup automatico: «Pixel collegato · 245 foto nuove · Avvia backup?» |
| Collegamento da cui partire | **Cavo al PC** (per provare subito), poi Wi-Fi e agente |
| Sezioni di default | Foto e video, Media WhatsApp/Telegram, Documenti, Download, Audio |
| Tipo di backup | **Chiesto a ogni backup**, con preselezionata la scelta dell'ultima volta |
| Foto | A ogni backup si sceglie: **divise per album** o **tutte insieme** |

## Il flusso

1. **Collegamento.** Il telefono compare in «Connessi ora». Dal browser la prima
   volta serve un clic per il permesso USB (limite di Chrome); poi è automatico.
2. **Scansione** (pochi secondi, nessun file copiato): elenco di percorsi, dimensioni
   e date delle sezioni, confrontato con l'ultimo backup del dispositivo.
3. **Proposta** sulla card: *«245 foto nuove, 12 documenti, 3 download · 1,2 GB ·
   ultimo backup 3 giorni fa»* e il pulsante **Avvia backup**.
4. **Finestra «Che backup vuoi fare?»**, sempre, con le scelte dell'ultima volta già
   impostate:
   - sezioni da includere (spunte, con conteggio e dimensione di ognuna);
   - **Copia semplice** (file apribili subito) o **Cifrato** (versioni, deduplica);
   - foto **divise per album** o **tutte insieme**;
   - *Simula* (mostra cosa farebbe) oppure *Avvia*.
5. **Backup**: copia solo i file nuovi o modificati. Avanzamento in «Avanzamento e
   Log»; a fine lavoro *Completato* o *Completato con esclusioni* con l'elenco di
   ciò che è stato saltato e perché.

## Sezioni e cartelle del telefono

Percorsi relativi alla memoria condivisa (`/sdcard`). Si saltano sempre
`.thumbnails`, `.trashed-*`, `.pending-*`, cartelle di cache e file vuoti temporanei.

| Sezione | Cartelle | Categoria archivio |
|---|---|---|
| Foto e video | `DCIM/`, `Pictures/`, `Movies/` | media |
| Media WhatsApp / Telegram | `Android/media/com.whatsapp/WhatsApp/Media/`, `Android/media/com.whatsapp.w4b/…`, `Telegram/`, `Android/media/org.telegram.messenger/` | chats |
| Documenti | `Documents/` | documents |
| Download | `Download/` | documents / other secondo l'estensione |
| Audio | `Music/`, `Recordings/`, `Podcasts/`, note vocali | other |

Non leggibili senza root (non promessi): dati interni delle app (le chat vere e
proprie di WhatsApp, impostazioni), `Android/data/`. Contatti, SMS e registro
chiamate: da valutare più avanti (permessi di `adb shell` non garantiti).

## Foto: per album o tutte insieme

Su Android un «album» è la cartella che contiene le foto: `DCIM/Camera` →
*Fotocamera*, `Pictures/Screenshots` → *Screenshot*, `WhatsApp Images` →
*WhatsApp*, e così via.

- **Per album**: `Foto/Fotocamera/…`, `Foto/Screenshot/…`, `Foto/WhatsApp/…`.
- **Tutte insieme**: `Foto/2026/12/IMG_1234.jpg` (anno/mese dalla data della foto);
  stessi nomi da album diversi ricevono un suffisso, nessun file si perde.

Attenzione: con la **copia semplice**, cambiare disposizione tra un backup e
l'altro ricopia le foto nella nuova disposizione (spazio doppio). La finestra lo
avvisa. Con il **cifrato** non costa spazio: restic deduplica il contenuto.

## Chi copia i file, secondo il collegamento

| Collegamento | Chi legge il telefono | Chi salva | Browser chiuso? |
|---|---|---|---|
| Cavo al PC, browser (WebUSB) | il browser | upload esistente verso il server | no, la scheda deve restare aperta |
| Cavo al PC, agente | `wub-agent` | upload esistente (ripresa inclusa) | sì |
| Wi-Fi di casa | il server | il server, direttamente | sì |

Tutti e tre producono lo stesso risultato nell'archivio: stesse sezioni, stessi
percorsi, stesso confronto con l'ultimo backup.

## Fasi

### Fase 1: scansione e proposta (cavo al PC dal browser)
- [x] Elenco file del telefono via adb (`adb sync`) per le sezioni; filtri delle
      cartelle da saltare.
- [x] Confronto con l'archivio del dispositivo (API di piano esistente) e riepilogo
      per sezione sulla card «Connessi ora».
- [x] Preferenze per dispositivo salvate sul server: sezioni, tipo, disposizione foto.

### Fase 2: backup dal browser
- [x] Finestra «Che backup vuoi fare?» (sezioni, copia semplice/cifrato, album/tutte,
      simula/avvia).
- [x] Lettura dei file dal telefono con WebUSB e invio con l'uploader esistente
      (ripresa, controllo d'identità dei file, recupero dopo il commit).
- [x] Percorsi nell'archivio secondo sezione e disposizione delle foto.

### Fase 3: agente e Wi-Fi (senza browser aperto)
- [ ] Il server assegna il backup a chi vede il telefono: job sul server per il
      Wi-Fi, lavoro consegnato all'agente per il cavo.
- [ ] Notifica della proposta anche a pagina chiusa (notifiche del browser o PWA).

### Fase 4: oltre
- [ ] Contatti, SMS, registro chiamate, se affidabili.
- [ ] iPhone e iPad tramite agente (backup completo cifrato).
- [x] iCloud Foto e Drive, Google Drive, OneDrive, Dropbox (rclone, sezione Servizi Cloud).
- [ ] Backup cloud pianificati (ogni notte) e rinnovo dell'accesso iCloud segnalato.
- [ ] Importazione di Google Takeout; copia dell'archivio su storage remoto.

## Decisioni confermate

- Per «tutte insieme»: ordine per **anno e mese** (`Foto/2026/12/…`).
- Video grandi: **inclusi sempre** (la finestra mostra quanto pesa ogni sezione).
- Le foto cancellate dal telefono **restano nell'archivio** (non si cancella mai niente).
