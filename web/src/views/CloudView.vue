<script setup lang="ts">
import { computed, onMounted, shallowRef, useTemplateRef } from "vue";
import { useRoute } from "vue-router";
import { api, unwrap, errorText, type CloudAccount } from "../api/client";
import { cloud, providerInfo, providerLabel, refreshCloud } from "../lib/cloud";
import { relativeDay } from "../lib/format";
import { useJobs } from "../lib/jobs";
import { refreshOverview } from "../lib/overview";
import ConnectCloudDialog from "../components/ConnectCloudDialog.vue";
import JobCard from "../components/JobCard.vue";
import Icon from "../components/Icon.vue";

// «Servizi Cloud»: accounts the server copies with rclone (iCloud Photos and
// Drive, Google Drive, OneDrive, Dropbox) into the archive. Copies only add:
// nothing is ever deleted, on the cloud or on the server.
const route = useRoute();
const connect = useTemplateRef<InstanceType<typeof ConnectCloudDialog>>("connect");
const error = shallowRef("");
const busy = shallowRef<string | null>(null);
const editing = shallowRef<string | null>(null);
const folder = shallowRef("");
const { jobs } = useJobs({ limit: 30 });
const enc = encodeURIComponent;

/** The latest cloud backup job of each account, by account name. */
const lastJobs = computed(() => {
  const m = new Map<string, (typeof jobs.value)[number]>();
  for (const j of jobs.value) {
    const dev = (j.params as Record<string, unknown>)?.device;
    if (j.kind === "cloud_backup" && typeof dev === "string" && !m.has(dev)) m.set(dev, j);
  }
  return m;
});

onMounted(async () => {
  await refreshCloud();
  const wanted = route.query.collega;
  if (typeof wanted === "string" && cloud.available) connect.value?.open(wanted);
});

async function act(id: string, run: () => Promise<unknown>) {
  busy.value = id;
  error.value = "";
  try {
    await run();
    await refreshCloud();
  } catch (e) {
    error.value = errorText(e);
  } finally {
    busy.value = null;
  }
}

const backup = (a: CloudAccount) => act(a.id, () => unwrap(api.POST("/v1/cloud/accounts/{id}/backup", { params: { path: { id: a.id } } })));

function editFolder(a: CloudAccount) {
  editing.value = a.id;
  folder.value = a.folder;
}

const saveFolder = (a: CloudAccount) =>
  act(a.id, async () => {
    await unwrap(api.PATCH("/v1/cloud/accounts/{id}", { params: { path: { id: a.id } }, body: { folder: folder.value } }));
    editing.value = null;
  });

function disconnect(a: CloudAccount) {
  if (!confirm(`Scollegare ${a.name}? Il server dimentica l'accesso; i file già salvati restano nell'archivio (puoi eliminarli dalla Panoramica).`)) return;
  void act(a.id, async () => {
    await unwrap(api.DELETE("/v1/cloud/accounts/{id}", { params: { path: { id: a.id } } }));
    refreshOverview().catch(() => {});
  });
}
</script>

<template>
  <header class="page-head">
    <div>
      <h1>Servizi Cloud</h1>
      <p>Il server copia nel tuo archivio le foto e i file di iCloud, Google Drive, OneDrive e Dropbox. Aggiunge solo: non cancella mai niente, né sul cloud né sul server.</p>
    </div>
    <div class="page-actions">
      <button type="button" class="button" :disabled="!cloud.available" @click="connect?.open()"><Icon name="plus" :size="20" />Collega un servizio</button>
    </div>
  </header>

  <div class="stack">
    <p v-if="cloud.error || error" class="error">{{ cloud.error || error }}</p>
    <div v-if="cloud.loaded && !cloud.available && !cloud.error" class="panel body-sm" role="alert">
      <p class="warn">I backup dal cloud non sono disponibili su questo server: {{ cloud.reason || "rclone non è installato." }}</p>
      <p class="muted">L'immagine Docker ufficiale include rclone; su un'installazione manuale installalo e riavvia il server (o imposta WUB_RCLONE_BIN).</p>
    </div>
    <div v-else-if="!cloud.loaded" class="panel body-sm">Caricamento…</div>

    <section v-if="cloud.accounts.length" class="acct-grid">
      <article v-for="a in cloud.accounts" :key="a.id" class="panel acct">
        <div class="acct-head">
          <span class="tile sm"><Icon :name="providerInfo[a.provider]?.icon ?? 'cloud'" :size="20" /></span>
          <div class="acct-who">
            <div class="title-md">{{ a.name }}</div>
            <div class="body-sm">{{ providerLabel(a.provider) }}<template v-if="a.folder"> · cartella <span class="code">{{ a.folder }}</span></template></div>
          </div>
          <span v-if="a.status !== 'ready'" class="badge">Da completare</span>
        </div>
        <div class="kv body-sm"><span>Ultimo backup</span><b>{{ a.last_backup_at ? relativeDay(a.last_backup_at) : "Mai" }}</b></div>
        <JobCard v-if="lastJobs.get(a.name)" :job="lastJobs.get(a.name)!" />
        <form v-if="editing === a.id" class="folder-form" @submit.prevent="saveFolder(a)">
          <label :for="`folder-${a.id}`" class="body-sm">Cartella da copiare (vuoto: tutto l'account)</label>
          <input :id="`folder-${a.id}`" v-model="folder" placeholder="per esempio: Documenti/Lavoro" />
          <div class="row flush">
            <button type="submit" class="small" :disabled="busy === a.id">Salva</button>
            <button type="button" class="outline small" @click="editing = null">Annulla</button>
          </div>
        </form>
        <div class="acct-foot">
          <div class="row flush">
            <RouterLink class="link-strong" :to="`/archivio/${enc(a.name)}`">Archivio</RouterLink>
            <button type="button" class="link body-sm" @click="editFolder(a)">Cartella</button>
            <button type="button" class="link body-sm danger-link" :disabled="busy === a.id" @click="disconnect(a)">Scollega</button>
          </div>
          <button v-if="a.status === 'ready'" type="button" class="button small" :disabled="busy === a.id" @click="backup(a)">
            <Icon name="sync" :size="16" />Backup ora
          </button>
        </div>
      </article>
    </section>

    <section v-if="cloud.available" class="panel">
      <div class="panel-head"><div><h2>Collega un servizio</h2><p>Scegli da dove copiare.</p></div></div>
      <div class="prov-grid">
        <button v-for="p in cloud.providers" :key="p.id" type="button" class="prov" @click="connect?.open(p.id)">
          <span class="tile sm"><Icon :name="providerInfo[p.id]?.icon ?? 'cloud'" :size="20" /></span>
          <span><strong>{{ providerLabel(p.id) }}</strong><br /><span class="muted body-sm">{{ providerInfo[p.id]?.hint }}</span></span>
        </button>
      </div>
      <p class="body-sm muted note">
        Google Foto non è nell'elenco: da marzo 2025 Google non permette più ad altre app di scaricare la tua libreria.
        Per le foto di Google usa <a href="https://takeout.google.com" target="_blank" rel="noopener">Google Takeout</a> e carica l'archivio da «Carica».
      </p>
    </section>
  </div>
  <ConnectCloudDialog ref="connect" @connected="refreshCloud" />
</template>

<style scoped>
.page-actions .button { white-space: nowrap; }
.acct-grid { display: grid; gap: var(--gap-md); grid-template-columns: repeat(auto-fill, minmax(320px, 1fr)); }
.acct { display: flex; flex-direction: column; gap: var(--gap-sm); }
.acct-head { display: flex; align-items: flex-start; gap: var(--gap-sm); }
.acct-who { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.acct-foot { display: flex; align-items: center; justify-content: space-between; gap: var(--gap-sm); flex-wrap: wrap; border-top: 1px solid var(--outline-variant); padding-top: var(--gap-sm); margin-top: auto; }
.folder-form { display: flex; flex-direction: column; gap: 4px; }
.danger-link { color: var(--error); }
.prov-grid { display: grid; gap: var(--gap-sm); grid-template-columns: repeat(auto-fill, minmax(240px, 1fr)); }
.prov {
  display: flex; align-items: center; justify-content: flex-start; gap: var(--gap-md); text-align: left; padding: 0.75rem 0.9rem; min-height: 0;
  border: 1px solid var(--outline-variant); border-radius: var(--r-md); background: var(--surface-low); color: var(--on-surface); font-weight: 400;
}
.prov:hover { border-color: var(--primary); }
.note { margin-top: var(--gap-md); }
</style>
