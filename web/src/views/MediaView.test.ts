import { describe, expect, it, vi } from "vitest";
import { fake } from "../test/fakeApi";
import { baseRoutes, mountApp, settle, user } from "../test/mountApp";

const item = (device: string, path: string, date: string, date_source = "metadata") => ({
  device, path, size: 10, modified_at: "2026-12-01T10:00:00Z", date, date_source,
});

describe("media gallery", () => {
  it("shows every device's photos month by month and keeps reading dates", async () => {
    baseRoutes();
    fake.on("GET", "/v1/me", () => ({ status: 200, body: user("gal1") }));
    let reading = 2;
    const queries: string[] = [];
    fake.on("GET", "/v1/gallery", (req) => {
      queries.push(req.query.toString());
      const items = [
        item("Pixel 8", "DCIM/b.jpg", "2026-03-15T12:00:00Z"),
        item("iCloud", "IMG-20260302-WA0001.jpg", "2026-03-02T12:00:00Z", "name"),
        item("Pixel 8", "DCIM/a.mp4", "2025-12-24T20:00:00Z", reading ? "file" : "metadata"),
      ];
      const r = reading;
      reading = 0;
      return {
        status: 200,
        body: {
          items,
          total: 3,
          months: [{ month: "2026-03", count: 2, offset: 0 }, { month: "2025-12", count: 1, offset: 2 }],
          reading: r,
        },
      };
    });
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const w = await mountApp("/media");
    expect(w.findAll(".month-title").map((h) => h.text())).toEqual(["Marzo 2026 2", "Dicembre 2025 1"]);
    expect(w.findAll(".tile-btn img")[1].attributes("src")).toContain("/v1/library/iCloud/thumb?path=%2FIMG-20260302-WA0001.jpg");
    expect(w.find(".badge-play").exists()).toBe(true);
    expect(w.find("[role=status]").text()).toContain("2 file");
    expect(w.find(".tile-btn[title*='a.mp4']").attributes("title")).toContain("(data del file)");
    expect(w.text()).toContain("2025");

    // The page asks again while dates are being read, and stops when done.
    expect(queries).toHaveLength(1);
    vi.advanceTimersByTime(6000);
    vi.useRealTimers();
    await settle();
    expect(queries).toHaveLength(2);
    expect(w.find("[role=status]").exists()).toBe(false);
    expect(w.find(".tile-btn[title*='a.mp4']").attributes("title")).not.toContain("(data del file)");
    w.unmount();
  });
});
