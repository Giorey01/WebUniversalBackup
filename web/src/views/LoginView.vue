<script setup lang="ts">
import { ref } from "vue";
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
  <div class="center card">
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
