<script setup lang="ts">
import { computed, shallowRef, useTemplateRef } from "vue";
import { api, unwrap, errorText, type Device, type Job } from "../api/client";
import { activeStatuses, bytes } from "../lib/format";
import { refreshOverview } from "../lib/overview";
import { followJob } from "../lib/uploader";
import Icon from "./Icon.vue";

// «Elimina backup»: deletes a device's plain copy, its encrypted backups or both,
// and can remove the device from the list. Typing the device's name confirms.
const dialog = useTemplateRef<HTMLDialogElement>("dialog");
const device = shallowRef<Device | null>(null);
const plain = shallowRef(true);
const encrypted = shallowRef(true);
const forget = shallowRef(false);
const confirmName = shallowRef("");
const error = shallowRef("");
const busy = shallowRef(false);
const job = shallowRef<Job | null>(null);
let stopFollowing: (() => void) | null = null;

const hasPlain = computed(() => (device.value?.plain_files ?? 0) > 0);
const hasEncrypted = computed(() => (device.value?.snapshots ?? 0) > 0);
const canForget = computed(() => (plain.value || !hasPlain.value) && (encrypted.value || !hasEncrypted.value));
const confirmed = computed(() => confirmName.value.trim() === device.value?.name);
const nothing = computed(() => !(plain.value && hasPlain.value) && !(encrypted.value && hasEncrypted.value) && !forget.value);
const running = computed(() => !!job.value && activeStatuses.includes(job.value.status));
const done = computed(() => !!job.value && !activeStatuses.includes(job.value.status));

function open(d: Device) {
  stopFollowing?.();
  device.value = d;
  plain.value = d.plain_files > 0;
  encrypted.value = d.snapshots > 0;
  forget.value = false;
  confirmName.value = "";
  error.value = "";
  job.value = null;
  dialog.value?.showModal();
}

async function erase() {
  const d = device.value;
  if (!d || !confirmed.value || nothing.value) return;
  busy.value = true;
  error.value = "";
  // The server needs both kinds chosen to forget the device: an empty kind counts as chosen.
  const wantForget = forget.value && canForget.value;
  try {
    const j = await unwrap(
      api.POST("/v1/devices/{id}/erase", {
        params: { path: { id: d.id } },
        body: { plain: plain.value || wantForget, encrypted: encrypted.value || wantForget, forget: wantForget },
      }),
    );
    job.value = j;
    stopFollowing = followJob(j.id, (u) => {
      job.value = u;
      if (!activeStatuses.includes(u.status)) {
        stopFollowing?.();
        stopFollowing = null;
        refreshOverview().catch(() => {});
      }
    });
  } catch (e) {
    error.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

const resultText = computed(() => {
  const j = job.value;
  if (!j) return "";
  if (j.status === "failed" || j.status === "interrupted") return `Eliminazione non riuscita: ${j.error ?? "errore sconosciuto"}`;
  if (j.status === "canceled") return "Eliminazione annullata.";
  const r = (j.result ?? {}) as { plain_files?: number; plain_bytes?: number; snapshots?: number; forgotten?: boolean };
  const parts: string[] = [];
  if (r.plain_files) parts.push(`${r.plain_files} file della copia semplice (${bytes(r.plain_bytes ?? 0)})`);
  if (r.snapshots) parts.push(`${r.snapshots} backup cifrati`);
  const what = parts.length ? `Eliminati ${parts.join(" e ")}.` : "Niente da eliminare.";
  return r.forgotten ? `${what} Il dispositivo è stato tolto dall'elenco.` : what;
});

defineExpose({ open });
</script>

<template>
  <dialog ref="dialog" class="sheet" aria-labelledby="erase-title">
    <h2 id="erase-title" class="title-lg">Elimina backup di {{ device?.name }}</h2>

    <template v-if="!job">
      <p class="body-sm">Scegli cosa eliminare dal server. L'operazione non si può annullare; il telefono non viene toccato.</p>
      <fieldset class="opts">
        <label class="opt" :class="{ off: !hasPlain }">
          <input v-model="plain" type="checkbox" :disabled="!hasPlain" />
          <span>
            <strong>Copia semplice</strong><br />
            <span class="muted body-sm">{{ hasPlain ? `${device?.plain_files} file · ${bytes(device?.plain_bytes ?? 0)}, con le versioni precedenti` : "Nessun file" }}</span>
          </span>
        </label>
        <label class="opt" :class="{ off: !hasEncrypted }">
          <input v-model="encrypted" type="checkbox" :disabled="!hasEncrypted" />
          <span>
            <strong>Backup cifrati</strong><br />
            <span class="muted body-sm">{{ hasEncrypted ? `${device?.snapshots} backup · lo spazio viene liberato subito` : "Nessun backup cifrato" }}</span>
          </span>
        </label>
        <label class="opt" :class="{ off: !canForget }">
          <input v-model="forget" type="checkbox" :disabled="!canForget" />
          <span>
            <strong>Togli anche il dispositivo dall'elenco</strong><br />
            <span class="muted body-sm">{{ canForget ? "Ricompare da solo se lo ricolleghi." : "Possibile solo eliminando tutti i suoi backup." }}</span>
          </span>
        </label>
      </fieldset>
      <label for="erase-confirm" class="body-sm">Per confermare scrivi il nome del dispositivo: <b>{{ device?.name }}</b></label>
      <input id="erase-confirm" v-model="confirmName" autocomplete="off" spellcheck="false" />
      <p v-if="error" class="error">{{ error }}</p>
      <div class="row">
        <button type="button" class="danger" :disabled="busy || !confirmed || nothing" @click="erase"><Icon name="trash" :size="16" />Elimina</button>
        <button type="button" class="outline" @click="dialog?.close()">Annulla</button>
      </div>
    </template>

    <template v-else>
      <p v-if="running" class="body-sm" aria-live="polite">Eliminazione in corso… puoi chiudere questa finestra.</p>
      <p v-else-if="done" class="body-sm" :class="job.status === 'succeeded' ? 'ok' : 'error'" aria-live="polite">{{ resultText }}</p>
      <div class="row"><button type="button" class="outline" @click="dialog?.close()">Chiudi</button></div>
    </template>
  </dialog>
</template>

<style scoped>
.sheet {
  border: 1px solid var(--outline-variant); border-radius: var(--r-xl); padding: var(--gap-lg);
  width: min(480px, calc(100vw - 2rem)); background: var(--surface-lowest); color: var(--on-surface); box-shadow: var(--shadow);
}
.sheet::backdrop { background: rgba(24, 29, 25, 0.35); }
.opts { border: 0; padding: 0; margin: var(--gap-sm) 0 var(--gap-md); display: flex; flex-direction: column; gap: 6px; }
.opt { display: flex; gap: var(--gap-sm); align-items: flex-start; margin: 0; padding: 0.55rem 0.75rem; border: 1px solid var(--outline-variant); border-radius: var(--r-md); font-weight: 400; cursor: pointer; }
.opt.off { opacity: 0.55; cursor: default; }
.opt input { width: auto; min-height: 0; margin-top: 3px; accent-color: var(--error, #b3261e); }
</style>
