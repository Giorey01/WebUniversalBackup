import { afterEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createMemoryHistory, createRouter } from "vue-router";
import { fake } from "../test/fakeApi";
import { settle, user } from "../test/mountApp";
import { setUser } from "../lib/session";
import { refreshLive } from "../lib/live";
import { refreshOverview } from "../lib/overview";
import { usb, type UsbPhone } from "../lib/usbPhones";
import type { Device } from "../api/client";
import type { PhoneEntry, Placed } from "../lib/phoneSections";
import type { FileSource } from "../lib/uploader";
import { lastRun } from "../lib/lastRun";
import LivePhones from "./LivePhones.vue";
import PhoneBackupDialog from "./PhoneBackupDialog.vue";

const t = Date.UTC(2026, 2, 15, 12) / 1000;
const entry = (path: string, size = 5, mtime = t): PhoneEntry => ({ path, size, mtime });
const router = () => createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { template: "<div />" } }] });

function ensureDialogPolyfill() {
  HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) {
    this.open = true;
  };
  HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) {
    this.open = false;
    this.dispatchEvent(new Event("close"));
  };
}

function makeDevice(extra: Partial<Device> = {}): Device {
  return {
    id: "dev1",
    name: "Pixel di Giulia",
    platform: "android",
    model: "Pixel 8",
    os_version: "Android 15",
    created_at: "2026-01-01T00:00:00Z",
    plain_files: 10,
    plain_bytes: 5000,
    snapshots: 0,
    snapshot_bytes: 0,
    categories: [],
    serial: "SER1",
    backup_prefs: { sections: ["photos", "documents"], mode: "plain", photos: "album" },
    ...extra,
  };
}

function makeUsbPhone(entries: PhoneEntry[]): UsbPhone {
  return {
    usbSerial: "USB1",
    label: "Pixel 8",
    state: "ready",
    info: {
      serial: "SER1",
      platform: "android",
      name: "Pixel di Giulia",
      model: "Pixel 8",
      os_version: "Android 15",
      connection: "usb",
      state: "ready",
    },
    scan: { entries, at: 1000 },
  };
}

afterEach(() => {
  usb.phones = [];
});

describe("smart phone backup UI", () => {
  it("shows the proposal on LivePhones for a scanned browser-USB phone and opens the dialog", async () => {
    ensureDialogPolyfill();
    setUser(user("u1"));
    const dev = makeDevice();
    usb.phones = [makeUsbPhone([entry("DCIM/Camera/IMG_1.jpg", 2048), entry("Documents/nota.pdf", 1024)])];

    fake.on("GET", "/v1/live", () => ({
      status: 200,
      body: {
        devices: [{
          serial: "SER1", platform: "android", name: "Pixel di Giulia", model: "Pixel 8", os_version: "Android 15",
          connection: "usb", state: "ready", source: "browser", reporter: "Questo browser", device_id: "dev1", seen_at: "2026-12-09T10:00:00Z",
        }],
        reporters: [],
        wifi: { available: false },
      },
    }));
    fake.on("GET", "/v1/devices", () => ({ status: 200, body: { devices: [dev] } }));
    fake.on("GET", "/v1/storage", () => ({ status: 200, body: { disk_total: 1, disk_free: 1, used_by_you: 0, categories: [], devices: [] } }));
    fake.on("POST", "/v1/library/{device}/plan", (req) => ({
      status: 200,
      body: { files: req.body.files.map((f: { path: string }) => ({ path: f.path, action: "new" })), summary: {} },
    }));

    await refreshOverview();
    await refreshLive();

    const w = mount(LivePhones, { global: { plugins: [router()] }, attachTo: document.body });
    await settle();

    expect(w.text()).toContain("Da salvare: 1 foto/video, 1 documento · 3.0 KB");
    const btn = w.findAll("button").find((b) => b.text() === "Avvia backup")!;
    expect(btn.attributes("disabled")).toBeUndefined();
    await btn.trigger("click");
    await flushPromises();
    expect(w.text()).toContain("Che backup vuoi fare?");
    w.unmount();
  });

  it("warns on photo layout change in plain mode, simulates paths, saves prefs and runs backup", async () => {
    ensureDialogPolyfill();
    setUser(user("u2"));
    const dev = makeDevice();
    const u = makeUsbPhone([
      entry("DCIM/Camera/IMG_1.jpg", 5),
      entry("DCIM/Camera/old.jpg", 5),
      entry("Documents/nota.pdf", 4),
    ]);

    fake.on("GET", "/v1/devices", () => ({ status: 200, body: { devices: [dev] } }));
    fake.on("GET", "/v1/storage", () => ({ status: 200, body: { disk_total: 1, disk_free: 1, used_by_you: 0, categories: [], devices: [] } }));
    fake.on("PATCH", "/v1/devices/{id}", () => ({ status: 200, body: dev }));
    fake.on("POST", "/v1/library/{device}/plan", (req) => ({
      status: 200,
      body: {
        files: req.body.files.map((f: { path: string }) => ({
          path: f.path,
          action: f.path === "Foto/Fotocamera/old.jpg" ? "unchanged" : "new",
        })),
        summary: {},
      },
    }));

    const sourceFactory = async () => (p: Placed): FileSource => {
      const content = p.size === 5 ? "12345" : "1234";
      const blob = new Blob([content]);
      return { size: blob.size, lastModified: p.mtime * 1000, slice: (a, b) => blob.slice(a, b) };
    };

    const w = mount(PhoneBackupDialog, { props: { sourceFactory }, global: { plugins: [router()] }, attachTo: document.body });
    (w.vm as unknown as { open: (target: unknown) => void }).open({ device: dev, usbPhone: u });
    await settle();

    // Pre-filled with saved prefs (album, plain)
    expect(w.text()).toContain("Da copiare: 2 file (9 B)");

    // Simulate without uploading
    await w.findAll("button").find((b) => b.text() === "Simula")!.trigger("click");
    expect(w.text()).toContain("Simulazione: nulla è stato copiato");
    expect(w.text()).toContain("Foto/Fotocamera/IMG_1.jpg");
    expect(w.text()).toContain("Documenti/nota.pdf");
    expect(fake.uploads.size).toBe(0);

    // Switching photo layout to date warns about double space in plain mode and updates paths
    await w.find('input[type="radio"][value="date"]').setValue(true);
    await settle();
    expect(w.text()).toContain("occupano il doppio dello spazio");
    expect(w.text()).toContain("Foto/2026/03/IMG_1.jpg");

    // Switch back to album and start backup
    await w.find('input[type="radio"][value="album"]').setValue(true);
    await settle();

    await w.findAll("button").find((b) => b.text().includes("Avvia backup"))!.trigger("click");
    await settle();

    // Preferences saved, only 2 missing files uploaded, job committed
    expect(fake.callsTo("/v1/devices/dev1", "PATCH")[0].body).toEqual({
      backup_prefs: { sections: ["photos", "documents"], mode: "plain", photos: "album" },
    });
    const uploaded = [...fake.uploads.values()][0];
    expect(uploaded.files.map((f) => f.path).sort()).toEqual(["Documenti/nota.pdf", "Foto/Fotocamera/IMG_1.jpg"]);
    expect(uploaded.status).toBe("committed");

    // Finish the server job and verify final state
    const jobId = uploaded.job_id!;
    fake.finishJob(jobId, true);
    await settle();
    expect(w.text()).toContain("Completato");
    expect(w.text()).toContain("Apri archivio");
    expect(w.emitted("done")).toHaveLength(1);

    w.unmount();
  });

  it("pauses for review when a file fails to read from the phone instead of committing silently", async () => {
    ensureDialogPolyfill();
    setUser(user("u3"));
    const dev = makeDevice();
    const u = makeUsbPhone([entry("DCIM/Camera/ok.jpg", 5), entry("DCIM/Camera/bad.jpg", 5)]);

    fake.on("GET", "/v1/devices", () => ({ status: 200, body: { devices: [dev] } }));
    fake.on("GET", "/v1/storage", () => ({ status: 200, body: { disk_total: 1, disk_free: 1, used_by_you: 0, categories: [], devices: [] } }));
    fake.on("PATCH", "/v1/devices/{id}", () => ({ status: 200, body: dev }));
    fake.on("POST", "/v1/library/{device}/plan", (req) => ({
      status: 200,
      body: { files: req.body.files.map((f: { path: string }) => ({ path: f.path, action: "new" })), summary: {} },
    }));

    const sourceFactory = async () => (p: Placed): FileSource => ({
      size: p.size,
      lastModified: p.mtime * 1000,
      slice: async (a, b) => {
        if (p.path.endsWith("bad.jpg")) throw new Error("lettura interrotta");
        return new Blob(["12345"]).slice(a, b);
      },
    });

    const w = mount(PhoneBackupDialog, { props: { sourceFactory }, global: { plugins: [router()] }, attachTo: document.body });
    (w.vm as unknown as { open: (target: unknown) => void }).open({ device: dev, usbPhone: u });
    await settle();

    await w.findAll("button").find((b) => b.text().includes("Avvia backup"))!.trigger("click");
    await settle();

    expect(w.text()).toContain("1 file copiati.");
    expect(w.text()).toContain("1 con errore.");
    expect(w.text()).toContain("lettura interrotta");
    expect([...fake.uploads.values()][0].status).toBe("open"); // not committed yet
    // The dashboard keeps how far it got and why, even after a reload.
    expect(lastRun.value).toMatchObject({
      deviceId: "dev1", outcome: "interrupted", reason: "lettura interrotta", files: 2, doneFiles: 1, errors: 1,
      uploadId: [...fake.uploads.values()][0].id,
    });

    // User chooses to save what arrived
    await w.findAll("button").find((b) => b.text() === "Salva i file arrivati")!.trigger("click");
    await settle();
    expect([...fake.uploads.values()][0].status).toBe("committed");
    expect(lastRun.value).toBeNull(); // saved: nothing left to resume

    w.unmount();
  });
});
