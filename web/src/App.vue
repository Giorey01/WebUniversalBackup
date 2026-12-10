<script setup lang="ts">
import { computed, shallowRef, watch } from "vue";
import { useRouter } from "vue-router";
import { session, signOut } from "./lib/session";
import { overview, refreshOverview } from "./lib/overview";
import { startLive, stopLive } from "./lib/live";
import { startUsb, stopUsb } from "./lib/usbPhones";
import { bytes } from "./lib/format";
import Icon from "./components/Icon.vue";

const router = useRouter();

const logoutError = shallowRef("");
const loggingOut = shallowRef(false);

// Signed out only when the server confirms; otherwise say why and keep the session.
async function logout() {
  if (loggingOut.value) return;
  loggingOut.value = true;
  logoutError.value = "";
  try {
    const failed = await signOut();
    if (failed) logoutError.value = failed;
    else router.push("/accedi");
  } finally {
    loggingOut.value = false;
  }
}

// Space on the backup disk, shown at the bottom of the sidebar.
const disk = computed(() => {
  const s = overview.storage;
  if (!s || !s.disk_total) return null;
  // Share of the space backups can use (theirs plus what is free), not of the whole disk.
  const room = s.used_by_you + s.disk_free;
  return { used: s.used_by_you, free: s.disk_free, pct: room ? Math.max(s.used_by_you ? 1 : 0, Math.round((s.used_by_you / room) * 100)) : 0 };
});

watch(
  () => session.user?.id,
  (id) => {
    if (id) {
      refreshOverview().catch(() => {});
      startLive();
      void startUsb(); // only phones this site was allowed before: never prompts
    } else {
      stopLive();
      void stopUsb();
    }
  },
  { immediate: true },
);
</script>

<template>
  <main v-if="!session.user" class="content"><RouterView /></main>
  <div v-else class="shell">
    <aside class="sidebar">
      <div class="brand-top">
        <RouterLink to="/" class="brand brand-link">
          <span class="brand-mark"><Icon name="cloud" :size="22" /></span>
          <span>
            <span class="brand-name">WebUniversalBackup</span>
            <span class="brand-sub">Backup Famiglia <span class="pill-mono">WUB</span></span>
          </span>
        </RouterLink>
        <button class="outline logout-top" :disabled="loggingOut" @click="logout"><Icon name="logout" :size="16" />Esci</button>
      </div>
      <nav class="nav" aria-label="Navigazione principale">
        <RouterLink to="/" class="home" exact-active-class="exact-active"><Icon name="dashboard" />Panoramica</RouterLink>
        <RouterLink to="/attivita"><Icon name="chart" />Avanzamento e Log</RouterLink>
        <RouterLink to="/archivio"><Icon name="folderOpen" />Archivio Cellulare</RouterLink>
        <RouterLink to="/media"><Icon name="image" />Media e Foto</RouterLink>
        <RouterLink to="/cloud"><Icon name="cloud" />Servizi Cloud</RouterLink>
        <RouterLink to="/impostazioni"><Icon name="palette" />Impostazioni</RouterLink>
      </nav>
      <div class="nav-foot">
        <RouterLink to="/account"><Icon name="user" />{{ session.user.email }}</RouterLink>
        <RouterLink v-if="session.user.is_admin" to="/utenti"><Icon name="users" />Utenti</RouterLink>
        <button :disabled="loggingOut" @click="logout"><Icon name="logout" />Esci</button>
      </div>
      <p v-if="logoutError" class="error body-sm logout-error" role="alert">{{ logoutError }}</p>
      <div v-if="disk" class="storage-mini">
        <div class="kv"><span class="label-md strong">I tuoi backup</span><span class="mono-md accent">{{ bytes(disk.used) }}</span></div>
        <div class="bar thin" :title="`I backup occupano il ${disk.pct}% dello spazio a disposizione`"><span :style="{ width: disk.pct + '%' }" /></div>
        <span class="body-sm">{{ bytes(disk.free) }} liberi sul disco</span>
      </div>
    </aside>
    <main class="content">
      <div v-if="session.mfaRequired" class="panel mfa-banner" role="alert">
        <p>Questo server richiede l'autenticazione a due fattori. Finché non la attivi puoi usare solo la pagina Account.</p>
        <RouterLink to="/account" class="button small">Configura autenticazione a due fattori</RouterLink>
      </div>
      <RouterView />
    </main>
  </div>
</template>

<style scoped>
.mfa-banner {
  display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: var(--gap-md);
  margin-bottom: var(--gap-md); background: var(--warning-container); color: var(--warning); border-color: transparent;
}
.mfa-banner p { margin: 0; }
.logout-error { margin: var(--gap-sm) 0 0; }
</style>
