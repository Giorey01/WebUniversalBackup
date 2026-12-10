import { describe, expect, it } from "vitest";
import { mount } from "@vue/test-utils";
import { fake } from "../test/fakeApi";
import { settle, user } from "../test/mountApp";
import { setUser } from "../lib/session";
import { cloud, refreshCloud } from "../lib/cloud";
import ConnectCloudDialog from "./ConnectCloudDialog.vue";

function ensureDialogPolyfill() {
  HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) {
    this.open = true;
  };
  HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) {
    this.open = false;
  };
}

const account = (status: string) => ({ id: "c1", name: "iCloud Foto", provider: "icloud_photos", status, folder: "", created_at: "2026-12-10T10:00:00Z" });

describe("connect a cloud account", () => {
  it("asks the Apple ID, then the two-factor code, then is connected", async () => {
    ensureDialogPolyfill();
    setUser(user("cloud1"));
    fake.on("GET", "/v1/cloud", () => ({
      status: 200,
      body: {
        available: true,
        unavailable_reason: "",
        providers: [{ id: "icloud_photos", label: "iCloud Photos", oauth: false, fields: [{ name: "apple_id", label: "Apple ID", secret: false }, { name: "password", label: "Password", secret: true }] }],
        accounts: [],
      },
    }));
    let started: any = null;
    fake.on("POST", "/v1/cloud/accounts", (req) => {
      started = req.body;
      return { status: 201, body: { account: account("connecting"), question: { name: "config_2fa", help: "2FA", type: "string", default: "", examples: [], password: false, required: true, exclusive: false } } };
    });
    const answers: string[] = [];
    fake.on("POST", "/v1/cloud/accounts/{id}/answer", (req) => {
      answers.push(req.body.answer);
      return req.body.answer === "123456"
        ? { status: 200, body: { account: account("ready") } }
        : { status: 200, body: { account: account("connecting"), error: "wrong code", question: { name: "config_2fa", help: "", type: "string", default: "", examples: [], password: false, required: true, exclusive: false } } };
    });
    await refreshCloud();
    expect(cloud.available).toBe(true);

    const w = mount(ConnectCloudDialog, { attachTo: document.body });
    (w.vm as unknown as { open: (p?: string) => void }).open("icloud_photos");
    await settle();
    expect(w.text()).toContain("Accedi ai dati di iCloud sul web");

    await w.find("#cloud-apple_id").setValue("g@icloud.com");
    await w.find("#cloud-password").setValue("segreta");
    await w.find("form").trigger("submit");
    await settle();
    expect(started).toEqual({ name: "iCloud Foto", provider: "icloud_photos", fields: { apple_id: "g@icloud.com", password: "segreta" } });
    expect(w.text()).toContain("codice di verifica a 6 cifre");

    await w.find("#cloud-answer").setValue("000000");
    await w.find("form").trigger("submit");
    await settle();
    expect(w.text()).toContain("Codice non accettato");

    await w.find("#cloud-answer").setValue("123456");
    await w.find("form").trigger("submit");
    await settle();
    expect(answers).toEqual(["000000", "123456"]);
    expect(w.text()).toContain("iCloud Foto è collegato");
    expect(w.emitted("connected")).toHaveLength(1);
    w.unmount();
  });
});

describe("sign in to a cloud from the browser", () => {
  const google = { id: "google_drive", label: "Google Drive", oauth: true, browser_login: true, fields: [] };

  it("sends the browser to the service instead of asking for a token", async () => {
    ensureDialogPolyfill();
    setUser(user("cloud2"));
    fake.on("GET", "/v1/cloud", () => ({ status: 200, body: { available: true, unavailable_reason: "", providers: [google], accounts: [] } }));
    fake.on("POST", "/v1/cloud/accounts", () => ({
      status: 201,
      body: {
        account: { ...account("connecting"), provider: "google_drive" },
        question: { name: "config_token", help: 'rclone authorize "drive"', type: "string", default: "", examples: [], password: false, required: true, exclusive: false },
        login_url: "https://accounts.google.com/o/oauth2/v2/auth?state=s1",
      },
    }));
    await refreshCloud();
    const w = mount(ConnectCloudDialog, { attachTo: document.body });
    w.vm.open("google_drive");
    await settle();
    expect(w.text()).toContain("sola lettura");
    await w.find("form").trigger("submit");
    await settle();
    const a = w.find("a.button");
    expect(a.attributes("href")).toBe("https://accounts.google.com/o/oauth2/v2/auth?state=s1");
    expect(a.text()).toContain("Accedi con Google Drive");
    expect(w.find("textarea").exists()).toBe(false);
    await w.findAll("button").find((b) => b.text().includes("rclone authorize"))!.trigger("click");
    expect(w.find("textarea").exists()).toBe(true); // a token can still be pasted
    w.unmount();
  });
});
