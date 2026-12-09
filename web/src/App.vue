<script setup lang="ts">
import { computed, watch } from "vue";
import { useRouter } from "vue-router";
import { api } from "./api/client";
import { session } from "./lib/session";
import { overview, refreshOverview } from "./lib/overview";
import { bytes } from "./lib/format";
import Icon from "./components/Icon.vue";

const router = useRouter();

async function logout() {
  await api.POST("/v1/auth/logout");
  session.user = null;
  router.push("/accedi");
}

// Space on the backup disk, shown at the bottom of the sidebar.
const disk = computed(() => {
  const s = overview.storage;
  if (!s || !s.disk_total) return null;
  const used = s.disk_total - s.disk_free;
  return { used, total: s.disk_total, pct: Math.round((used / s.disk_total) * 100) };
});

watch(
  () => session.user?.id,
  (id) => {
    if (id) refreshOverview().catch(() => {});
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
        <button class="outline logout-top" @click="logout"><Icon name="logout" :size="16" />Esci</button>
      </div>
      <nav class="nav" aria-label="Navigazione principale">
        <RouterLink to="/" class="home" exact-active-class="exact-active"><Icon name="dashboard" />Panoramica</RouterLink>
        <RouterLink to="/attivita"><Icon name="chart" />Avanzamento e Log</RouterLink>
        <RouterLink to="/archivio"><Icon name="folderOpen" />Archivio Cellulare</RouterLink>
        <RouterLink to="/media"><Icon name="image" />Media e Foto</RouterLink>
        <RouterLink to="/impostazioni"><Icon name="palette" />Impostazioni</RouterLink>
      </nav>
      <div class="nav-foot">
        <RouterLink to="/account"><Icon name="user" />{{ session.user.email }}</RouterLink>
        <RouterLink v-if="session.user.is_admin" to="/utenti"><Icon name="users" />Utenti</RouterLink>
        <button @click="logout"><Icon name="logout" />Esci</button>
      </div>
      <div v-if="disk" class="storage-mini">
        <div class="kv"><span class="label-md strong">Spazio Totale</span><span class="mono-md accent">{{ disk.pct }}%</span></div>
        <div class="bar thin"><span :style="{ width: disk.pct + '%' }" /></div>
        <span class="body-sm">{{ bytes(disk.used) }} di {{ bytes(disk.total) }}</span>
      </div>
    </aside>
    <main class="content">
      <RouterView />
    </main>
  </div>
</template>
