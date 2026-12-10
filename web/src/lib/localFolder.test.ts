import { describe, expect, it } from "vitest";
import { safeName, unchangedIn } from "./localFolder";

describe("local folder", () => {
  it("makes names Chrome refuses acceptable, keeping the rest", () => {
    expect(safeName("🏋️‍♂️ Diario Allenamento.md")).toBe("🏋️♂️ Diario Allenamento.md"); // the zero-width joiner goes
    expect(safeName('a<b>:c"d|e?f*.txt')).toBe("a_b__c_d_e_f_.txt");
    expect(safeName("fine. ")).toBe("fine");
    expect(safeName("‍")).toBe("_");
    expect(safeName("IMG_0001.jpg")).toBe("IMG_0001.jpg");
  });

  it("counts a file as copied only with the same size and phone time", () => {
    const index = { "Foto/a.jpg": { size: 10, mtime: 5 }, "Foto/b.jpg": { size: 10, mtime: 5 } };
    const got = unchangedIn(index, [
      { archivePath: "Foto/a.jpg", size: 10, mtime: 5 },
      { archivePath: "Foto/b.jpg", size: 11, mtime: 5 },
      { archivePath: "Foto/c.jpg", size: 10, mtime: 5 },
    ]);
    expect([...got]).toEqual(["Foto/a.jpg"]);
  });
});
