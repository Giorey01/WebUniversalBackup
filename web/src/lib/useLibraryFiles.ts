// Loads a device's plain files page by page. A new device, category or search
// cancels the request in flight, so a slow old answer never replaces a newer one.
import { readonly, shallowRef, watch, type MaybeRefOrGetter, toValue } from "vue";
import { api, unwrap, errorText, ApiError, type LibraryFile } from "../api/client";

export interface FileFilter {
  device: string | undefined;
  category?: string;
  query?: string;
}

export function useLibraryFiles(filter: MaybeRefOrGetter<FileFilter>, options: { pageSize?: number } = {}) {
  const { pageSize = 100 } = options;
  const files = shallowRef<LibraryFile[]>([]);
  const total = shallowRef(0);
  const pending = shallowRef(false);
  const error = shallowRef("");
  let controller: AbortController | null = null;

  async function fetchPage(offset: number) {
    const f = toValue(filter);
    if (!f.device) return;
    controller?.abort();
    const mine = (controller = new AbortController());
    pending.value = true;
    error.value = "";
    try {
      const res = await unwrap(
        api.GET("/v1/library/{device}/files", {
          params: {
            path: { device: f.device },
            query: { q: f.query || undefined, category: (f.category || undefined) as LibraryFile["category"] | undefined, offset, limit: pageSize },
          },
          signal: mine.signal,
        }),
      );
      files.value = offset ? [...files.value, ...res.files] : res.files;
      total.value = res.total;
    } catch (e) {
      if (mine.signal.aborted) return;
      files.value = [];
      total.value = 0;
      // A device with only encrypted backups has no plain folder: that is just empty.
      if (!(e instanceof ApiError && e.status === 404)) error.value = errorText(e);
    } finally {
      if (controller === mine) pending.value = false;
    }
  }

  watch(
    () => ({ ...toValue(filter) }),
    (_f, _old, onCleanup) => {
      onCleanup(() => controller?.abort());
      fetchPage(0);
    },
    { immediate: true, deep: true },
  );

  return {
    files: readonly(files),
    total: readonly(total),
    pending: readonly(pending),
    error: readonly(error),
    /** Loads the first page again (after files were deleted). */
    reload: () => fetchPage(0),
    loadMore: () => (pending.value || files.value.length >= total.value ? Promise.resolve() : fetchPage(files.value.length)),
  };
}
