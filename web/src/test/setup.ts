// Runs before every test file, before the app's modules are imported: openapi-fetch
// keeps the fetch and Request it finds when the client is created.
import { afterEach, beforeEach } from "vitest";
import { FakeEventSource, FakeXHR, fakeFetch, resetFake } from "./fakeApi";

// Node's Request needs an absolute URL; the browser resolves "/v1/..." against the page.
const NodeRequest = globalThis.Request;
class PageRequest extends NodeRequest {
  constructor(input: RequestInfo | URL, init?: RequestInit) {
    super(typeof input === "string" && input.startsWith("/") ? new URL(input, location.origin) : input, init);
  }
}
globalThis.Request = PageRequest as typeof Request;
globalThis.fetch = fakeFetch as typeof fetch;
globalThis.XMLHttpRequest = FakeXHR as unknown as typeof XMLHttpRequest;
globalThis.EventSource = FakeEventSource as unknown as typeof EventSource;

beforeEach(() => {
  resetFake();
  localStorage.clear();
});
afterEach(() => {
  localStorage.clear();
});
