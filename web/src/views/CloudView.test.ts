import { describe, expect, it } from "vitest";
import { fake } from "../test/fakeApi";
import { baseRoutes, mountApp, user } from "../test/mountApp";

const acct = (status: string) => ({ id: "c1", name: "Drive di Giulia", provider: "google_drive", status, folder: "", created_at: "2026-12-10T10:00:00Z" });

function cloudRoutes(status: string) {
  baseRoutes();
  fake.on("GET", "/v1/me", () => ({ status: 200, body: user("cv1") }));
  fake.on("GET", "/v1/cloud", () => ({
    status: 200,
    body: { available: true, unavailable_reason: "", providers: [], accounts: fake.callsTo("/v1/cloud/accounts/c1", "DELETE").length ? [] : [acct(status)] },
  }));
  fake.on("DELETE", "/v1/cloud/accounts/{id}", () => ({ status: 204 }));
}

describe("back from signing in to a cloud", () => {
  it("says the account is connected", async () => {
    cloudRoutes("ready");
    const w = await mountApp("/cloud?collegato=c1");
    expect(w.find("[role=status]").text()).toContain("Drive di Giulia è collegato");
    expect(fake.callsTo("/v1/cloud/accounts/c1", "DELETE")).toHaveLength(0);
    w.unmount();
  });

  it("explains a refusal and forgets the half-connected account", async () => {
    cloudRoutes("connecting");
    const w = await mountApp("/cloud?collegato=c1&errore=oauth_other_browser");
    expect(w.text()).toContain("stesso browser");
    expect(fake.callsTo("/v1/cloud/accounts/c1", "DELETE")).toHaveLength(1);
    w.unmount();
  });
});
