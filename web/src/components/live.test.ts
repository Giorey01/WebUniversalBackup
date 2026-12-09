import { describe, expect, it, vi } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createMemoryHistory, createRouter } from "vue-router";
import { fake } from "../test/fakeApi";
import { settle, user } from "../test/mountApp";
import { setUser } from "../lib/session";
import { refreshLive } from "../lib/live";
import { refreshOverview } from "../lib/overview";
import LivePhones from "./LivePhones.vue";
import ConnectPhoneDialog from "./ConnectPhoneDialog.vue";

vi.mock("qrcode", () => ({ default: { toDataURL: async (text: string) => "data:image/png;base64," + btoa(text) } }));

const router = () => createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { template: "<div />" } }] });
const phone = (extra: Record<string, unknown> = {}): Record<string, unknown> => ({
  serial: "SER1", platform: "android", name: "Pixel di Giulia", model: "Pixel 8", os_version: "Android 15", connection: "wifi",
  state: "ready", battery: 81, charging: true, storage_total: 128e9, storage_free: 64e9, source: "server", reporter: "Server di casa",
  device_id: null, seen_at: "2026-12-09T10:00:00Z", ...extra,
});
const device = (id: string, name: string, serial = "") => ({
  id, name, platform: "unknown", model: "", os_version: "", created_at: "2026-01-01T00:00:00Z",
  plain_files: 0, plain_bytes: 0, snapshots: 0, snapshot_bytes: 0, categories: [], serial,
});

function server(devices: Record<string, unknown>[], wifi = { available: true }) {
  const state = { devices, owned: [device("d1", "Telefono")] };
  fake.on("GET", "/v1/live", () => ({ status: 200, body: { devices: state.devices, reporters: [], wifi } }));
  fake.on("GET", "/v1/devices", () => ({ status: 200, body: { devices: state.owned } }));
  fake.on("GET", "/v1/storage", () => ({ status: 200, body: { disk_total: 1, disk_free: 1, used_by_you: 0, categories: [], devices: [] } }));
  fake.on("POST", "/v1/live/link", (req) => {
    const d = state.owned.find((x) => x.id === req.body.device_id)!;
    d.serial = req.body.serial;
    state.devices = state.devices.map((p) => ({ ...p, device_id: d.id }));
    return { status: 200, body: { device_id: d.id, name: d.name } };
  });
  return state;
}

describe("Connessi ora", () => {
  it("shows a phone seen on the Wi-Fi and links it to an existing device", async () => {
    setUser(user("g"));
    server([phone()]);
    await refreshOverview();
    await refreshLive();
    const w = mount(LivePhones, { global: { plugins: [router()] } });
    await settle();
    expect(w.text()).toContain("Pixel di Giulia");
    expect(w.text()).toContain("81% · in carica");
    expect(w.text()).toContain("Wi-Fi di casa");
    await w.find("select").setValue("d1");
    await w.findAll("button").find((b) => b.text() === "Collega")!.trigger("click");
    await settle();
    expect(fake.callsTo("/v1/live/link")[0].body).toEqual({ serial: "SER1", device_id: "d1" });
    expect(w.text()).toContain("Avvia backup");
    expect(w.find("a.button").attributes("href")).toBe("/carica?device=Telefono");
  });

  it("asks to allow the computer when the phone is unauthorized", async () => {
    setUser(user("h"));
    server([phone({ state: "unauthorized", battery: undefined, name: "", model: "" })]);
    await refreshLive();
    const w = mount(LivePhones, { global: { plugins: [router()] } });
    await flushPromises();
    expect(w.text()).toContain("tocca Consenti");
    expect(w.find("select").exists()).toBe(false);
  });

  it("pairs a phone by QR code and reports when it is paired", async () => {
    vi.useFakeTimers();
    setUser(user("p"));
    server([]);
    let status = "waiting";
    fake.on("POST", "/v1/android/pairings", () => ({ status: 201, body: { id: "pa1", qr: "WIFI:T:ADB;S:wub-1;P:x;;", status: "waiting", expires_at: "2026-12-09T10:05:00Z" } }));
    fake.on("GET", "/v1/android/pairings/{id}", (_r, p) => ({ status: 200, body: { id: p.id, status, expires_at: "2026-12-09T10:05:00Z" } }));
    await refreshLive();
    HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) { this.open = true; };
    const w = mount(ConnectPhoneDialog, { global: { plugins: [router()] }, attachTo: document.body });
    (w.vm as unknown as { open: () => void }).open();
    await flushPromises();
    await w.findAll("button").find((b) => b.text() === "Mostra il codice QR")!.trigger("click");
    await flushPromises();
    expect(w.find("img").attributes("src")).toBe("data:image/png;base64," + btoa("WIFI:T:ADB;S:wub-1;P:x;;"));
    expect(w.text()).toContain("In attesa del telefono");
    status = "paired";
    await vi.advanceTimersByTimeAsync(1600);
    await flushPromises();
    expect(w.text()).toContain("Abbinato!");
    expect(w.find("img").exists()).toBe(false);
    w.unmount();
    vi.useRealTimers();
  });

  it("refuses a code form without a port", async () => {
    setUser(user("c"));
    server([]);
    await refreshLive();
    const w = mount(ConnectPhoneDialog, { global: { plugins: [router()] }, attachTo: document.body });
    (w.vm as unknown as { open: () => void }).open();
    await w.find("#pair-addr").setValue("192.168.1.23");
    await w.find("form").trigger("submit");
    await flushPromises();
    expect(w.text()).toContain("per esempio 192.168.1.23:37145");
    expect(fake.callsTo("/v1/android/pairings/code")).toHaveLength(0);
    w.unmount();
  });
});
