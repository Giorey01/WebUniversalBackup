import { describe, expect, it } from "vitest";
import { mount } from "@vue/test-utils";
import { createMemoryHistory, createRouter } from "vue-router";
import type { Job } from "../api/client";
import JobCard from "../components/JobCard.vue";
import ActivityView from "../views/ActivityView.vue";
import { fake } from "../test/fakeApi";
import { settle } from "../test/mountApp";
import { exclusionsOf, isDryRun, resultSummary } from "./jobResult";

const job = (kind: string, result: Record<string, unknown> | undefined, extra: Partial<Job> = {}): Job => ({
  id: "j-" + kind, kind, status: "succeeded", params: {}, progress: {},
  created_at: "2026-12-09T10:00:00Z", updated_at: "2026-12-09T10:00:00Z", result: result as Job["result"], ...extra,
});

describe("job results read by kind (problem 6)", () => {
  it("library_verify counts files", () => {
    expect(resultSummary(job("library_verify", { checked: 3, ok: 2 }))).toBe("2 file su 3 integri");
  });

  it("repo_maintenance: checked is a yes/no", () => {
    expect(resultSummary(job("repo_maintenance", { checked: true, pruned: true, read_data_percent: 5 })))
      .toBe("repository verificato, dati riletti: 5% · spazio inutilizzato liberato");
    expect(resultSummary(job("repo_maintenance", { checked: true, pruned: false, read_data_percent: 0 }))).toBe("repository verificato");
    expect(resultSummary(job("repo_maintenance", { checked: false, message: "There are no backups yet." })))
      .toBe("nessun backup cifrato da verificare");
  });

  it("upload_backup: plain, encrypted, dry run and exclusions", () => {
    expect(resultSummary(job("upload_backup", { mode: "plain", files_new: 2, files_changed: 1, files_unmodified: 4 })))
      .toBe("2 nuovi, 1 modificati, 4 invariati");
    expect(resultSummary(job("upload_backup", { mode: "encrypted", files: 3, bytes: 2048, data_added: 1024 })))
      .toBe("3 file, 2.0 KB · nuovi dati salvati: 1.0 KB");
    const dry = job("upload_backup", { dry_run: true, files_new: 1 }, { params: { dry_run: true } });
    expect(isDryRun(dry)).toBe(true);
    const ex = job("upload_backup", { files_new: 1, exclusions: [{ item: "a.jpg", reason: "too big" }, { bad: 1 }] }, { status: "succeeded_with_exclusions" });
    expect(exclusionsOf(ex)).toEqual([{ item: "a.jpg", reason: "too big" }]);
  });

  it("partial or historic results give readable text", () => {
    expect(resultSummary(job("library_verify", { checked: 3 }))).toBe("3 file controllati");
    expect(resultSummary(job("upload_backup", { files_new: 2 }))).toBe("2 nuovi");
    expect(resultSummary(job("upload_backup", { recovered: true }))).toBe("backup ritrovato già completato dopo un riavvio");
    expect(resultSummary(job("repo_maintenance", { pruned: "yes" }))).toBeNull();
    expect(resultSummary(job("library_verify", { checked: "3", ok: null }))).toBeNull();
    expect(resultSummary(job("diagnostics", { checks: [{ name: "disk", ok: true, detail: "" }, { name: "restic", ok: false, detail: "" }] })))
      .toBe("1 controlli su 2 superati");
    expect(resultSummary(job("library_verify", undefined))).toBeNull();
  });

  it("the job card and the activity log show the same text, never undefined", async () => {
    const jobs = [
      job("library_verify", { checked: 3, ok: 2 }),
      job("repo_maintenance", { checked: true, pruned: true, read_data_percent: 5 }),
      job("upload_backup", { checked: 3 }, { id: "j-partial" }),
    ];
    const card = mount(JobCard, { props: { job: jobs[1] } });
    expect(card.text()).toContain("repository verificato");
    expect(card.text()).not.toMatch(/undefined|true/);
    expect(mount(JobCard, { props: { job: jobs[0] } }).text()).toContain("2 file su 3 integri");

    fake.on("GET", "/v1/jobs", () => ({ status: 200, body: { jobs } }));
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { template: "<div />" } }] });
    const log = mount(ActivityView, { global: { plugins: [router] } });
    await settle();
    const text = log.text();
    expect(text).toContain("Verifica delle copie: 2 file su 3 integri");
    expect(text).toContain("Manutenzione: repository verificato, dati riletti: 5% · spazio inutilizzato liberato");
    expect(text).toContain("Backup");
    expect(text).not.toMatch(/undefined|file su true/);
    log.unmount();
  });
});
