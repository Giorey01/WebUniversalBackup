<script setup lang="ts">
import { onMounted, ref } from "vue";
import { api, unwrap, errorText, type User } from "../api/client";
import { dateTime } from "../lib/format";
import { session } from "../lib/session";

const users = ref<User[]>([]);
const email = ref("");
const password = ref("");
const msg = ref("");
const error = ref("");

async function load() {
  users.value = (await unwrap(api.GET("/v1/users"))).users;
}
async function act(fn: () => Promise<unknown>, ok: string) {
  try {
    await fn();
    msg.value = ok;
    error.value = "";
    await load();
  } catch (e) {
    error.value = errorText(e);
    msg.value = "";
  }
}
const create = () =>
  act(async () => {
    await unwrap(api.POST("/v1/users", { body: { email: email.value, password: password.value } }));
    email.value = password.value = "";
  }, "Utente creato.");
const patch = (u: User, body: { disabled?: boolean; reset_totp?: boolean; password?: string }, ok: string) =>
  act(() => unwrap(api.PATCH("/v1/users/{id}", { params: { path: { id: u.id } }, body })), ok);
function resetPassword(u: User) {
  const pw = prompt(`Nuova password per ${u.email} (almeno 12 caratteri):`);
  if (pw) patch(u, { password: pw }, "Password impostata. Le sessioni dell'utente sono state chiuse.");
}
function remove(u: User) {
  if (confirm(`Eliminare ${u.email} e TUTTI i suoi backup? Non si può annullare.`))
    act(() => unwrap(api.DELETE("/v1/users/{id}", { params: { path: { id: u.id } } })), "Utente eliminato.");
}

onMounted(() => load().catch((e) => (error.value = errorText(e))));
</script>

<template>
  <h1>Utenti</h1>
  <p v-if="msg" class="ok">{{ msg }}</p>
  <p v-if="error" class="error">{{ error }}</p>
  <div v-for="u in users" :key="u.id" class="card">
    <div class="item-title">{{ u.email }}</div>
    <span v-if="u.is_admin" class="badge"> admin</span>
    <span v-if="u.disabled" class="badge error"> disattivato</span>
    <span v-if="u.totp_enabled" class="badge ok"> 2FA</span>
    <p class="muted">creato il {{ dateTime(u.created_at) }}</p>
    <div v-if="u.id !== session.user?.id" class="row">
      <button class="secondary" @click="patch(u, { disabled: !u.disabled }, u.disabled ? 'Riattivato.' : 'Disattivato.')">
        {{ u.disabled ? "Riattiva" : "Disattiva" }}
      </button>
      <button class="secondary" @click="resetPassword(u)">Imposta password</button>
      <button v-if="u.totp_enabled" class="secondary" @click="patch(u, { reset_totp: true }, '2FA azzerata.')">Azzera 2FA</button>
      <button class="danger" @click="remove(u)">Elimina</button>
    </div>
  </div>
  <section class="card">
    <h2>Nuovo utente</h2>
    <label>Email</label><input v-model="email" type="email" autocomplete="off" />
    <label>Password iniziale (almeno 12 caratteri)</label><input v-model="password" type="password" autocomplete="new-password" />
    <div class="row"><button @click="create">Crea</button></div>
  </section>
</template>
