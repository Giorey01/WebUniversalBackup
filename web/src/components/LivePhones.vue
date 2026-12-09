<script setup lang="ts">
import { computed, shallowRef } from "vue";
import { errorText, type LiveDevice } from "../api/client";
import { bytes } from "../lib/format";
import { live, linkPhone } from "../lib/live";
import { overview } from "../lib/overview";
import { usb } from "../lib/usbPhones";
import Icon from "./Icon.vue";

// "Connessi ora": phones seen this moment, one card per phone (the best report
// when several detectors see it), like iTunes when a phone is plugged in.
const emit = defineEmits<{ connect: [] }>();
const error = shallowRef("");
const choice = shallowRef<Record<string, string>>({});

const rank = (d: LiveDevice) => (d.state === "ready" ? 0 : 1) * 10 + (d.connection === "usb" ? 0 : 1);
const phones = computed(() => {
  const by = new Map<string, LiveDevice>();
  for (const d of live.devices) {
    const prev = by.get(d.serial);
    if (!prev || rank(d) < rank(prev)) by.set(d.serial, d);
  }
  return [...by.values()];
});
// Phones the browser sees but cannot report yet (busy or failing): show why.
const usbProblems = computed(() => usb.phones.filter((p) => p.state === "busy" || p.state === "error" || p.state === "connecting"));
const devicesById = computed(() => new Map((overview.devices ?? []).map((d) => [d.id, d])));
const unlinkedDevices = computed(() => (overview.devices ?? []).filter((d) => !d.serial));

const sourceText = (d: LiveDevice) =>
  d.source === "server" ? "Wi-Fi di casa" : d.source === "browser" ? "Questo browser (USB)" : `PC ${d.reporter}`;
const title = (d: LiveDevice) => d.name || d.model || "Telefono Android";
const used = (d: LiveDevice) =>
  d.storage_total && d.storage_free !== undefined ? Math.round(((d.storage_total - d.storage_free) / d.storage_total) * 100) : null;

async function link(d: LiveDevice) {
  error.value = "";
  try {
    await linkPhone(d.serial, choice.value[d.serial] || undefined);
  } catch (e) {
    error.value = errorText(e);
  }
}
</script>

<template>
  <section class="live">
    <div class="section-title">
      <h2>Connessi ora</h2>
      <button class="button ghost small" @click="emit('connect')"><Icon name="plus" :size="16" />Collega un telefono</button>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <div v-if="!phones.length && !usbProblems.length" class="panel body-sm live-empty">
      <span class="tile sm neutral"><Icon name="phone" :size="20" /></span>
      <span>
        Nessun telefono collegato in questo momento.
        <template v-if="live.wifi.available">I telefoni Android abbinati compaiono da soli quando sono sul Wi-Fi di casa con il debug wireless attivo.</template>
        Collegane uno con il cavo o abbinalo al Wi-Fi.
      </span>
    </div>
    <div class="live-grid">
      <article v-for="d in phones" :key="d.serial" class="panel live-card">
        <div class="live-head">
          <span class="tile sm"><Icon name="android" :size="20" /></span>
          <div class="live-who">
            <div class="title-md">{{ title(d) }}</div>
            <div class="body-sm">{{ [d.model !== title(d) ? d.model : "", d.os_version].filter(Boolean).join(" · ") }}</div>
          </div>
          <span class="badge live"><span class="dot" /><Icon :name="d.connection === 'usb' ? 'usb' : 'wifi'" :size="14" />{{ d.connection === "usb" ? "Cavo" : "Wi-Fi" }}</span>
        </div>

        <p v-if="d.state === 'unauthorized'" class="warn body-sm">
          Sblocca il telefono e tocca <b>Consenti</b> sulla richiesta di debug USB. Spunta "Consenti sempre da questo computer".
        </p>
        <p v-else-if="d.state === 'locked'" class="warn body-sm">Sblocca il telefono per leggerne i dati.</p>
        <template v-else>
          <div v-if="d.battery !== undefined" class="kv">
            <span>Batteria</span><b>{{ d.battery }}%<template v-if="d.charging"> · in carica</template></b>
          </div>
          <template v-if="d.storage_total">
            <div class="kv"><span>Memoria</span><span class="mono-md">{{ bytes(d.storage_total - (d.storage_free ?? 0)) }} di {{ bytes(d.storage_total) }}</span></div>
            <div class="bar thin"><span :style="{ width: (used(d) ?? 0) + '%' }" /></div>
          </template>
        </template>
        <div class="kv body-sm"><span>Rilevato da</span><span>{{ sourceText(d) }}</span></div>

        <div class="live-foot">
          <template v-if="d.device_id && devicesById.get(d.device_id)">
            <RouterLink class="link-strong" :to="`/archivio/${encodeURIComponent(devicesById.get(d.device_id)!.name)}`">Archivio</RouterLink>
            <RouterLink class="button small" :to="{ path: '/carica', query: { device: devicesById.get(d.device_id)!.name } }">Avvia backup</RouterLink>
          </template>
          <template v-else-if="d.state === 'ready'">
            <label class="sr-only" :for="`link-${d.serial}`">Dispositivo</label>
            <select :id="`link-${d.serial}`" v-model="choice[d.serial]">
              <option value="">Nuovo dispositivo</option>
              <option v-for="x in unlinkedDevices" :key="x.id" :value="x.id">{{ x.name }}</option>
            </select>
            <button class="small" @click="link(d)">Collega</button>
          </template>
        </div>
      </article>
      <article v-for="p in usbProblems" :key="p.usbSerial" class="panel live-card">
        <div class="live-head">
          <span class="tile sm neutral"><Icon name="usb" :size="20" /></span>
          <div class="live-who"><div class="title-md">{{ p.label }}</div><div class="body-sm">USB di questo computer</div></div>
        </div>
        <p class="body-sm" :class="p.state === 'connecting' ? 'muted' : 'warn'">{{ p.state === "connecting" ? "Connessione…" : p.message }}</p>
      </article>
    </div>
  </section>
</template>

<style scoped>
.live { margin-bottom: var(--gap-lg); }
.live-empty { display: flex; align-items: center; gap: var(--gap-md); }
.live-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(260px, 1fr)); gap: var(--gap-md); }
.live-card { display: flex; flex-direction: column; gap: var(--gap-sm); }
.live-head { display: flex; align-items: flex-start; gap: var(--gap-sm); }
.live-who { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.live-foot { display: flex; align-items: center; justify-content: space-between; gap: var(--gap-sm); margin-top: auto; padding-top: var(--gap-sm); border-top: 1px solid var(--outline-variant); }
.live-foot select { flex: 1; min-width: 0; margin: 0; }
.badge.live { display: inline-flex; align-items: center; gap: 4px; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }
</style>
