<script setup lang="ts">
import { shallowRef, useTemplateRef } from "vue";
import { api, unwrap, errorText, type Device } from "../api/client";
import { refreshOverview } from "../lib/overview";

// Sets what the server cannot detect yet: platform, model and system version.
// The parent opens it with open(device); it saves and closes on its own.
const dialog = useTemplateRef<HTMLDialogElement>("dialog");
const device = shallowRef<Device | null>(null);
const platform = shallowRef<Device["platform"]>("unknown");
const model = shallowRef("");
const os = shallowRef("");
const error = shallowRef("");
const busy = shallowRef(false);

function open(d: Device) {
  device.value = d;
  platform.value = d.platform;
  model.value = d.model;
  os.value = d.os_version;
  error.value = "";
  dialog.value?.showModal();
}

async function save() {
  if (!device.value) return;
  busy.value = true;
  try {
    await unwrap(
      api.PATCH("/v1/devices/{id}", {
        params: { path: { id: device.value.id } },
        body: { platform: platform.value, model: model.value, os_version: os.value },
      }),
    );
    await refreshOverview();
    dialog.value?.close();
  } catch (e) {
    error.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

defineExpose({ open });
</script>

<template>
  <dialog ref="dialog" class="sheet" aria-labelledby="dev-title">
    <form @submit.prevent="save">
      <h2 id="dev-title" class="title-lg">{{ device?.name }}</h2>
      <p class="body-sm">Il nome resta fisso: identifica la cartella e i backup. Il rilevamento automatico compilerà questi campi da solo.</p>
      <label for="dev-platform">Sistema</label>
      <select id="dev-platform" v-model="platform">
        <option value="unknown">Non indicato</option>
        <option value="android">Android</option>
        <option value="ios">iOS (iPhone)</option>
        <option value="ipados">iPadOS (iPad)</option>
        <option value="browser">Altro / browser</option>
      </select>
      <label for="dev-model">Modello</label>
      <input id="dev-model" v-model="model" maxlength="64" placeholder="per esempio: Pixel 8, iPhone 15 Pro" />
      <label for="dev-os">Versione del sistema</label>
      <input id="dev-os" v-model="os" maxlength="64" placeholder="per esempio: Android 15, iOS 18.2" />
      <p v-if="error" class="error">{{ error }}</p>
      <div class="row">
        <button type="submit" :disabled="busy">Salva</button>
        <button type="button" class="outline" @click="dialog?.close()">Annulla</button>
      </div>
    </form>
  </dialog>
</template>

<style scoped>
.sheet {
  border: 1px solid var(--outline-variant); border-radius: var(--r-xl); padding: var(--gap-lg);
  width: min(440px, calc(100vw - 2rem)); background: var(--surface-lowest); color: var(--on-surface); box-shadow: var(--shadow);
}
.sheet::backdrop { background: rgba(24, 29, 25, 0.35); }
</style>
