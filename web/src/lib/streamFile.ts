// A FileSource over a stream that can only be read from the start (adb sync).
// Chunks are cut from one pass in order; asking for an earlier chunk (a retry)
// opens the stream again and skips to it.
import type { FileSource } from "./uploader";

export interface ByteStream {
  read(): Promise<{ done: boolean; value?: Uint8Array }>;
  close(): Promise<void>;
}

const open = new Set<StreamFile>();

export class StreamFile implements FileSource {
  private stream: ByteStream | null = null;
  private pos = 0;
  private rest: Uint8Array | null = null;
  /** How many times the stream was opened (for tests and diagnostics). */
  opened = 0;

  constructor(
    private openStream: () => Promise<ByteStream>,
    readonly size: number,
    readonly lastModified: number,
  ) {}

  async slice(start: number, end: number): Promise<Blob> {
    end = Math.min(end, this.size);
    if (!this.stream || start < this.pos) await this.restart();
    const parts: Uint8Array<ArrayBuffer>[] = [];
    while (this.pos < end) {
      let chunk = this.rest;
      this.rest = null;
      if (!chunk) {
        const r = await this.stream!.read();
        if (r.done || !r.value) {
          await this.close();
          throw new Error("Il file sul telefono è cambiato durante il backup: riprova.");
        }
        chunk = r.value;
      }
      const at = this.pos;
      const from = Math.max(start, at) - at;
      const to = Math.min(end, at + chunk.length) - at;
      if (to > from) parts.push(chunk.slice(from, to));
      if (at + chunk.length > end) {
        this.rest = chunk.subarray(end - at);
        this.pos = end;
      } else {
        this.pos = at + chunk.length;
      }
    }
    if (this.pos >= this.size) await this.close();
    return new Blob(parts);
  }

  private async restart() {
    await this.close();
    this.stream = await this.openStream();
    this.opened++;
    this.pos = 0;
    open.add(this);
  }

  async close() {
    const s = this.stream;
    this.stream = null;
    this.rest = null;
    open.delete(this);
    await s?.close();
  }
}

/** Ends every read still open (after a backup stops). */
export async function closeStreamFiles(): Promise<void> {
  await Promise.all([...open].map((f) => f.close()));
}
