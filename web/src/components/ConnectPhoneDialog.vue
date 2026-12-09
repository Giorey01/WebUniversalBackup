<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, useTemplateRef } from "vue";
import QRCode from "qrcode";
import { api, unwrap, errorText, type Pairing } from "../api/client";
import { bytes } from "../lib/format";
import { live, refreshLive } from "../lib/live";
import { pickUsbPhone, preloadUsb, usb } from "../lib/usbPhones";
import Icon from "./Icon.vue";

// "Collega un telefono": Android on the home Wi-Fi (pairing with the server),
// with the cable to this computer (WebUSB) or to a PC running the agent.
type Tab = "wifi" | "usb" | "agent";
const dialog = useTemplateRef<HTMLDialogElement>("dialog");
const tab = shallowRef<Tab>("wifi");
const error = shallowRef("");

// Wi-Fi pairing
const pairing = shallowRef<Pairing | null>(null);
const qr = shallowRef("");
const address = shallowRef("");
const code = shallowRef("");
const busy = shallowRef(false);
let poll: number | undefined;

const pairingText = computed(() => {
  const p = pairing.value;
  if (!p) return "";
  return {
    waiting: "In attesa del telefono…",
    pairing: "Abbinamento in corso…",
    paired: "Abbinato! Il telefono comparirà tra i connessi tra pochi secondi.",
    failed: p.error || "Abbinamento non riuscito.",
  }[p.status];
});

function stopPolling() {
  window.clearTimeout(poll);
  poll = undefined;
}

function follow(p: Pairing) {
  pairing.value = p;
  stopPolling();
  if (p.status === "waiting" || p.status === "pairing") {
    poll = window.setTimeout(async () => {
      try {
        follow(await unwrap(api.GET("/v1/android/pairings/{id}", { params: { path: { id: p.id } } })));
      } catch (e) {
        error.value = errorText(e);
      }
    }, 1500);
  } else if (p.status === "paired") {
    qr.value = "";
    refreshLive();
  }
}

async function startQR() {
  error.value = "";
  busy.value = true;
  try {
    const p = await unwrap(api.POST("/v1/android/pairings"));
    qr.value = p.qr ? await QRCode.toDataURL(p.qr, { margin: 1, width: 240 }) : "";
    follow(p);
  } catch (e) {
    error.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

async function pairWithCode() {
  error.value = "";
  const m = /^\s*([0-9.]+):(\d+)\s*$/.exec(address.value);
  if (!m) {
    error.value = "Scrivi indirizzo e porta come li mostra il telefono, per esempio 192.168.1.23:37145.";
    return;
  }
  busy.value = true;
  try {
    follow(await unwrap(api.POST("/v1/android/pairings/code", { body: { host: m[1], port: Number(m[2]), code: code.value.trim() } })));
  } catch (e) {
    error.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

// USB on this computer
async function pickUsb() {
  error.value = "";
  try {
    await pickUsbPhone();
  } catch (e) {
    if ((e as Error).name !== "NotFoundError") error.value = errorText(e); // NotFoundError: the user closed the picker
  }
}

// Desktop agent
const downloads = shallowRef<{ file: string; os: string; arch: string; size: number }[]>([]);
const osLabel: Record<string, string> = { windows: "Windows", darwin: "macOS", linux: "Linux" };
const archLabel = (os: string, arch: string) => (os === "darwin" ? (arch === "arm64" ? "Apple Silicon" : "Intel") : arch === "amd64" ? "64 bit" : arch);
async function loadDownloads() {
  try {
    downloads.value = (await unwrap(api.GET("/v1/agent/downloads"))).downloads;
  } catch (e) {
    error.value = errorText(e);
  }
}

function select(t: Tab) {
  tab.value = t;
  error.value = "";
  if (t === "agent" && !downloads.value.length) loadDownloads();
}

function open() {
  error.value = "";
  pairing.value = null;
  qr.value = "";
  tab.value = live.wifi.available ? "wifi" : usb.supported ? "usb" : "agent";
  select(tab.value);
  preloadUsb();
  dialog.value?.showModal();
}

function close() {
  stopPolling();
  dialog.value?.close();
}

onBeforeUnmount(stopPolling);
defineExpose({ open });
</script>

<template>
  <dialog ref="dialog" class="sheet" aria-labelledby="connect-title" @close="stopPolling">
    <div class="sheet-head">
      <h2 id="connect-title" class="title-lg">Collega un telefono Android</h2>
      <button class="icon-btn" aria-label="Chiudi" @click="close"><Icon name="x" :size="18" /></button>
    </div>
    <div class="tabs" role="tablist">
      <button role="tab" :class="{ on: tab === 'wifi' }" :aria-selected="tab === 'wifi'" @click="select('wifi')"><Icon name="wifi" :size="16" />Wi-Fi di casa</button>
      <button role="tab" :class="{ on: tab === 'usb' }" :aria-selected="tab === 'usb'" @click="select('usb')"><Icon name="usb" :size="16" />Cavo a questo computer</button>
      <button role="tab" :class="{ on: tab === 'agent' }" :aria-selected="tab === 'agent'" @click="select('agent')"><Icon name="download" :size="16" />Cavo a un PC (agente)</button>
    </div>

    <section v-if="tab === 'wifi'" class="pane">
      <p v-if="!live.wifi.available" class="warn">Il server non può cercare telefoni sul Wi-Fi: {{ live.wifi.reason }}</p>
      <template v-else>
        <p class="body-sm">
          Una volta sola: sul telefono attiva le <b>Opzioni sviluppatore</b> (Impostazioni › Info telefono › tocca 7 volte
          <i>Numero build</i>), poi <b>Debug wireless</b>. Da lì in poi il server lo vede da solo ogni volta che è sul Wi-Fi di casa
          con il debug wireless attivo.
        </p>
        <ol class="body-sm steps">
          <li>Sul telefono: Opzioni sviluppatore › Debug wireless › <b>Associa dispositivo con codice QR</b>.</li>
          <li>Inquadra questo codice.</li>
        </ol>
        <div class="qr-box">
          <img v-if="qr" :src="qr" alt="Codice QR per abbinare il telefono" width="240" height="240" />
          <button v-else :disabled="busy" @click="startQR">Mostra il codice QR</button>
        </div>
        <p v-if="pairing" :class="pairing.status === 'failed' ? 'error' : pairing.status === 'paired' ? 'ok' : 'muted'">{{ pairingText }}</p>
        <details class="plain-details">
          <summary>Il QR non funziona? Usa il codice a sei cifre</summary>
          <p class="body-sm">Debug wireless › <b>Associa dispositivo con codice di accoppiamento</b>. Scrivi qui indirizzo, porta e codice che compaiono.</p>
          <form class="code-form" @submit.prevent="pairWithCode">
            <label for="pair-addr">Indirizzo IP e porta</label>
            <input id="pair-addr" v-model="address" placeholder="192.168.1.23:37145" inputmode="decimal" autocomplete="off" />
            <label for="pair-code">Codice di accoppiamento</label>
            <input id="pair-code" v-model="code" placeholder="123456" inputmode="numeric" maxlength="6" autocomplete="off" />
            <button type="submit" :disabled="busy">Abbina</button>
          </form>
        </details>
      </template>
    </section>

    <section v-else-if="tab === 'usb'" class="pane">
      <template v-if="usb.supported">
        <ol class="body-sm steps">
          <li>Attiva <b>Opzioni sviluppatore</b> e <b>Debug USB</b> sul telefono.</li>
          <li>Collegalo con il cavo a questo computer e premi il pulsante: scegli il telefono nella finestra del browser.</li>
          <li>Sul telefono tocca <b>Consenti</b> (spunta "Consenti sempre da questo computer").</li>
        </ol>
        <button @click="pickUsb"><Icon name="usb" :size="18" />Scegli il telefono</button>
        <p class="body-sm muted">Le volte successive basta collegarlo con questa pagina aperta. Se sul computer gira adb o l'agente, il telefono lo vede quello.</p>
        <ul v-if="usb.phones.length" class="plain body-sm">
          <li v-for="p in usb.phones" :key="p.usbSerial">
            <b>{{ p.info?.model || p.label }}</b>:
            {{ { connecting: "connessione…", unauthorized: "tocca Consenti sul telefono", ready: "collegato", busy: p.message, error: p.message }[p.state] }}
          </li>
        </ul>
      </template>
      <p v-else class="warn">
        Questo browser non può usare la porta USB. Apri questa pagina con <b>Chrome</b> o <b>Edge</b> su un computer, oppure usa l'agente.
      </p>
    </section>

    <section v-else class="pane">
      <p class="body-sm">
        Un piccolo programma per il PC dove colleghi il telefono: lo mostra qui appena lo colleghi, anche se il browser è chiuso.
        Richiede <a href="https://developer.android.com/tools/releases/platform-tools" target="_blank" rel="noopener">Android platform-tools</a> (adb).
      </p>
      <ul class="plain downloads">
        <li v-for="d in downloads" :key="d.file">
          <a class="button outline small" :href="`/v1/agent/downloads/${d.file}`" download>
            <Icon name="download" :size="16" />{{ osLabel[d.os] ?? d.os }} {{ archLabel(d.os, d.arch) }}
          </a>
          <span class="body-sm muted">{{ bytes(d.size) }}</span>
        </li>
      </ul>
      <p v-if="!downloads.length" class="muted body-sm">Questo server non offre l'agente da scaricare.</p>
      <ol class="body-sm steps">
        <li>In <RouterLink to="/account" @click="close">Account</RouterLink> crea un <b>token API</b> (per esempio "PC di casa").</li>
        <li>Avvia l'agente con <span class="code">wub-agent setup</span>: chiede l'indirizzo di questo server e il token.</li>
        <li>Poi <span class="code">wub-agent</span>: lascialo aperto, o avvialo all'accesso.</li>
      </ol>
    </section>

    <p v-if="error" class="error">{{ error }}</p>
  </dialog>
</template>

<style scoped>
.sheet {
  border: 1px solid var(--outline-variant); border-radius: var(--r-xl); padding: var(--gap-lg);
  width: min(560px, calc(100vw - 2rem)); background: var(--surface-lowest); color: var(--on-surface); box-shadow: var(--shadow);
}
.sheet::backdrop { background: rgba(24, 29, 25, 0.35); }
.sheet-head { display: flex; align-items: center; justify-content: space-between; gap: var(--gap-sm); margin-bottom: var(--gap-md); }
.sheet-head h2 { margin: 0; }
.tabs button { display: inline-flex; align-items: center; gap: 6px; }
.pane { margin-top: var(--gap-md); display: flex; flex-direction: column; gap: var(--gap-sm); align-items: flex-start; }
.steps { margin: 0; padding-left: 1.2rem; }
.qr-box { align-self: center; min-height: 60px; display: flex; align-items: center; justify-content: center; }
.qr-box img { border-radius: var(--r-md); background: #fff; padding: 8px; }
.code-form { display: flex; flex-direction: column; gap: 4px; }
.downloads { display: flex; flex-direction: column; gap: var(--gap-sm); }
.downloads li { display: flex; align-items: center; gap: var(--gap-sm); }
</style>
