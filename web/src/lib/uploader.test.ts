import { describe, expect, it } from "vitest";
import { deferred, fake, type FakeFile } from "../test/fakeApi";
import {
  identityOf, itemsFor, Planner, recoverUpload, savedUpload, Uploader, type Choice, type Item,
} from "./uploader";

const T1 = Date.parse("2026-01-02T03:04:05.000Z");
const T2 = Date.parse("2026-02-03T04:05:06.000Z");
const file = (name: string, content: string, lastModified = T1) => new File([content], name, { lastModified });

/** Plan answer: "same.txt" is already in plain storage, everything else is new. */
function planRoute(gate?: Promise<void>) {
  fake.on("POST", "/v1/library/{device}/plan", async (req) => {
    if (gate) await gate;
    const files = req.body.files.map((f: { path: string }) => ({ path: f.path, action: f.path === "same.txt" ? "unchanged" : "new" }));
    return { status: 200, body: { files, summary: { new: 1, changed: 0, unchanged: 1, bytes_to_send: 6 } } };
  });
}

/** Sends items with the planner's decision, as the upload page does. */
async function sendWith(planner: Planner, owner: string, choice: Choice) {
  const skip = choice.mode === "plain" ? await planner.skipSet() : new Set<string>();
  const up = new Uploader(owner, choice.items as Item[]);
  await up.open(choice.device, choice.mode);
  await up.run(skip);
  return up;
}

const sentPaths = (uploadId: string) => fake.uploads.get(uploadId)!.files.filter((f) => f.status === "complete").map((f) => f.path).sort();

describe("plan of what is missing (problem 1)", () => {
  function setup() {
    let choice: Choice = { device: "A", mode: "plain", items: itemsFor([file("same.txt", "same"), file("new.txt", "newnew")]) };
    const planner = new Planner(() => choice);
    return { planner, get: () => choice, set: (c: Partial<Choice>) => (choice = { ...choice, ...c }) };
  }

  it("still skips the unchanged file while the choice stays the same", async () => {
    planRoute();
    const s = setup();
    expect((await s.planner.check())?.summary.unchanged).toBe(1);
    expect(s.get().items.every((i) => i.state === "waiting")).toBe(true); // the answer does not touch the items
    const up = await sendWith(s.planner, "u1", s.get());
    expect(sentPaths(up.upload!.id)).toEqual(["new.txt"]);
    expect(s.get().items.find((i) => i.path === "same.txt")!.state).toBe("unchanged");
  });

  it.each([
    ["another device", { device: "B" }],
    ["encrypted mode", { mode: "encrypted" as const }],
  ])("sends both files after switching to %s", async (_name, change) => {
    planRoute();
    const s = setup();
    await s.planner.check();
    s.set(change);
    expect(s.planner.valid()).toBeNull();
    const up = await sendWith(s.planner, "u1", s.get());
    expect(sentPaths(up.upload!.id)).toEqual(["new.txt", "same.txt"]);
  });

  it("ignores the plan of A when it arrives after the switch to B", async () => {
    const gate = deferred();
    planRoute(gate.promise);
    const s = setup();
    const answer = s.planner.check();
    s.set({ device: "B" });
    gate.resolve();
    expect(await answer).toBeNull();
    expect(s.planner.valid()).toBeNull();
    const up = await sendWith(s.planner, "u1", s.get());
    expect(sentPaths(up.upload!.id)).toEqual(["new.txt", "same.txt"]);
  });

  it("ignores a late answer after a change of selection", async () => {
    const gate = deferred();
    planRoute(gate.promise);
    const s = setup();
    const answer = s.planner.check();
    s.set({ items: [...s.get().items, ...itemsFor([file("other.txt", "x")])] });
    gate.resolve();
    expect(await answer).toBeNull();
    expect((await s.planner.skipSet()).size).toBe(0);
  });

  it("on Send during the check, the queue waits and uses the answer that still applies", async () => {
    const gate = deferred();
    planRoute(gate.promise);
    const s = setup();
    void s.planner.check();
    expect(s.planner.checking).toBe(true);
    const skip = s.planner.skipSet(); // Send pressed now
    gate.resolve();
    expect([...(await skip)]).toEqual(["same.txt"]);
  });

  it("on Send during a check for an older choice, nothing is skipped", async () => {
    const gate = deferred();
    planRoute(gate.promise);
    const s = setup();
    void s.planner.check();
    s.set({ mode: "encrypted" });
    s.set({ mode: "plain", device: "B" });
    const skip = s.planner.skipSet();
    gate.resolve();
    expect((await skip).size).toBe(0);
  });
});

describe("resuming only the same file (problem 2)", () => {
  function resumeSetup(remote: Partial<FakeFile>) {
    const up = fake.addUpload({ device_name: "A", mode: "plain" });
    const f: FakeFile = { id: "f-old", path: "a.txt", size: 4, received: 2, status: "pending", content: "AA", modified_at: "2026-01-02T03:04:05Z", ...remote };
    up.files.push(f);
    localStorage.setItem("wub.upload:u1", JSON.stringify({ id: up.id, device: "A", mode: "plain" }));
    return { up, f };
  }
  const puts = () => fake.calls.filter((c) => c.method === "PUT");

  it("compares modification times as instants", () => {
    const item = itemsFor([file("a.txt", "AAAA", T1)])[0];
    const base = { id: "x", path: "a.txt", size: 4, received: 0, status: "pending" as const };
    expect(identityOf(item, { ...base, modified_at: "2026-01-02T03:04:05.000000000Z" })).toBe("same");
    expect(identityOf(item, { ...base, modified_at: "2026-01-02T04:04:05+01:00" })).toBe("same");
    expect(identityOf(item, { ...base, modified_at: "2026-01-02T03:04:06Z" })).toBe("different");
    expect(identityOf(item, base)).toBe("unknown");
    expect(identityOf(item, { ...base, size: 5, modified_at: "2026-01-02T03:04:05Z" })).toBe("different");
  });

  it("sends zero bytes to the old file when the same path and size have another date", async () => {
    const { up, f } = resumeSetup({});
    const items = itemsFor([file("a.txt", "BBBB", T2)]);
    const u = new Uploader("u1", items);
    await u.open("A", "plain");
    expect(u.upload!.id).toBe(up.id); // the saved upload is reused…
    await u.run();
    expect(puts()).toHaveLength(0); // …but not a byte goes to the old file
    expect(f.content).toBe("AA");
    expect(items[0].state).toBe("conflict");
    expect(items[0].message).toMatch(/nuovo caricamento/);
    expect(savedUpload("u1")?.id).toBe(up.id); // still recoverable

    // A new upload, offered to the user, sends the file whole.
    const fresh = new Uploader("u1", items);
    await fresh.open("A", "plain", { fresh: true });
    expect(fresh.upload!.id).not.toBe(up.id);
    for (const i of items) Object.assign(i, { state: "waiting", sent: 0 });
    await fresh.run();
    expect(items[0].state).toBe("done");
    expect(fake.uploads.get(fresh.upload!.id)!.files[0].content).toBe("BBBB");
    expect(f.content).toBe("AA");
  });

  it("does not take a complete remote file of another version as done", async () => {
    resumeSetup({ received: 4, status: "complete", content: "AAAA" });
    const items = itemsFor([file("a.txt", "BBBB", T2)]);
    const u = new Uploader("u1", items);
    await u.open("A", "plain");
    await u.run();
    expect(items[0].state).toBe("conflict");
    expect(puts()).toHaveLength(0);
  });

  it("does not resume when the old upload has no modification time", async () => {
    const { f } = resumeSetup({ modified_at: undefined });
    const items = itemsFor([file("a.txt", "AAAA", T1)]);
    const u = new Uploader("u1", items);
    await u.open("A", "plain");
    await u.run();
    expect(items[0].state).toBe("conflict");
    expect(items[0].message).toMatch(/non dice quando/);
    expect(puts()).toHaveLength(0);
    expect(f.content).toBe("AA");
  });

  it("resumes the same file from where it stopped", async () => {
    const { f } = resumeSetup({});
    const items = itemsFor([file("a.txt", "AAAA", T1)]);
    const u = new Uploader("u1", items);
    await u.open("A", "plain");
    await u.run();
    expect(puts().map((c) => c.path)).toEqual([`/v1/uploads/${u.upload!.id}/files/f-old?offset=2`]);
    expect(f.content).toBe("AAAA");
    expect(items[0].state).toBe("done");
  });

  it("accepts a complete remote file of the same version", async () => {
    resumeSetup({ received: 4, status: "complete", content: "AAAA" });
    const items = itemsFor([file("a.txt", "AAAA", T1)]);
    const u = new Uploader("u1", items);
    await u.open("A", "plain");
    await u.run();
    expect(items[0].state).toBe("done");
    expect(puts()).toHaveLength(0);
  });
});

describe("recovering the upload after the commit (problem 3: one owner, problem 4)", () => {
  async function sendOne(owner = "u1") {
    const items = itemsFor([file("a.txt", "AAAA")]);
    const u = new Uploader(owner, items);
    await u.open("A", "plain");
    await u.run();
    return u;
  }
  const transfers = () => fake.calls.filter((c) => c.method === "PUT" || (c.method === "POST" && c.path.endsWith("/files"))).length;

  it("commit accepted, reload, job failed, upload reopened: commits again without sending the files", async () => {
    const u = await sendOne();
    const job = await u.commit();
    expect(savedUpload("u1")).toMatchObject({ id: u.upload!.id, jobId: job.id });

    // Reload: only localStorage survives.
    let r = await recoverUpload("u1");
    expect(r).toMatchObject({ state: "backing-up", jobId: job.id });

    fake.finishJob(job.id, false);
    r = await recoverUpload("u1");
    expect(r.state).toBe("open");
    if (r.state !== "open") return;
    expect(r).toMatchObject({ complete: 1, retry: true });
    expect(r.failedJob?.error).toBe("the disk is full");

    const before = transfers();
    const again = new Uploader("u1", []);
    again.adopt(r.upload);
    const job2 = await again.commit();
    expect(job2.id).not.toBe(job.id);
    expect(transfers()).toBe(before); // no file declared or sent again
    expect(fake.uploads.get(u.upload!.id)!.status).toBe("committed");

    fake.finishJob(job2.id, true);
    expect(await recoverUpload("u1")).toEqual({ state: "done", jobId: job2.id });
    expect(savedUpload("u1")).toBeNull();
  });

  it("success: the reference stays until the server says the upload is done", async () => {
    const u = await sendOne();
    const job = await u.commit();
    expect(savedUpload("u1")?.jobId).toBe(job.id);
    fake.finishJob(job.id, true);
    expect(await recoverUpload("u1")).toEqual({ state: "done", jobId: job.id });
    expect(savedUpload("u1")).toBeNull();
  });

  it("commit answer lost after the server accepted it: follows the job", async () => {
    const u = await sendOne();
    const original = fake.routes.find((r) => r.method === "POST" && r.pattern.test(`/v1/uploads/${u.upload!.id}/commit`))!.handler;
    fake.on("POST", "/v1/uploads/{id}/commit", async (req, p) => {
      await original(req, p);
      throw new TypeError("network");
    });
    await expect(u.commit()).rejects.toThrow();
    expect(savedUpload("u1")?.committing).toBe(true);
    const r = await recoverUpload("u1");
    expect(r.state).toBe("backing-up");
  });

  it("commit lost before the server: offers to commit again", async () => {
    const u = await sendOne();
    fake.on("POST", "/v1/uploads/{id}/commit", () => {
      throw new TypeError("network");
    });
    await expect(u.commit()).rejects.toThrow();
    const r = await recoverUpload("u1");
    expect(r).toMatchObject({ state: "open", retry: true, complete: 1 });
  });

  it("a dry run keeps the upload open and records no job", async () => {
    const u = await sendOne();
    const job = await u.commit(true);
    expect(savedUpload("u1")?.jobId).toBeUndefined();
    expect(fake.uploads.get(u.upload!.id)!.status).toBe("open");
    expect(await recoverUpload("u1")).toMatchObject({ state: "open", retry: false });
    expect(job.params).toMatchObject({ dry_run: true });
  });

  it("an expired upload is forgotten", async () => {
    const u = await sendOne();
    fake.uploads.get(u.upload!.id)!.status = "expired";
    expect(await recoverUpload("u1")).toEqual({ state: "none" });
    expect(savedUpload("u1")).toBeNull();
  });

  it("keeps the reference per user", async () => {
    const u = await sendOne("userA");
    expect(savedUpload("userA")?.id).toBe(u.upload!.id);
    expect(savedUpload("userB")).toBeNull();
    expect(await recoverUpload("userB")).toEqual({ state: "none" });
    expect(savedUpload("userA")?.id).toBe(u.upload!.id);
  });

  it("drops the old reference without an owner", () => {
    localStorage.setItem("wub.openUpload", JSON.stringify({ id: "up-old", device: "A" }));
    expect(savedUpload("u1")).toBeNull();
    expect(localStorage.getItem("wub.openUpload")).toBeNull();
  });
});
