import { describe, expect, it } from "vitest";
import { StreamFile, type ByteStream } from "./streamFile";

const text = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";
/** Serves text in uneven pieces, like a USB stream. */
function source(content = text, pieces = [5, 1, 7, 3, 20]) {
  const state = { closed: 0 };
  const open = async (): Promise<ByteStream> => {
    let at = 0;
    let i = 0;
    return {
      read: async () => {
        if (at >= content.length) return { done: true };
        const n = pieces[i++ % pieces.length];
        const value = new TextEncoder().encode(content.slice(at, at + n));
        at += n;
        return { done: false, value };
      },
      close: async () => void state.closed++,
    };
  };
  return { open, state };
}
const read = async (f: StreamFile, a: number, b: number) => (await f.slice(a, b)).text();

describe("StreamFile", () => {
  it("cuts consecutive chunks from one pass", async () => {
    const s = source();
    const f = new StreamFile(s.open, text.length, 0);
    expect([await read(f, 0, 4), await read(f, 4, 10), await read(f, 10, 26)]).toEqual(["ABCD", "EFGHIJ", "KLMNOPQRSTUVWXYZ"]);
    expect(f.opened).toBe(1);
    expect(s.state.closed).toBe(1); // closed at the end of the file
  });

  it("starts from an offset (resume) by skipping", async () => {
    const f = new StreamFile(source().open, text.length, 0);
    expect(await read(f, 12, 20)).toBe("MNOPQRST");
  });

  it("opens again for an earlier chunk (retry)", async () => {
    const f = new StreamFile(source().open, text.length, 0);
    await read(f, 0, 10);
    expect(await read(f, 5, 10)).toBe("FGHIJ");
    expect(f.opened).toBe(2);
  });

  it("fails when the file got shorter", async () => {
    const f = new StreamFile(source("ABC").open, 10, 0);
    await expect(read(f, 0, 10)).rejects.toThrow(/cambiato/);
  });
});
