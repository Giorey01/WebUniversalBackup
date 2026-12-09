import { describe, expect, it } from "vitest";
import { place, sectionOf, skipped, type PhoneEntry } from "./phoneSections";

const mid = (y: number, m: number) => Date.UTC(y, m - 1, 15, 12) / 1000; // mid-month: no time zone edge
const e = (path: string, mtime = mid(2026, 3), size = 10): PhoneEntry => ({ path, size, mtime });
const paths = (list: PhoneEntry[], layout: "album" | "date") => Object.fromEntries(place(list, layout).map((p) => [p.path, p.archivePath]));

describe("phone sections", () => {
  it("finds the section by the longest root", () => {
    expect(sectionOf("DCIM/Camera/IMG_1.jpg")?.section).toBe("photos");
    expect(sectionOf("Android/media/com.whatsapp/WhatsApp/Media/WhatsApp Images/IMG-1.jpg")).toEqual({
      section: "chats", root: "Android/media/com.whatsapp/WhatsApp/Media",
    });
    expect(sectionOf("Download/a.pdf")?.section).toBe("downloads");
    expect(sectionOf("Android/data/com.app/x")).toBeNull();
    expect(sectionOf("DCIMX/a.jpg")).toBeNull();
  });

  it("skips hidden and temporary names", () => {
    for (const n of [".thumbnails", ".trashed-1712-IMG.jpg", ".pending-1-IMG.jpg", ".nomedia", ".Statuses"]) expect(skipped(n)).toBe(true);
    expect(skipped("IMG_1.jpg")).toBe(false);
  });

  it("lays photos out by album", () => {
    expect(paths([
      e("DCIM/Camera/IMG_1.jpg"), e("DCIM/Camera/2025/IMG_0.jpg"), e("Pictures/Screenshots/S1.png"),
      e("Pictures/Instagram/I1.jpg"), e("DCIM/loose.jpg"), e("Movies/clip.mp4"),
      e("Documents/cv.pdf"), e("Download/a.zip"), e("Music/Band/song.mp3"),
      e("Android/media/com.whatsapp/WhatsApp/Media/WhatsApp Images/IMG-1.jpg"),
      e("Android/media/com.whatsapp.w4b/WhatsApp Business/Media/WhatsApp Documents/d.pdf"),
      e("Telegram/Telegram Images/t.jpg"),
    ], "album")).toEqual({
      "DCIM/Camera/IMG_1.jpg": "Foto/Fotocamera/IMG_1.jpg",
      "DCIM/Camera/2025/IMG_0.jpg": "Foto/Fotocamera/2025/IMG_0.jpg",
      "Pictures/Screenshots/S1.png": "Foto/Screenshot/S1.png",
      "Pictures/Instagram/I1.jpg": "Foto/Instagram/I1.jpg",
      "DCIM/loose.jpg": "Foto/Fotocamera/loose.jpg",
      "Movies/clip.mp4": "Foto/Video/clip.mp4",
      "Documents/cv.pdf": "Documenti/cv.pdf",
      "Download/a.zip": "Download/a.zip",
      "Music/Band/song.mp3": "Audio/Musica/Band/song.mp3",
      "Android/media/com.whatsapp/WhatsApp/Media/WhatsApp Images/IMG-1.jpg": "WhatsApp/WhatsApp Images/IMG-1.jpg",
      "Android/media/com.whatsapp.w4b/WhatsApp Business/Media/WhatsApp Documents/d.pdf": "WhatsApp Business/WhatsApp Documents/d.pdf",
      "Telegram/Telegram Images/t.jpg": "Telegram/Telegram Images/t.jpg",
    });
  });

  it("lays photos out by year and month, keeping clashing names", () => {
    const list = [
      e("Pictures/Screenshots/IMG_1.jpg", mid(2026, 3)), e("DCIM/Camera/IMG_1.jpg", mid(2026, 3)),
      e("Pictures/Edits/IMG_1.jpg", mid(2026, 3)), e("DCIM/Camera/IMG_2.jpg", mid(2025, 11)),
    ];
    const got = paths(list, "date");
    expect(got).toEqual({
      "DCIM/Camera/IMG_1.jpg": "Foto/2026/03/IMG_1.jpg",
      "Pictures/Edits/IMG_1.jpg": "Foto/2026/03/IMG_1 (Edits).jpg",
      "Pictures/Screenshots/IMG_1.jpg": "Foto/2026/03/IMG_1 (Screenshot).jpg",
      "DCIM/Camera/IMG_2.jpg": "Foto/2025/11/IMG_2.jpg",
    });
    // Same listing, any order: same names.
    expect(paths([...list].reverse(), "date")).toEqual(got);
  });

  it("never gives two files the same path", () => {
    const list = [e("DCIM/A/x.jpg"), e("Pictures/A/x.jpg"), e("Movies/A/x.jpg"), e("DCIM/A x/x.jpg")];
    const out = place(list, "date").map((p) => p.archivePath);
    expect(new Set(out).size).toBe(out.length);
  });
});
