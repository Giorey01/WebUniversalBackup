// Polls the job list: fast while something runs, slowly otherwise, and measures the
// transfer speed of the running job between polls. State is read-only for consumers.
import { computed, onBeforeUnmount, onMounted, readonly, shallowRef } from "vue";
import { api, unwrap, errorText, type Job } from "../api/client";
import { activeStatuses } from "./format";
import { refreshOverview } from "./overview";

export function useJobs(options: { limit?: number } = {}) {
  const { limit = 20 } = options;
  const jobs = shallowRef<Job[]>([]);
  const next = shallowRef<string | undefined>();
  const error = shallowRef("");
  const speed = shallowRef(0); // bytes per second, smoothed
  const active = computed(() => jobs.value.find((j) => activeStatuses.includes(j.status)) ?? null);
  let sample: { id: string; bytes: number; t: number } | null = null;
  let timer: number | undefined;
  let stopped = false;

  function measure() {
    const j = active.value;
    const b = j?.progress?.bytes_done ?? 0;
    const t = performance.now();
    if (j && sample?.id === j.id && b >= sample.bytes && t > sample.t) {
      const now = ((b - sample.bytes) * 1000) / (t - sample.t);
      speed.value = speed.value ? speed.value * 0.6 + now * 0.4 : now;
    } else if (sample?.id !== j?.id) {
      speed.value = 0;
    }
    sample = j ? { id: j.id, bytes: b, t } : null;
  }

  async function fetchPage(before?: string) {
    const wasActive = active.value?.id;
    try {
      const res = await unwrap(api.GET("/v1/jobs", { params: { query: { limit, before } } }));
      jobs.value = before ? [...jobs.value, ...res.jobs] : res.jobs;
      next.value = res.next_before;
      error.value = "";
    } catch (e) {
      error.value = errorText(e);
    }
    measure();
    // A job just ended: devices and space changed.
    if (wasActive && active.value?.id !== wasActive) refreshOverview().catch(() => {});
  }

  async function tick() {
    if (stopped) return;
    await fetchPage();
    if (!stopped) timer = window.setTimeout(tick, active.value ? 1500 : 10000);
  }

  const refresh = () => fetchPage();
  const loadOlder = () => (next.value ? fetchPage(next.value) : Promise.resolve());

  async function cancel(j: { id: string }) {
    try {
      await unwrap(api.POST("/v1/jobs/{id}/cancel", { params: { path: { id: j.id } } }));
      await refresh();
    } catch (e) {
      error.value = errorText(e);
    }
  }

  onMounted(tick);
  onBeforeUnmount(() => {
    stopped = true;
    clearTimeout(timer);
  });

  return {
    jobs: readonly(jobs),
    hasOlder: computed(() => !!next.value),
    error: readonly(error),
    speed: readonly(speed),
    active,
    refresh,
    loadOlder,
    cancel,
  };
}
