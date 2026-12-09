import { describe, expect, it } from "vitest";
import { parseInfo } from "./androidInfo";
import sample from "../test/fixtures/android-info.txt?raw";

// Same sample as the server's test (internal/android/android_test.go).

describe("parseInfo", () => {
  it("reads identity, battery and storage like the server", () => {
    expect(parseInfo(sample)).toEqual({
      serial: "37211FDH2000AB", platform: "android", connection: "usb", state: "ready",
      model: "Pixel 8", os_version: "Android 15", name: "Pixel di Giulia",
      battery: 81, charging: true, storage_total: 115412312 * 1024, storage_free: 51286880 * 1024,
    });
  });
  it("prefers the marketing name", () => {
    expect(parseInfo(sample.replace("@vendormarket\n", "@vendormarket\nGalaxy S23 Ultra\n")).model).toBe("Galaxy S23 Ultra");
  });
  it("tolerates empty output", () => {
    expect(parseInfo("")).toEqual({ serial: "", platform: "android", connection: "usb", state: "ready" });
  });
});
