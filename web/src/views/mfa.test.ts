import { describe, expect, it, vi } from "vitest";
import { fake } from "../test/fakeApi";
import { mountApp, settle, user } from "../test/mountApp";
import { router } from "../router";
import { session } from "../lib/session";

// The browser build of qrcode draws on a canvas, which jsdom lacks.
vi.mock("qrcode", () => ({ default: { toDataURL: async () => "data:image/png;base64,AAAA" } }));

const deny = (code: string, message = code) => ({ status: 403, body: { error: { code, message } } });

function server(opts: { enrolled: boolean; other403?: string }) {
  const state = { enrolled: opts.enrolled };
  const guard = () => (opts.other403 ? deny(opts.other403) : state.enrolled ? null : deny("mfa_enrollment_required"));
  fake.on("GET", "/v1/me", () => ({ status: 200, body: user("m", { totp_enabled: state.enrolled }) }));
  fake.on("GET", "/v1/devices", () => guard() ?? {
    status: 200,
    body: { devices: [{ id: "d1", name: "Pixel di Giulia", platform: "android", model: "", os_version: "", created_at: "2026-01-01T00:00:00Z",
      plain_files: 0, plain_bytes: 0, snapshots: 0, snapshot_bytes: 0, categories: [] }] },
  });
  fake.on("GET", "/v1/storage", () => guard() ?? { status: 200, body: { disk_total: 10, disk_free: 5, used_by_you: 0, categories: [], devices: [] } });
  fake.on("GET", "/v1/jobs", () => guard() ?? { status: 200, body: { jobs: [] } });
  fake.on("GET", "/v1/tokens", () => guard() ?? { status: 200, body: { tokens: [] } });
  fake.on("GET", "/v1/me/totp", () => ({ status: 200, body: { enabled: state.enrolled, recovery_codes_left: state.enrolled ? 10 : 0 } }));
  fake.on("GET", "/v1/me/sessions", () => ({ status: 200, body: { sessions: [] } }));
  fake.on("POST", "/v1/me/totp", () => ({ status: 200, body: { secret: "ABC", otpauth_url: "otpauth://totp/x" } }));
  fake.on("POST", "/v1/me/totp/confirm", (req) => {
    if (req.body.code !== "123456") return { status: 400, body: { error: { code: "invalid_mfa_code", message: "bad" } } };
    state.enrolled = true;
    return { status: 200, body: { recovery_codes: ["r1", "r2"] } };
  });
  return state;
}

const button = (w: { findAll: (s: string) => { text: () => string; trigger: (e: string) => Promise<void> }[] }, text: string) =>
  w.findAll("button").find((b) => b.text() === text)!;

describe("two-factor authentication required by the server (problem 5)", () => {
  it("leads to Account, and after enrolling the overview loads", async () => {
    server({ enrolled: false });
    const w = await mountApp("/");

    // Loading ends with the reason and the way out.
    expect(w.text()).not.toContain("Caricamento dei dispositivi");
    const links = w.findAll("a").filter((a) => a.text() === "Configura autenticazione a due fattori");
    expect(links.length).toBeGreaterThan(0);
    expect(links.every((a) => a.attributes("href") === "/account")).toBe(true);
    expect(session.mfaRequired).toBe(true);
    // Both the shell banner and the dashboard section that was loading offer it.
    expect(w.find(".mfa-banner a").attributes("href")).toBe("/account");
    expect(w.find(".load-error a").text()).toBe("Configura autenticazione a due fattori");

    await links[0].trigger("click");
    await settle();
    expect(router.currentRoute.value.path).toBe("/account");

    await w.find("input[type=password]").setValue("password");
    await button(w, "Configura").trigger("click");
    await settle();
    await w.find("input[inputmode=numeric]").setValue("123456");
    await button(w, "Attiva").trigger("click");
    await settle();
    expect(w.text()).toContain("Autenticazione a due fattori attivata.");
    expect(session.mfaRequired).toBe(false);
    expect(w.find(".mfa-banner").exists()).toBe(false);

    await router.push("/");
    await settle();
    expect(w.text()).toContain("Pixel di Giulia");
    expect(w.text()).not.toContain("Configura autenticazione a due fattori");
    w.unmount();
  });

  it("another 403 shows its own error, not the two-factor action", async () => {
    server({ enrolled: true, other403: "bad_origin" });
    await router.push("/accedi"); // a fresh dashboard
    const w = await mountApp("/");
    expect(w.text()).not.toContain("Caricamento dei dispositivi");
    expect(w.text()).toContain("Impossibile caricare i dispositivi");
    expect(w.text()).toContain("non arriva da questa pagina");
    expect(w.text()).not.toContain("Configura autenticazione a due fattori");
    expect(session.mfaRequired).toBe(false);
    w.unmount();
  });
});
