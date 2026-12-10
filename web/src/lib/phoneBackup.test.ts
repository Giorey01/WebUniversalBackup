import { describe, expect, it } from "vitest";
import { fake } from "../test/fakeApi";
import { localProposal, missingSections, prepareUpload, savedSections, proposalSummary, propose, savePrefs, sendMissing, totals } from "./phoneBackup";
import type { BackupPrefs, PhoneEntry, Placed } from "./phoneSections";
import type { FileSource } from "./uploader";

const t = Date.UTC(2026, 2, 15, 12) / 1000;
const entry = (path: string, size = 10, mtime = t): PhoneEntry => ({ path, size, mtime });

function memSource(text: string, mtime = t): FileSource {
  const blob = new Blob([text]);
  return { size: blob.size, lastModified: mtime * 1000, slice: (a, b) => blob.slice(a, b) };
}

describe("phoneBackup", () => {
  it("compares plain backups with the server plan and summarizes each section", async () => {
    fake.on("POST", "/v1/library/{device}/plan", (req) => ({
      status: 200,
      body: {
        files: req.body.files.map((f: { path: string }) => ({
          path: f.path,
          action: f.path === "Foto/Fotocamera/old.jpg" ? "unchanged" : "new",
        })),
        summary: { new: 2, changed: 0, unchanged: 1, bytes_to_send: 300 },
      },
    }));

    const entries = [
      entry("DCIM/Camera/old.jpg", 500),
      entry("DCIM/Camera/new.jpg", 200),
      entry("Documents/cv.pdf", 100),
      entry("Download/" + "a".repeat(260) + ".bin", 50), // segment > 255 bytes -> invalid
    ];

    const prop = await propose("Pixel", entries, { mode: "plain", photos: "album" });
    expect(prop.compared).toBe(true);
    expect(prop.invalid).toHaveLength(1);
    expect(prop.unchanged.has("Foto/Fotocamera/old.jpg")).toBe(true);

    const photos = prop.sections.find((s) => s.id === "photos")!;
    expect(photos).toMatchObject({ files: 2, bytes: 700, toSend: 1, bytesToSend: 200 });
    const docs = prop.sections.find((s) => s.id === "documents")!;
    expect(docs).toMatchObject({ files: 1, bytes: 100, toSend: 1, bytesToSend: 100 });

    expect(totals(prop, ["photos", "documents"])).toEqual({ files: 3, bytes: 800, toSend: 2, bytesToSend: 300 });
    expect(proposalSummary(prop, ["photos", "documents"])).toBe("Da salvare: 1 foto/video, 1 documento · 300 B");
    expect(proposalSummary(prop, ["audio"])).toBe("Nessun file trovato nelle cartelle del telefono");
  });

  it("never says everything is saved when only some sections were backed up", async () => {
    // The last backup saved the audio only: photos are still missing.
    fake.on("POST", "/v1/library/{device}/plan", (req) => ({
      status: 200,
      body: { files: req.body.files.map((f: { path: string }) => ({ path: f.path, action: f.path.startsWith("Audio/") ? "unchanged" : "new" })), summary: {} },
    }));
    const prop = await propose("Pixel", [entry("Music/a.mp3", 10), entry("DCIM/Camera/b.jpg", 20)], { mode: "plain", photos: "album" });
    expect(proposalSummary(prop)).toBe("Da salvare: 1 foto/video · 20 B");
    expect(savedSections(prop)).toEqual(["Audio"]);
    expect(missingSections(prop)).toEqual(["photos"]);
  });

  it("treats 404 from plan as an empty archive and skips plan in encrypted mode", async () => {
    fake.on("POST", "/v1/library/{device}/plan", () => ({ status: 404, body: { error: { code: "not_found", message: "none" } } }));
    const entries = [entry("DCIM/Camera/a.jpg", 40)];

    const plain = await propose("Nuovo", entries, { mode: "plain", photos: "album" });
    expect(plain.compared).toBe(true);
    expect(plain.unchanged.size).toBe(0);
    expect(totals(plain, ["photos"]).toSend).toBe(1);

    const enc = await propose("Nuovo", entries, { mode: "encrypted", photos: "date" });
    expect(enc.compared).toBe(false);
    expect(fake.callsTo("/v1/library/Nuovo/plan")).toHaveLength(1); // only from plain
    expect(proposalSummary(enc, ["photos"])).toBe("1 foto/video · 40 B");
  });

  it("reports 'Tutto già salvato' when every file in selected sections is unchanged", async () => {
    fake.on("POST", "/v1/library/{device}/plan", (req) => ({
      status: 200,
      body: { files: req.body.files.map((f: { path: string }) => ({ path: f.path, action: "unchanged" })), summary: {} },
    }));
    const prop = await propose("Pixel", [entry("DCIM/Camera/a.jpg", 10)], { mode: "plain", photos: "album" });
    expect(proposalSummary(prop, ["photos"])).toBe("Tutto già salvato");
  });

  it("saves backup preferences on the device", async () => {
    fake.on("PATCH", "/v1/devices/{id}", () => ({ status: 200, body: {} }));
    const prefs: BackupPrefs = { sections: ["photos", "documents"], mode: "encrypted", photos: "date" };
    await savePrefs("dev-1", prefs);
    expect(fake.callsTo("/v1/devices/dev-1", "PATCH")[0].body).toEqual({ backup_prefs: prefs });
  });

  it("uploads only missing files from selected sections and supports retries", async () => {
    fake.on("POST", "/v1/library/{device}/plan", () => ({
      status: 200,
      body: {
        files: [
          { path: "Foto/Fotocamera/old.jpg", action: "unchanged" },
          { path: "Foto/Fotocamera/new.jpg", action: "new" },
          { path: "Documents/a.txt", action: "new" },
        ],
        summary: {},
      },
    }));

    const entries = [entry("DCIM/Camera/old.jpg", 3), entry("DCIM/Camera/new.jpg", 5), entry("Download/skip.bin", 4)];
    const prefs: BackupPrefs = { sections: ["photos"], mode: "plain", photos: "album" };
    const prop = await propose("Pixel", entries, prefs);

    let failFirst = true;
    const source = (p: Placed): FileSource => ({
      size: p.size,
      lastModified: p.mtime * 1000,
      slice: async (a, b) => {
        if (failFirst) {
          failFirst = false;
          throw new Error("cavo scollegato");
        }
        return memSource("hello").slice(a, b);
      },
    });

    const up = prepareUpload("u1", prop, prefs, source, () => {});
    expect(up.items.map((i) => i.path)).toEqual(["Foto/Fotocamera/new.jpg", "Foto/Fotocamera/old.jpg"]);

    // First run fails reading new.jpg, skips old.jpg
    const sent1 = await sendMissing(up, "Pixel", prop, prefs);
    expect(sent1).toBe(true);
    expect(up.items.find((i) => i.path === "Foto/Fotocamera/old.jpg")?.state).toBe("unchanged");
    expect(up.items.find((i) => i.path === "Foto/Fotocamera/new.jpg")?.state).toBe("error");

    // Second run retries only the failed file and finishes it
    const sent2 = await sendMissing(up, "Pixel", prop, prefs);
    expect(sent2).toBe(true);
    expect(up.items.find((i) => i.path === "Foto/Fotocamera/new.jpg")?.state).toBe("done");
    const uploaded = [...fake.uploads.values()][0];
    expect(uploaded.files).toHaveLength(1);
    expect(uploaded.files[0].path).toBe("Foto/Fotocamera/new.jpg");
    expect(uploaded.files[0].content).toBe("hello");
  });

  it("summarizes local entries without calling the server", () => {
    const p = localProposal([entry("DCIM/Camera/a.jpg", 100), entry("Documents/b.pdf", 200)], "album");
    expect(p.compared).toBe(false);
    expect(proposalSummary(p, ["photos", "documents"])).toBe("1 foto/video, 1 documento · 300 B");
  });
});
