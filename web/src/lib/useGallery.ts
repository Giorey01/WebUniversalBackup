// Every photo and video of the user's devices and clouds, newest first, loaded
// a page at a time. While the server is still reading when photos were taken,
// the loaded part is fetched again now and then, so the order settles by itself.
import { onBeforeUnmount, readonly, shallowRef, toValue, watch, type MaybeRefOrGetter } from "vue";
import { api, unwrap, errorText, type Gallery, type GalleryMonth } from "../api/client";
import { kindOf, type FileItem } from "./fileItems";

export interface GalleryItem extends FileItem {
  device: string;
  /** When taken, else when last modified (ISO). */
  date: string;
  /** Where date comes from: the photo's metadata, its name, or the file's time. */
  dateSource: Gallery["items"][number]["date_source"];
}

const PAGE = 300;
const MAX = 1000; // the server's largest page

function toItem(i: Gallery["items"][number]): GalleryItem {
  const at = i.path.lastIndexOf("/");
  const name = i.path.slice(at + 1);
  return { device: i.device, path: i.path, name, dir: at < 0 ? "" : i.path.slice(0, at), kind: kindOf(name), size: i.size, mtime: i.modified_at, date: i.date, dateSource: i.date_source };
}

export function useGallery(device: MaybeRefOrGetter<string | undefined>, { pollMs = 6000 } = {}) {
  const items = shallowRef<GalleryItem[]>([]);
  const total = shallowRef(0);
  const months = shallowRef<GalleryMonth[]>([]);
  const reading = shallowRef(0);
  const pending = shallowRef(false);
  const loaded = shallowRef(false);
  const error = shallowRef("");
  let seq = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;

  async function fetchPage(offset: number, limit: number) {
    const d = toValue(device);
    return unwrap(api.GET("/v1/gallery", { params: { query: { device: d || undefined, offset, limit } } }));
  }

  function take(g: Gallery) {
    total.value = g.total;
    months.value = g.months;
    reading.value = g.reading;
    clearTimeout(timer);
    if (g.reading > 0) timer = setTimeout(refresh, pollMs);
  }

  /** Loads more, at least up to the item at index `upTo` when given. */
  async function loadMore(upTo = 0) {
    if (pending.value || (loaded.value && items.value.length >= total.value)) return;
    const mine = seq;
    pending.value = true;
    error.value = "";
    try {
      do {
        const limit = Math.min(MAX, Math.max(PAGE, upTo + 1 - items.value.length));
        const g = await fetchPage(items.value.length, limit);
        if (mine !== seq) return;
        items.value = [...items.value, ...g.items.map(toItem)];
        loaded.value = true;
        take(g);
        if (!g.items.length) break;
      } while (items.value.length <= upTo && items.value.length < total.value);
    } catch (e) {
      if (mine === seq) error.value = errorText(e);
    } finally {
      if (mine === seq) pending.value = false;
    }
  }

  /** Fetches the loaded part again: dates read meanwhile change the order. */
  async function refresh() {
    const mine = seq;
    try {
      const g = await fetchPage(0, Math.min(MAX, Math.max(PAGE, items.value.length)));
      if (mine !== seq) return;
      items.value = g.items.map(toItem);
      take(g);
    } catch {
      if (mine === seq) timer = setTimeout(refresh, pollMs * 2);
    }
  }

  function reset() {
    seq++;
    clearTimeout(timer);
    items.value = [];
    total.value = 0;
    months.value = [];
    reading.value = 0;
    loaded.value = false;
    pending.value = false;
    void loadMore();
  }

  function removed(device: string, path: string) {
    items.value = items.value.filter((i) => !(i.device === device && i.path === path));
    total.value = Math.max(0, total.value - 1);
  }

  watch(() => toValue(device), reset, { immediate: true });
  onBeforeUnmount(() => {
    seq++;
    clearTimeout(timer);
  });

  return {
    items: readonly(items),
    total: readonly(total),
    months: readonly(months),
    reading: readonly(reading),
    pending: readonly(pending),
    loaded: readonly(loaded),
    error: readonly(error),
    loadMore,
    reload: reset,
    removed,
  };
}
