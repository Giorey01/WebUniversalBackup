<script setup lang="ts">
import { onMounted, shallowRef } from "vue";
import { api, unwrap, errorText, type CloudApp } from "../api/client";
import { refreshCloud } from "../lib/cloud";
import PathLine from "./PathLine.vue";

// Admin: the OAuth apps that let everyone connect Google Drive, OneDrive and
// Dropbox with a click («Accedi con Google») instead of rclone authorize.
const redirect = shallowRef("");
const apps = shallowRef<CloudApp[]>([]);
const ids = shallowRef<Record<string, string>>({});
const secrets = shallowRef<Record<string, string>>({});
const busy = shallowRef("");
const error = shallowRef("");
const saved = shallowRef("");

async function load() {
  try {
    const res = await unwrap(api.GET("/v1/settings/cloud-apps"));
    redirect.value = res.redirect_uri;
    apps.value = res.apps;
    ids.value = Object.fromEntries(res.apps.map((a) => [a.provider, a.client_id]));
    secrets.value = {};
  } catch (e) {
    error.value = errorText(e);
  }
}

async function save(provider: string, remove = false) {
  if (remove && !confirm("Togliere l'app? Chi collega un nuovo account dovrà di nuovo usare rclone authorize; gli account già collegati continuano a funzionare.")) return;
  busy.value = provider;
  error.value = "";
  saved.value = "";
  try {
    await unwrap(
      api.PUT("/v1/settings/cloud-apps/{provider}", {
        params: { path: { provider: provider as "google_drive" | "onedrive" | "dropbox" } },
        body: remove ? { client_id: "" } : { client_id: ids.value[provider] ?? "", client_secret: secrets.value[provider] ?? "" },
      }),
    );
    saved.value = provider;
    await load();
    void refreshCloud();
  } catch (e) {
    error.value = errorText(e);
  } finally {
    busy.value = "";
  }
}

const setId = (k: string, v: string) => (ids.value = { ...ids.value, [k]: v });
const setSecret = (k: string, v: string) => (secrets.value = { ...secrets.value, [k]: v });
const httpsOk = () => redirect.value.startsWith("https://") || /^http:\/\/(localhost|127\.0\.0\.1)(:|\/)/.test(redirect.value);

onMounted(load);
</script>

<template>
  <section class="panel">
    <div class="panel-head">
      <div>
        <h2>Accesso ai cloud dal browser</h2>
        <p>Registra una volta un'app su Google, Microsoft e Dropbox: poi chiunque usi il server collega il proprio account con un clic, senza rclone.</p>
      </div>
    </div>
    <PathLine label="URI di reindirizzamento da registrare" :path="redirect" />
    <p v-if="redirect && !httpsOk()" class="warn body-sm">
      Google e Dropbox accettano solo indirizzi https (o localhost): imposta WUB_PUBLIC_URL all'indirizzo https con cui apri l'app.
    </p>
    <p v-if="error" class="error">{{ error }}</p>

    <article v-for="a in apps" :key="a.provider" class="app">
      <div class="app-head">
        <h3 class="title-md">{{ a.label }}</h3>
        <span class="badge" :class="{ on: a.configured }">{{ a.configured ? "Configurata" : "Non configurata" }}</span>
      </div>
      <details class="guide body-sm">
        <summary>Come registrare l'app</summary>
        <ol v-if="a.provider === 'google_drive'">
          <li>Apri la <a :href="a.console_url" target="_blank" rel="noopener">Google Cloud Console</a> e crea un progetto.</li>
          <li>In «API e servizi › Libreria» abilita <b>Google Drive API</b>.</li>
          <li>In «Schermata di consenso OAuth» scegli <b>Esterno</b>, dai un nome all'app e la tua email. Poi premi <b>Pubblica app</b>: lo stato deve essere <b>«In produzione»</b> (non serve la verifica di Google; finché resta «Test» l'accesso scade dopo 7 giorni).</li>
          <li>In «Credenziali › Crea credenziali › ID client OAuth» scegli <b>Applicazione web</b> e aggiungi l'URI di reindirizzamento qui sopra.</li>
          <li>Copia qui sotto l'ID client e il client secret.</li>
        </ol>
        <ol v-else-if="a.provider === 'onedrive'">
          <li>Apri <a :href="a.console_url" target="_blank" rel="noopener">Microsoft Entra › Registrazioni app</a> e premi «Nuova registrazione».</li>
          <li>Tipi di account: <b>account in qualsiasi directory organizzativa e account Microsoft personali</b>.</li>
          <li>URI di reindirizzamento: piattaforma <b>Web</b>, l'indirizzo qui sopra.</li>
          <li>In «Certificati e segreti» crea un segreto client e copia il suo <b>Valore</b> (non l'ID del segreto).</li>
          <li>In «Autorizzazioni API» aggiungi per Microsoft Graph (delegate): Files.Read, Files.Read.All, Sites.Read.All, offline_access.</li>
          <li>Il client ID è l'«ID applicazione (client)» della pagina Panoramica.</li>
        </ol>
        <ol v-else-if="a.provider === 'dropbox'">
          <li>Apri <a :href="a.console_url" target="_blank" rel="noopener">Dropbox App Console</a> › «Create app»: <b>Scoped access</b>, <b>Full Dropbox</b>.</li>
          <li>In «Permissions» spunta files.metadata.read, files.content.read e account_info.read, poi «Submit».</li>
          <li>In «Settings › Redirect URIs» aggiungi l'indirizzo qui sopra.</li>
          <li>Copia qui sotto «App key» (client ID) e «App secret».</li>
        </ol>
        <p class="muted">L'accesso chiesto è sempre in sola lettura: il server copia, non modifica e non cancella nulla sul cloud.</p>
      </details>
      <form class="app-form" autocomplete="off" @submit.prevent="save(a.provider)">
        <label :for="`app-id-${a.provider}`">Client ID</label>
        <input :id="`app-id-${a.provider}`" :value="ids[a.provider] ?? ''" spellcheck="false" autocomplete="off" @input="setId(a.provider, ($event.target as HTMLInputElement).value)" />
        <label :for="`app-secret-${a.provider}`">Client secret</label>
        <input
          :id="`app-secret-${a.provider}`"
          type="password"
          autocomplete="new-password"
          data-1p-ignore
          data-lpignore="true"
          :placeholder="a.configured ? 'salvato: lascia vuoto per tenerlo' : ''"
          :value="secrets[a.provider] ?? ''"
          @input="setSecret(a.provider, ($event.target as HTMLInputElement).value)"
        />
        <div class="row flush">
          <button type="submit" class="small" :disabled="busy === a.provider || !(ids[a.provider] ?? '').trim()">Salva</button>
          <button v-if="a.configured" type="button" class="small outline" :disabled="busy === a.provider" @click="save(a.provider, true)">Togli</button>
          <span v-if="saved === a.provider" class="body-sm muted" role="status">Salvato</span>
        </div>
      </form>
    </article>
  </section>
</template>

<style scoped>
.app { margin-top: var(--gap-md); padding-top: var(--gap-md); border-top: 1px solid var(--outline-variant); }
.app-head { display: flex; align-items: center; justify-content: space-between; gap: var(--gap-sm); }
.app-head h3 { margin: 0; }
.badge { background: var(--surface-container); color: var(--on-surface-variant); }
.badge.on { background: var(--primary-container); color: var(--on-primary-container); }
.guide { margin: var(--gap-sm) 0; }
.guide ol { margin: 0.4rem 0; padding-left: 1.2rem; display: flex; flex-direction: column; gap: 4px; }
.app-form { display: grid; grid-template-columns: max-content 1fr; gap: 6px 12px; align-items: center; }
.app-form label { margin: 0; }
.app-form .row { grid-column: 2; }
@media (max-width: 640px) {
  .app-form { grid-template-columns: 1fr; }
  .app-form .row { grid-column: 1; }
}
</style>
