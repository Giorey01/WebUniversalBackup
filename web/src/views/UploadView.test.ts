import { describe, expect, it } from "vitest";
import { fake, FakeEventSource } from "../test/fakeApi";
import { baseRoutes, mountApp, settle, user } from "../test/mountApp";
import { savedUpload } from "../lib/uploader";

describe("upload page after a reload (problem 4)", () => {
  it("job failed, upload reopened: offers to back up again without sending the files", async () => {
    baseRoutes();
    fake.on("GET", "/v1/me", () => ({ status: 200, body: user("u1") }));
    const up = fake.addUpload({ device_name: "Pixel", mode: "plain", status: "committed" });
    up.files.push({ id: "f1", path: "a.txt", size: 4, received: 4, status: "complete", content: "AAAA", modified_at: "2026-01-02T03:04:05Z" });
    const first = { id: "job-1", kind: "upload_backup", status: "running", params: { upload_id: up.id }, progress: {}, created_at: "2026-12-09T10:00:00Z", updated_at: "2026-12-09T10:00:00Z" };
    fake.jobs.set(first.id, first);
    up.job_id = first.id;
    localStorage.setItem("wub.upload:u1", JSON.stringify({ id: up.id, device: "Pixel", mode: "plain", jobId: first.id }));

    const w = await mountApp("/carica");
    expect(FakeEventSource.open.some((e) => e.url === "/v1/jobs/job-1/events")).toBe(true); // following the job

    fake.finishJob("job-1", false);
    await settle();
    expect(w.text()).toContain("Il backup non è stato completato (the disk is full). 1 file sono già sul server");
    const before = fake.calls.filter((c) => c.method === "PUT" || c.path.endsWith("/files")).length;

    await w.findAll("button").find((b) => b.text() === "Riprova il backup")!.trigger("click");
    await settle();
    expect(fake.uploads.get(up.id)!.status).toBe("committed");
    expect(fake.calls.filter((c) => c.method === "PUT" || c.path.endsWith("/files")).length).toBe(before);
    const second = fake.uploads.get(up.id)!.job_id!;
    expect(second).not.toBe("job-1");
    expect(savedUpload("u1")?.jobId).toBe(second);

    fake.finishJob(second, true);
    await settle();
    expect(savedUpload("u1")).toBeNull();
    expect(w.text()).toContain("Carica altri file");
    w.unmount();
  });
});
