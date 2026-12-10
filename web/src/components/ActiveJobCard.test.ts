import { describe, expect, it } from "vitest";
import { mount } from "@vue/test-utils";
import ActiveJobCard from "./ActiveJobCard.vue";

const job = (progress: Record<string, unknown>) => ({
  id: "j1", kind: "upload_backup", status: "running" as const, params: { device: "Pixel 8" }, progress,
  created_at: "2026-12-10T10:00:00Z", updated_at: "2026-12-10T10:00:00Z",
});

describe("running backup card", () => {
  it("shows the files the browser is copying, with how much of each", () => {
    const w = mount(ActiveJobCard, {
      props: {
        job: job({ phase: "receiving", bytes_done: 1e9, bytes_total: 64e9 }),
        speed: 0,
        files: [{ path: "Foto/2024/IMG_0001.jpg", sent: 2_000_000, size: 4_000_000 }, { path: "Video/clip.mp4", sent: 0, size: 9e8 }],
      },
    });
    expect(w.text()).toContain("Copia dei file dal telefono");
    expect(w.text()).not.toContain("receiving");
    const rows = w.findAll(".in-flight li");
    expect(rows).toHaveLength(2);
    expect(rows[0].find(".f-name").text()).toBe("IMG_0001.jpg");
    expect(rows[0].find(".f-dir").text()).toBe("Foto/2024");
    expect(rows[0].find(".f-size").text()).toBe("1.9 MB / 3.8 MB");
  });

  it("shows the files the server reports", () => {
    const w = mount(ActiveJobCard, { props: { job: job({ phase: "storing", current: ["Download/a.pdf"] }), speed: 0 } });
    expect(w.find(".in-flight .f-name").text()).toBe("a.pdf");
    expect(w.find(".in-flight .f-size").exists()).toBe(false);
  });

  it("shows the speed in MB/s and the time left", () => {
    const w = mount(ActiveJobCard, { props: { job: job({ phase: "receiving", bytes_done: 0, bytes_total: 8 * 1024 * 1024 * 60 }), speed: 8 * 1024 * 1024 } });
    expect(w.find(".stats-right .accent").text()).toBe("8.0 MB/s");
    expect(w.find(".stats-right").text()).toContain("~1 min 0 s rimanenti");
    const slow = mount(ActiveJobCard, { props: { job: job({ phase: "receiving", bytes_total: 10 }), speed: 300 * 1024 } });
    expect(slow.find(".stats-right .accent").text()).toBe("0.3 MB/s"); // MB/s even when slow
    const fast = mount(ActiveJobCard, { props: { job: job({ phase: "storing" }), speed: 112 * 1024 * 1024 } });
    expect(fast.find(".stats-right .accent").text()).toBe("112 MB/s");
  });

  it("shows no list when nothing is in flight", () => {
    const w = mount(ActiveJobCard, { props: { job: job({ phase: "storing" }), speed: 0 } });
    expect(w.find(".in-flight").exists()).toBe(false);
  });
});
