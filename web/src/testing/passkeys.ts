import { vi } from "vitest";

/** jsdom has no WebAuthn; stub what passkeysSupported checks and return the two browser calls. */
export function stubPasskeys() {
  const create = vi.fn<(options: unknown) => Promise<unknown>>();
  const get = vi.fn<(options: unknown) => Promise<unknown>>();
  const parse = (options: unknown) => options;
  vi.stubGlobal("isSecureContext", true);
  vi.stubGlobal("PublicKeyCredential", {
    parseCreationOptionsFromJSON: parse,
    parseRequestOptionsFromJSON: parse,
  });
  Object.defineProperty(navigator, "credentials", {
    value: { create, get },
    configurable: true,
  });
  return { create, get };
}

export const browserCredential = { toJSON: () => ({ id: "x" }) };
