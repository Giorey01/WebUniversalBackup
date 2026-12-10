// Lists one folder of a device's plain copy. A new folder cancels the request
// in flight, so a slow old answer never replaces a newer one.
import { readonly, shallowRef, toValue, watch, type MaybeRefOrGetter } from "vue";
import { api, unwrap, errorText, ApiError } from "../api/client";
import { fromEntry, type FileItem } from "./fileItems";

export function useFolder(where: MaybeRefOrGetter<{ device?: string; path: string } | null>) {
  const items = shallowRef<FileItem[]>([]);
  const pending = shallowRef(false);
  const error = shallowRef("");
  const missing = shallowRef(false);
  let controller: AbortController | null = null;

  async function load() {
    const w = toValue(where);
    controller?.abort();
    if (!w?.device) {
      items.value = [];
      return;
    }
    const mine = (controller = new AbortController());
    pending.value = true;
    error.value = "";
    missing.value = false;
    try {
      const res = await unwrap(
        api.GET("/v1/library/{device}/tree", { params: { path: { device: w.device }, query: { path: "/" + w.path } }, signal: mine.signal }),
      );
      items.value = res.entries.filter((e) => e.type === "file" || e.type === "dir").map(fromEntry);
    } catch (e) {
      if (mine.signal.aborted) return;
      items.value = [];
      if (e instanceof ApiError && e.status === 404) missing.value = true;
      else error.value = errorText(e);
    } finally {
      if (controller === mine) pending.value = false;
    }
  }

  watch(() => JSON.stringify(toValue(where)), load, { immediate: true });

  return { items: readonly(items), pending: readonly(pending), error: readonly(error), missing: readonly(missing), reload: load };
}
