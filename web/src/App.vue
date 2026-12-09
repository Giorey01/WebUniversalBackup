<script setup lang="ts">
import { useRouter } from "vue-router";
import { api } from "./api/client";
import { session } from "./lib/session";
import Icon from "./components/Icon.vue";

const router = useRouter();

async function logout() {
  await api.POST("/v1/auth/logout");
  session.user = null;
  router.push("/accedi");
}
</script>

<template>
  <header v-if="session.user" class="topbar">
    <div class="brand">
      <span class="brand-mark"><Icon name="shield" :size="20" /></span>
      <strong>WUB</strong>
    </div>
    <nav class="nav" aria-label="Navigazione principale">
      <RouterLink to="/carica"><Icon name="upload" />Carica</RouterLink>
      <RouterLink to="/backup"><Icon name="shield" />Backup</RouterLink>
      <RouterLink to="/lavori"><Icon name="activity" />Lavori</RouterLink>
      <RouterLink to="/account"><Icon name="user" />Account</RouterLink>
      <RouterLink v-if="session.user.is_admin" to="/utenti"><Icon name="users" />Utenti</RouterLink>
    </nav>
    <button class="link logout" @click="logout"><Icon name="logout" :size="18" />Esci</button>
  </header>
  <main>
    <RouterView />
  </main>
</template>
