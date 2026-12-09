<script setup lang="ts">
import { useRouter } from "vue-router";
import { api } from "./api/client";
import { session } from "./lib/session";

const router = useRouter();

async function logout() {
  await api.POST("/v1/auth/logout");
  session.user = null;
  router.push("/accedi");
}
</script>

<template>
  <header v-if="session.user" class="topbar">
    <strong class="brand">WUB</strong>
    <nav>
      <RouterLink to="/carica">Carica</RouterLink>
      <RouterLink to="/backup">Backup</RouterLink>
      <RouterLink to="/lavori">Lavori</RouterLink>
      <RouterLink to="/account">Account</RouterLink>
      <RouterLink v-if="session.user.is_admin" to="/utenti">Utenti</RouterLink>
    </nav>
    <button class="link" @click="logout">Esci</button>
  </header>
  <main>
    <RouterView />
  </main>
</template>
