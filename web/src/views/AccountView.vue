<script setup lang="ts">
import { onMounted, ref } from "vue";
import QRCode from "qrcode";
import { api, unwrap, errorText, type APIToken, type Session } from "../api/client";
import { dateTime } from "../lib/format";
import { loadSession, session } from "../lib/session";
import { saveTheme, savedTheme, themes } from "../lib/theme";

const msg = ref("");
const error = ref("");
function done(text: string) {
  msg.value = text;
  error.value = "";
}
function fail(e: unknown) {
  error.value = errorText(e);
  msg.value = "";
}

// Theme (client only, kept in localStorage)
const theme = ref(savedTheme());

// Password
const currentPw = ref("");
const newPw = ref("");
async function changePassword() {
  try {
    await unwrap(api.PUT("/v1/me/password", { body: { current_password: currentPw.value, new_password: newPw.value } }));
    currentPw.value = newPw.value = "";
    done("Password cambiata. Le altre sessioni sono state chiuse.");
    loadSessions();
  } catch (e) {
    fail(e);
  }
}

// Two-factor authentication
const totp = ref<{ enabled: boolean; recovery_codes_left: number } | null>(null);
const setup = ref<{ secret: string; qr: string } | null>(null);
const totpPw = ref("");
const totpCode = ref("");
const recoveryCodes = ref<string[]>([]);

async function loadTOTP() {
  totp.value = await unwrap(api.GET("/v1/me/totp"));
}
async function beginTOTP() {
  try {
    const s = await unwrap(api.POST("/v1/me/totp", { body: { password: totpPw.value } }));
    setup.value = { secret: s.secret, qr: await QRCode.toDataURL(s.otpauth_url, { margin: 1, width: 220 }) };
    totpPw.value = "";
    done("");
  } catch (e) {
    fail(e);
  }
}
async function confirmTOTP() {
  try {
    const r = await unwrap(api.POST("/v1/me/totp/confirm", { body: { code: totpCode.value } }));
    recoveryCodes.value = r.recovery_codes;
    setup.value = null;
    totpCode.value = "";
    await Promise.all([loadTOTP(), loadSession()]);
    done("Autenticazione a due fattori attivata.");
  } catch (e) {
    fail(e);
  }
}
async function disableTOTP() {
  try {
    await unwrap(api.DELETE("/v1/me/totp", { body: { password: totpPw.value, totp_code: totpCode.value } }));
    totpPw.value = totpCode.value = "";
    await Promise.all([loadTOTP(), loadSession()]);
    done("Autenticazione a due fattori disattivata.");
  } catch (e) {
    fail(e);
  }
}

// Sessions
const sessions = ref<Session[]>([]);
async function loadSessions() {
  sessions.value = (await unwrap(api.GET("/v1/me/sessions"))).sessions;
}
async function endSession(id: string) {
  await unwrap(api.DELETE("/v1/me/sessions/{id}", { params: { path: { id } } }));
  loadSessions();
}

// API tokens
const tokens = ref<APIToken[]>([]);
const tokenName = ref("");
const newToken = ref("");
async function loadTokens() {
  tokens.value = (await unwrap(api.GET("/v1/tokens"))).tokens;
}
async function createToken() {
  try {
    const t = await unwrap(api.POST("/v1/tokens", { body: { name: tokenName.value } }));
    newToken.value = t.token;
    tokenName.value = "";
    loadTokens();
  } catch (e) {
    fail(e);
  }
}
async function revokeToken(id: string) {
  await unwrap(api.DELETE("/v1/tokens/{id}", { params: { path: { id } } }));
  loadTokens();
}

onMounted(() => {
  loadTOTP().catch(fail);
  loadSessions().catch(fail);
  loadTokens().catch(() => {}); // blocked until 2FA is on, when the server requires it
});
</script>

<template>
  <h1>Account</h1>
  <p class="muted">{{ session.user?.email }}</p>
  <p v-if="msg" class="ok">{{ msg }}</p>
  <p v-if="error" class="error">{{ error }}</p>

  <section class="card">
    <h2>Tema</h2>
    <p class="muted">Scegli i colori dell'app. Si salva su questo dispositivo; con il tema scuro del sistema resta il verde.</p>
    <fieldset class="theme-grid">
      <legend class="sr-only">Tema dei colori</legend>
      <label v-for="t in themes" :key="t.id" class="theme-option">
        <input v-model="theme" type="radio" name="theme" :value="t.id" @change="saveTheme(t.id)" />
        <span class="swatch" :style="{ background: t.swatch }"><span class="dot" :style="{ background: t.soft }" /></span>
        <span><strong>{{ t.label }}</strong><br /><span class="muted">{{ t.hint }}</span></span>
      </label>
    </fieldset>
  </section>

  <section class="card">
    <h2>Autenticazione a due fattori</h2>
    <template v-if="recoveryCodes.length">
      <p><strong>Salva questi codici di recupero</strong> (stampali o mettili nel gestore di password). Ognuno ti fa entrare
        una volta se perdi il telefono. Non li vedrai più.</p>
      <p class="code">{{ recoveryCodes.join("  ") }}</p>
      <button class="secondary" @click="recoveryCodes = []">Li ho salvati</button>
    </template>
    <template v-else-if="totp?.enabled">
      <p class="ok">Attiva. Codici di recupero rimasti: {{ totp.recovery_codes_left }}.</p>
      <details class="plain-details">
        <summary>Disattiva</summary>
        <label>Password</label><input v-model="totpPw" type="password" autocomplete="current-password" />
        <label>Codice dell'app</label><input v-model="totpCode" inputmode="numeric" autocomplete="one-time-code" />
        <div class="row"><button class="danger" @click="disableTOTP">Disattiva</button></div>
      </details>
    </template>
    <template v-else-if="setup">
      <p>Inquadra il QR con l'app di autenticazione (Aegis, Google Authenticator, 1Password…), poi scrivi il codice che mostra.</p>
      <img :src="setup.qr" alt="Codice QR per l'app di autenticazione" width="220" height="220" />
      <p class="muted">Oppure inserisci a mano: <span class="code">{{ setup.secret }}</span></p>
      <label>Codice</label><input v-model="totpCode" inputmode="numeric" autocomplete="one-time-code" />
      <div class="row"><button @click="confirmTOTP">Attiva</button></div>
    </template>
    <template v-else>
      <p class="muted">Per entrare servirà anche un codice dal telefono. Consigliata.</p>
      <label>Password</label><input v-model="totpPw" type="password" autocomplete="current-password" />
      <div class="row"><button @click="beginTOTP">Configura</button></div>
    </template>
  </section>

  <section class="card">
    <h2>Cambia password</h2>
    <label>Password attuale</label><input v-model="currentPw" type="password" autocomplete="current-password" />
    <label>Nuova password (almeno 12 caratteri)</label><input v-model="newPw" type="password" autocomplete="new-password" />
    <div class="row"><button @click="changePassword">Cambia</button></div>
  </section>

  <section class="card">
    <h2>Sessioni aperte</h2>
    <ul class="plain">
      <li v-for="s in sessions" :key="s.id" class="row spread">
        <span>Accesso del {{ dateTime(s.created_at) }}<span v-if="s.current" class="ok"> · questa</span>
          <br /><span class="muted">ultimo uso {{ dateTime(s.last_used_at) || "—" }}</span></span>
        <button v-if="!s.current" class="danger" @click="endSession(s.id)">Chiudi</button>
      </li>
    </ul>
  </section>

  <section class="card">
    <h2>Token API</h2>
    <p class="muted">Per script e per l'agente desktop. Il token si vede una volta sola.</p>
    <p v-if="newToken" class="code">{{ newToken }}</p>
    <ul class="plain">
      <li v-for="t in tokens" :key="t.id" class="row spread">
        <span>{{ t.name }}<br /><span class="muted">ultimo uso {{ dateTime(t.last_used_at) || "mai" }}</span></span>
        <button class="danger" @click="revokeToken(t.id)">Revoca</button>
      </li>
    </ul>
    <label>Nome</label><input v-model="tokenName" placeholder="per esempio: portatile" />
    <div class="row"><button @click="createToken">Crea token</button></div>
  </section>
</template>
