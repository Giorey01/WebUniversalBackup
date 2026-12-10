<script setup lang="ts">
import { computed, shallowRef } from "vue";
import { saveTheme, savedTheme, themes } from "../lib/theme";
import { session } from "../lib/session";
import { overview } from "../lib/overview";
import { bytes } from "../lib/format";
import Icon from "../components/Icon.vue";
import CloudAppsPanel from "../components/CloudAppsPanel.vue";

const theme = shallowRef(savedTheme());
const active = computed(() => themes.find((t) => t.id === theme.value)!);
const disk = computed(() => {
  const s = overview.storage;
  if (!s?.disk_total) return null;
  const used = s.disk_total - s.disk_free;
  return { used, total: s.disk_total, pct: Math.round((used / s.disk_total) * 100) };
});
</script>

<template>
  <header class="page-head">
    <div>
      <h1>Impostazioni e Temi Pastello</h1>
      <p>I colori della dashboard, i servizi collegati e le regole dei backup.</p>
    </div>
    <div class="page-actions">
      <RouterLink to="/account" class="button"><Icon name="user" :size="18" />Account e sicurezza</RouterLink>
    </div>
  </header>

  <div class="stack">
    <section class="panel">
      <div class="panel-head">
        <div>
          <h2>Palette Colori Pastello</h2>
          <p>Tocca una tonalità per applicarla subito. Si ricorda su questo dispositivo; con il tema scuro del sistema resta il verde.</p>
        </div>
        <span class="badge">Attivo: {{ active.label }}</span>
      </div>
      <fieldset class="palette-grid">
        <legend class="sr-only">Tema dei colori</legend>
        <label v-for="t in themes" :key="t.id" class="palette-opt">
          <input v-model="theme" type="radio" name="theme" :value="t.id" @change="saveTheme(t.id)" />
          <span class="palette-top">
            <span class="title-md">{{ t.label }}</span>
            <span class="dots" aria-hidden="true">
              <i :style="{ background: t.light }" /><i :style="{ background: t.soft }" /><i :style="{ background: t.swatch }" />
            </span>
          </span>
          <span class="body-sm">{{ t.hint }}</span>
        </label>
      </fieldset>
      <div class="preview-box">
        <div class="kv"><span class="label-md strong">Anteprima barra di avanzamento</span><span class="mono-md">74% · 42,6 MB/s</span></div>
        <div class="bar thin"><span class="preview-fill" /></div>
      </div>
    </section>

    <div class="two-col">
      <section class="panel">
        <div class="panel-head"><h2>Servizi Cloud Collegati</h2></div>
        <div class="rule">
          <div class="dev-head"><Icon name="cloud" class="accent" /><div class="who"><div class="title-md">iCloud Foto e Drive</div><div class="body-sm">Lettura della libreria foto dal server</div></div></div>
          <span class="badge soon">In arrivo</span>
        </div>
        <div class="rule">
          <div class="dev-head"><Icon name="image" class="accent" /><div class="who"><div class="title-md">Google Foto e Drive</div><div class="body-sm">Copia di foto e documenti di Google</div></div></div>
          <span class="badge soon">In arrivo</span>
        </div>
        <div class="row"><button class="ghost" disabled><Icon name="plus" :size="16" />Collega un account cloud</button></div>
      </section>

      <section class="panel">
        <div class="panel-head"><h2>Regole di Backup e Archiviazione</h2></div>
        <div class="rule">
          <div><div class="title-md">Qualità originale (HEIC, RAW, 4K)</div><div class="body-sm">I file arrivano e restano identici: niente ricompressione, con checksum SHA-256.</div></div>
          <Icon name="checkCircle" class="rule-check" :size="24" />
        </div>
        <div class="rule">
          <div><div class="title-md">Copia semplice o cifrata</div><div class="body-sm">Si sceglie a ogni backup. Le copie semplici non cancellano mai niente e tengono le versioni vecchie.</div></div>
          <Icon name="checkCircle" class="rule-check" :size="24" />
        </div>
        <div class="rule">
          <div><div class="title-md">Backup automatico appena il telefono è in Wi-Fi</div><div class="body-sm">Android con debug wireless, riconosciuto dal server.</div></div>
          <span class="badge soon">In arrivo</span>
        </div>
        <div class="rule">
          <div><div class="title-md">Telefono collegato con il cavo</div><div class="body-sm">Rilevamento immediato tramite l'agente sul PC o WebUSB (Chrome/Edge).</div></div>
          <span class="badge soon">In arrivo</span>
        </div>
      </section>
    </div>

    <section v-if="session.user?.is_admin && disk" class="panel">
      <div class="panel-head">
        <div>
          <h2>Disco del server</h2>
          <p>Tutto ciò che c'è sul disco che ospita i backup, anche file che non sono backup (altri programmi, sistema).</p>
        </div>
        <span class="mono-md">{{ bytes(disk.used) }} / {{ bytes(disk.total) }}</span>
      </div>
      <div class="bar"><span :style="{ width: disk.pct + '%' }" /></div>
      <p class="body-sm">{{ disk.pct }}% occupato · {{ bytes(disk.total - disk.used) }} liberi</p>
    </section>

    <CloudAppsPanel v-if="session.user?.is_admin" />

    <section class="panel">
      <div class="panel-head"><div><h2>Account</h2><p>{{ session.user?.email }}</p></div></div>
      <div class="row flush">
        <RouterLink to="/account" class="button outline"><Icon name="lock" :size="18" />Password, due fattori e sessioni</RouterLink>
        <RouterLink v-if="session.user?.is_admin" to="/utenti" class="button outline"><Icon name="users" :size="18" />Gestisci utenti</RouterLink>
      </div>
    </section>
  </div>
</template>

<style scoped>
.palette-grid { display: grid; gap: var(--gap-md); grid-template-columns: repeat(auto-fill, minmax(240px, 1fr)); border: 0; padding: 0; margin: 0; }
.palette-opt {
  position: relative; display: flex; flex-direction: column; gap: 6px; margin: 0; padding: var(--gap-md); border-radius: var(--r-lg);
  border: 1px solid var(--outline-variant); background: var(--surface-lowest); cursor: pointer; color: var(--on-surface); font-weight: 400;
}
.palette-opt:has(input:checked) { border: 2px solid var(--primary); padding: calc(var(--gap-md) - 1px); background: var(--surface-low); }
.palette-opt:has(input:focus-visible) { outline: 3px solid var(--primary); outline-offset: 2px; }
.palette-opt input { position: absolute; opacity: 0; width: 1px; height: 1px; min-height: 0; }
.palette-top { display: flex; justify-content: space-between; align-items: center; gap: var(--gap-sm); }
.dots { display: inline-flex; gap: 4px; }
.dots i { width: 16px; height: 16px; border-radius: 50%; border: 1px solid rgba(0, 0, 0, 0.12); display: block; }
.preview-box { margin-top: var(--gap-md); padding: var(--gap-md); border-radius: var(--r-lg); background: var(--surface-low); border: 1px solid var(--outline-variant); }
.preview-fill { width: 74%; }
.rule { display: flex; align-items: center; justify-content: space-between; gap: var(--gap-md); padding: var(--gap-md); border-radius: var(--r-lg); background: var(--surface-low); }
.rule + .rule { margin-top: var(--gap-sm); }
.rule-check { color: var(--primary); flex: none; }
.two-col { display: grid; gap: var(--gap-lg); align-items: start; }
@media (min-width: 1024px) { .two-col { grid-template-columns: minmax(0, 1fr) minmax(0, 1.3fr); } }
</style>
