import { describe, expect, it, vi } from "vitest";
import { mount } from "@vue/test-utils";
import { fake } from "../test/fakeApi";
import { settle } from "../test/mountApp";
import { kindOf, phoneOrigin, sortItems, thumbUrl, downloadUrl, type FileItem } from "../lib/fileItems";
import FileBrowser from "./FileBrowser.vue";
import FilePreview from "./FilePreview.vue";

HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) {
  this.open = true;
};
HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) {
  this.open = false;
  this.dispatchEvent(new Event("close"));
};

const file = (path: string, size = 10, mtime = "2026-01-01T00:00:00Z"): FileItem => {
  const name = path.split("/").pop()!;
  return { path, name, dir: path.split("/").slice(0, -1).join("/"), kind: kindOf(name), size, mtime };
};
const folder = (path: string): FileItem => ({ ...file(path), kind: "folder", size: 0 });

describe("file items", () => {
  it("knows kinds, sorts folders first and builds URLs", () => {
    expect([kindOf("a.HEIC"), kindOf("b.mp4"), kindOf("c.pdf"), kindOf("d.m4a"), kindOf("e.bin")]).toEqual(["image", "video", "pdf", "audio", "other"]);
    const items = [file("b.jpg", 5, "2026-03-01T00:00:00Z"), folder("z"), file("a10.jpg", 50), file("a9.jpg", 1)];
    expect(sortItems(items, "name").map((i) => i.name)).toEqual(["z", "a9.jpg", "a10.jpg", "b.jpg"]);
    expect(sortItems(items, "size").map((i) => i.name)).toEqual(["z", "a10.jpg", "b.jpg", "a9.jpg"]);
    expect(sortItems(items, "date")[1].name).toBe("b.jpg");
    expect(thumbUrl("Pixel 8", file("Foto/x y.jpg"))).toContain("/v1/library/Pixel%208/thumb?path=%2FFoto%2Fx%20y.jpg");
    expect(downloadUrl("P", "a.jpg", "v1")).toContain("download=1");
    expect(phoneOrigin("WhatsApp/Media/x.jpg")?.sure).toBe(true);
  });
});

describe("file browser", () => {
  it("opens folders, previews files and deletes a selection", async () => {
    const deleted: string[][] = [];
    fake.on("POST", "/v1/library/{device}/delete", (req) => {
      deleted.push(req.body.paths);
      return { status: 200, body: { deleted: req.body.paths.length, bytes: 0 } };
    });
    const w = mount(FileBrowser, {
      props: { device: "Pixel 8", items: [folder("Foto"), file("a.jpg"), file("note.txt")], scope: "/" },
    });
    expect(w.findAll(".folder-btn").map((b) => b.text())).toEqual(["Foto"]);
    expect(w.findAll("img")).toHaveLength(1); // only the photo has a thumbnail
    await w.find(".folder-btn").trigger("click");
    expect(w.emitted("open")?.[0]).toEqual(["Foto"]);
    await w.findAll(".tile-btn")[1].trigger("click");
    const [it, list] = w.emitted("preview")![0] as [FileItem, FileItem[]];
    expect(it.name).toBe("note.txt");
    expect(list.map((f) => f.name)).toEqual(["a.jpg", "note.txt"]); // folders are not in the viewer

    await w.findAll(".tile-check")[0].setValue(true);
    expect(w.text()).toContain("1 selezionati");
    await w.findAll(".tile-btn")[1].trigger("click"); // while selecting, a click selects
    expect(w.text()).toContain("2 selezionati");
    vi.spyOn(window, "confirm").mockReturnValue(true);
    await w.findAll("button").find((b) => b.text().includes("Elimina"))!.trigger("click");
    await settle();
    expect(deleted).toEqual([["a.jpg", "note.txt"]]);
    expect(w.emitted("deleted")).toHaveLength(1);
    expect(w.text()).not.toContain("selezionati");

    await w.setProps({ scope: "/Foto" });
    expect(w.find(".tile-check:checked").exists()).toBe(false);
  });

  it("remembers the list layout", async () => {
    const w = mount(FileBrowser, { props: { device: "P", items: [file("a.jpg")], scope: "/" } });
    await w.find("button[title=Elenco]").trigger("click");
    expect(w.find("table.list").exists()).toBe(true);
    expect(localStorage.getItem("wub.fm.layout")).toBe("list");
  });
});

describe("file preview", () => {
  it("shows the photo, its details and an earlier version, and moves with the arrows", async () => {
    fake.on("GET", "/v1/library/{device}/info", (req) => ({
      status: 200,
      body: {
        path: req.query.get("path"),
        name: "a.jpg",
        size: 2048,
        modified_at: "2026-01-01T00:00:00Z",
        backed_up_at: "2026-02-01T00:00:00Z",
        sha256: "ab".repeat(32),
        category: "photos",
        versions: [{ version: "v1", size: 1000, modified_at: "2025-12-01T00:00:00Z", archived_at: "2026-01-01T00:00:00Z" }],
        media: { kind: "image", mime: "image/jpeg", width: 4000, height: 3000, camera: "Google Pixel 8", lat: 45.5, lon: 9.2, viewable: true, thumbnail: true },
      },
    }));
    const w = mount(FilePreview, { props: { device: "Pixel 8", serverFolder: "/srv/u", fromPhone: true }, attachTo: document.body });
    w.vm.open(file("Foto/a.jpg"), [file("Foto/a.jpg"), file("Foto/b.jpg")]);
    await settle();
    expect(w.find("img.media").attributes("src")).toContain("/view?path=%2FFoto%2Fa.jpg");
    await w.find("button[aria-label=Informazioni]").trigger("click");
    const text = w.text();
    expect(text).toContain("Google Pixel 8");
    expect(text).toContain("4000 × 3000 (12.0 MP)");
    expect(text).toContain("/srv/u/Pixel 8/Foto/a.jpg");
    expect(w.find("a[href*=openstreetmap]").exists()).toBe(true);

    await w.findAll("button").find((b) => b.text() === "Vedi")!.trigger("click");
    expect(w.find("img.media").attributes("src")).toContain("version=v1");
    expect(w.text()).toContain("Torna alla versione attuale");

    await w.find("dialog").trigger("keydown", { key: "ArrowRight" });
    await settle();
    expect(w.text()).toContain("2 di 2");
    expect(w.find("img.media").attributes("src")).not.toContain("version=");
    w.unmount();
  });

  it("offers a download for what the browser cannot show", async () => {
    fake.on("GET", "/v1/library/{device}/info", () => ({
      status: 200,
      body: { path: "/x.bin", name: "x.bin", size: 5, modified_at: "2026-01-01T00:00:00Z", sha256: "", category: "other", versions: [], media: { kind: "other", mime: "", viewable: false, thumbnail: false } },
    }));
    const w = mount(FilePreview, { props: { device: "P" }, attachTo: document.body });
    w.vm.open(file("x.bin"), [file("x.bin")]);
    await settle();
    expect(w.text()).toContain("Anteprima non disponibile");
    expect(w.find(".no-preview a").attributes("href")).toContain("/v1/library/P/download");
    w.unmount();
  });
});
