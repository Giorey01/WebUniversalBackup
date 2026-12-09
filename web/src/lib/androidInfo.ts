// Reads an Android phone's identity, system, battery and storage with one shell
// command. Same command and parsing as the server (internal/android/info.go).
import type { Sighting } from "../api/client";

export const INFO_COMMAND =
  "echo @serial; getprop ro.serialno; " +
  "echo @model; getprop ro.product.model; " +
  "echo @market; getprop ro.product.marketname; " +
  "echo @vendormarket; getprop ro.product.vendor.marketname; " +
  "echo @release; getprop ro.build.version.release; " +
  "echo @name; settings get global device_name; " +
  "echo @battery; dumpsys battery; " +
  "echo @df; df -k /data";

export function parseInfo(out: string): Sighting {
  const sections = new Map<string, string[]>();
  let key = "";
  for (const line of out.replace(/\r/g, "").split("\n")) {
    if (line.startsWith("@") && !line.includes(" ")) {
      key = line.slice(1);
      continue;
    }
    if (key) sections.set(key, [...(sections.get(key) ?? []), line]);
  }
  const first = (k: string) => (sections.get(k) ?? []).map((l) => l.trim()).find((v) => v && v !== "null") ?? "";

  const s: Sighting = { serial: first("serial"), platform: "android", connection: "usb", state: "ready" };
  const model = first("market") || first("vendormarket") || first("model");
  if (model) s.model = model;
  const release = first("release");
  if (release) s.os_version = "Android " + release;
  const name = first("name");
  if (name) s.name = name;

  let powered = false;
  for (const l of sections.get("battery") ?? []) {
    const i = l.indexOf(":");
    if (i < 0) continue;
    const k = l.slice(0, i).trim();
    const v = l.slice(i + 1).trim();
    if (k === "level" && /^\d+$/.test(v)) s.battery = Number(v);
    else if (["AC powered", "USB powered", "Wireless powered", "Dock powered"].includes(k)) powered ||= v === "true";
    else if (k === "status") s.charging = v === "2" || v === "5"; // charging, full
  }
  if (s.charging === undefined && s.battery !== undefined) s.charging = powered;

  for (const l of sections.get("df") ?? []) {
    const f = l.trim().split(/\s+/);
    if (f.length < 4 || f[0] === "Filesystem") continue;
    const total = Number(f[1]);
    const avail = Number(f[3]);
    if (Number.isInteger(total) && Number.isInteger(avail) && total > 0) {
      s.storage_total = total * 1024;
      s.storage_free = avail * 1024;
    }
  }
  return s;
}
