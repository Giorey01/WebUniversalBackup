<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { api, unwrap, errorText, ApiError } from "../api/client";
import { session } from "../lib/session";

const route = useRoute();
const router = useRouter();
const email = ref("");
const password = ref("");
const code = ref("");
const useRecovery = ref(false);
const needCode = ref(false);
const error = ref("");
const busy = ref(false);
// A fresh server has no users: the first person to open it creates the administrator.
const setup = ref(false);
const password2 = ref("");

onMounted(async () => {
  try {
    setup.value = (await unwrap(api.GET("/v1/setup"))).needs_setup;
  } catch {
    /* show the normal sign-in */
  }
});

async function createAdmin() {
  error.value = "";
  if (password.value !== password2.value) {
    error.value = "Le due password non coincidono.";
    return;
  }
  busy.value = true;
  try {
    const res = await unwrap(api.POST("/v1/setup", { body: { email: email.value, password: password.value } }));
    session.user = res.user;
    router.replace("/");
  } catch (e) {
    if (e instanceof ApiError && e.code === "already_set_up") setup.value = false;
    error.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

async function submit() {
  error.value = "";
  busy.value = true;
  try {
    const body: { email: string; password: string; totp_code?: string; recovery_code?: string } = {
      email: email.value,
      password: password.value,
    };
    if (needCode.value) {
      if (useRecovery.value) body.recovery_code = code.value;
      else body.totp_code = code.value;
    }
    const res = await unwrap(api.POST("/v1/auth/login", { body }));
    session.user = res.user;
    router.replace((route.query.next as string) || "/");
  } catch (e) {
    if (e instanceof ApiError && e.code === "mfa_required") {
      needCode.value = true; // the password was right: ask for the second factor
    } else {
      error.value = errorText(e);
    }
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div v-if="setup" class="center card">
    <h1>Benvenuto</h1>
    <p class="muted">Questo server è nuovo. Crea l'account amministratore: potrai poi aggiungere altri utenti.</p>
    <form @submit.prevent="createAdmin">
      <label for="semail">Email</label>
      <input id="semail" v-model="email" type="email" autocomplete="username" required />
      <label for="spw">Password (almeno 12 caratteri)</label>
      <input id="spw" v-model="password" type="password" autocomplete="new-password" minlength="12" required />
      <label for="spw2">Ripeti la password</label>
      <input id="spw2" v-model="password2" type="password" autocomplete="new-password" required />
      <p v-if="error" class="error">{{ error }}</p>
      <div class="row"><button type="submit" :disabled="busy">Crea e accedi</button></div>
    </form>
  </div>
  <div v-else class="center card">
    <h1>Accedi</h1>
    <form @submit.prevent="submit">
      <template v-if="!needCode">
        <label for="email">Email</label>
        <input id="email" v-model="email" type="email" autocomplete="username" required />
        <label for="pw">Password</label>
        <input id="pw" v-model="password" type="password" autocomplete="current-password" required />
      </template>
      <template v-else>
        <label for="code">{{ useRecovery ? "Codice di recupero" : "Codice dell'app di autenticazione" }}</label>
        <input
          id="code"
          v-model="code"
          :inputmode="useRecovery ? 'text' : 'numeric'"
          autocomplete="one-time-code"
          required
          autofocus
        />
        <p class="muted">
          <button type="button" class="link" @click="useRecovery = !useRecovery; code = ''">
            {{ useRecovery ? "Usa il codice dell'app" : "Ho perso il telefono: usa un codice di recupero" }}
          </button>
        </p>
      </template>
      <p v-if="error" class="error">{{ error }}</p>
      <div class="row">
        <button type="submit" :disabled="busy">{{ needCode ? "Verifica" : "Accedi" }}</button>
      </div>
    </form>
  </div>
</template>
