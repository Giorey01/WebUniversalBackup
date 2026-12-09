import { describe, expect, it } from "vitest";
import { deferred, fake } from "../test/fakeApi";
import { baseRoutes, mountApp, settle, user } from "../test/mountApp";
import { router } from "../router";
import { overview, refreshOverview } from "./overview";
import { session, setUser, signOut } from "./session";

const device = (name: string) => ({
  id: "d-" + name, name, platform: "android", model: "", os_version: "", created_at: "2026-01-01T00:00:00Z",
  plain_files: 0, plain_bytes: 0, snapshots: 0, snapshot_bytes: 0, categories: [],
});

describe("sign-out (problem 3)", () => {
  it.each([
    [204, undefined],
    [401, { error: { code: "unauthorized", message: "expired" } }],
  ])("is done on %i", async (status, body) => {
    fake.on("POST", "/v1/auth/logout", () => ({ status, body }));
    setUser(user("a"));
    expect(await signOut()).toBeNull();
    expect(session.user).toBeNull();
  });

  it.each([
    [403, "bad_origin", /non arriva da questa pagina/],
    [500, "internal", /Uscita non riuscita/],
  ])("keeps the session on %i and explains", async (status, code, text) => {
    fake.on("POST", "/v1/auth/logout", () => ({ status, body: { error: { code, message: "boom" } } }));
    setUser(user("a"));
    const msg = await signOut();
    expect(msg).toMatch(text);
    expect(msg).toMatch(/Riprova/);
    expect(session.user?.id).toBe("a");
  });

  it("keeps the session when the server cannot be reached", async () => {
    fake.on("POST", "/v1/auth/logout", () => {
      throw new TypeError("network");
    });
    setUser(user("a"));
    expect(await signOut()).toMatch(/non risponde/);
    expect(session.user?.id).toBe("a");
  });

  it("the Esci button shows the error, then lets the user retry", async () => {
    baseRoutes();
    let status = 500;
    fake.on("GET", "/v1/me", () => ({ status: 200, body: user("a") }));
    fake.on("POST", "/v1/auth/logout", () => ({ status, body: status === 204 ? undefined : { error: { code: "internal", message: "boom" } } }));
    fake.on("GET", "/v1/setup", () => ({ status: 200, body: { needs_setup: false } }));
    const w = await mountApp("/");
    await w.find(".nav-foot button").trigger("click");
    await settle();
    expect(w.find("[role=alert]").text()).toMatch(/Uscita non riuscita/);
    expect(session.user?.id).toBe("a");
    expect(router.currentRoute.value.path).toBe("/");

    status = 204;
    await w.find(".nav-foot button").trigger("click");
    await settle();
    expect(session.user).toBeNull();
    expect(router.currentRoute.value.path).toBe("/accedi");
    w.unmount();
  });
});

describe("data of one account never reaches the next (problem 3)", () => {
  it("drops a slow answer for A that arrives after B signed in", async () => {
    const slowA = deferred();
    let signedIn = "A";
    fake.on("GET", "/v1/devices", async () => {
      const who = signedIn; // the server answers for the session of the request
      if (who === "A") await slowA.promise;
      return { status: 200, body: { devices: [device(`phone of ${who}`)] } };
    });
    fake.on("GET", "/v1/storage", () => ({ status: 200, body: { disk_total: 1, disk_free: 1, used_by_you: 0, categories: [], devices: [] } }));

    setUser(user("A"));
    const forA = refreshOverview();
    setUser(null);
    expect(overview.devices).toBeNull();
    signedIn = "B";
    setUser(user("B"));
    await refreshOverview(); // not the request still pending for A
    expect(overview.devices?.map((d) => d.name)).toEqual(["phone of B"]);

    slowA.resolve();
    await forA;
    expect(overview.devices?.map((d) => d.name)).toEqual(["phone of B"]);
  });

  it("clears devices and storage when the identity changes", async () => {
    fake.on("GET", "/v1/devices", () => ({ status: 200, body: { devices: [device("x")] } }));
    fake.on("GET", "/v1/storage", () => ({ status: 200, body: { disk_total: 1, disk_free: 1, used_by_you: 0, categories: [], devices: [] } }));
    setUser(user("A"));
    await refreshOverview();
    expect(overview.devices).toHaveLength(1);
    setUser(user("B"));
    expect(overview.devices).toBeNull();
    expect(overview.storage).toBeNull();
  });
});
