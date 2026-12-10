import { describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { fake } from "../test/fakeApi";
import { RELOADED, clearLastRun, lastRun, loadLastRun, saveLastRun, type LastRun } from "../lib/lastRun";
import InterruptedRunCard from "./InterruptedRunCard.vue";

const run = (over: Partial<LastRun> = {}): LastRun => ({
  deviceId: "d1", deviceName: "Pixel 8", destination: "server", uploadId: "up-x",
  startedAt: "2026-12-10T15:00:00Z", updatedAt: "2026-12-10T15:24:00Z",
  files: 3688, bytes: 64 * 1024 ** 3, doneFiles: 1240, sentBytes: 8 * 1024 ** 3, errors: 2,
  current: ["DCIM/Camera/PXL_1.mp4"], outcome: "interrupted", reason: "Il telefono si è scollegato durante la copia.",
  ...over,
});

describe("stopped phone copy", () => {
  it("says how far it got, why, and that the arrived files wait on the server", async () => {
    const up = fake.addUpload({
      device_name: "Pixel 8",
      files: [
        { id: "f1", path: "a.jpg", size: 100, received: 100, status: "complete", content: "" },
        { id: "f2", path: "b.mp4", size: 900, received: 400, status: "pending", content: "" },
      ],
    });
    const w = mount(InterruptedRunCard, { props: { run: run({ uploadId: up.id }) } });
    await flushPromises();
    const t = w.text();
    expect(t).toContain("Backup interrotto · Pixel 8");
    expect(t).toContain("Il telefono si è scollegato durante la copia.");
    expect(t).toContain("12%");
    expect(t).toContain("1240 di 3688 file copiati sul server · 2 con errore");
    expect(w.find(".was-copying .f-name").text()).toBe("PXL_1.mp4");
    expect(t).toContain("Sul server sono al sicuro 1 file (500 B)");
  });

  it("warns when the files that arrived expired on the server", async () => {
    const up = fake.addUpload({ status: "expired" });
    const w = mount(InterruptedRunCard, { props: { run: run({ uploadId: up.id }) } });
    await flushPromises();
    expect(w.text()).toContain("non sono più sul server");
  });

  it("goes away by itself when that upload was saved after all", async () => {
    const up = fake.addUpload({ status: "done" });
    const w = mount(InterruptedRunCard, { props: { run: run({ uploadId: up.id }) } });
    await flushPromises();
    expect(w.emitted("dismiss")).toHaveLength(1);
  });

  it("offers to resume and to dismiss", async () => {
    const w = mount(InterruptedRunCard, { props: { run: run({ destination: "folder", uploadId: undefined }), hint: "Collega Pixel 8" } });
    await w.findAll("button")[0].trigger("click");
    await w.findAll("button")[1].trigger("click");
    expect(w.emitted("resume")).toHaveLength(1);
    expect(w.emitted("dismiss")).toHaveLength(1);
    expect(w.text()).toContain("vengono copiati solo quelli che mancano");
    expect(w.text()).toContain("Collega Pixel 8");
  });
});

describe("last copy kept in this browser", () => {
  it("is per account, and one still running when the page loads was cut off by it", () => {
    loadLastRun("u1");
    saveLastRun(run({ outcome: "running", reason: undefined }));
    loadLastRun("u2");
    expect(lastRun.value).toBeNull();
    loadLastRun("u1");
    expect(lastRun.value?.outcome).toBe("interrupted");
    expect(lastRun.value?.reason).toBe(RELOADED);
    expect(lastRun.value?.doneFiles).toBe(1240);
    clearLastRun();
    loadLastRun("u1");
    expect(lastRun.value).toBeNull();
  });
});
