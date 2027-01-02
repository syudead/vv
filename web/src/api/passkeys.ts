import { postJSON, redirectFrom, throttledFailure, type AuthRedirect } from "./auth";
import { apiFetch, request, sendRequest, toRequestFailed } from "./client";
import type { components } from "./gen/openapi";

export type Passkey = components["schemas"]["Passkey"];
type Ceremony = components["schemas"]["PasskeyCeremony"];

/** The browser's dialog was closed, timed out, or found no passkey; browsers do not say which. */
export class PasskeyCancelled extends Error {}

/** This device already holds a passkey for this VVMDM. */
export class PasskeyAlreadyAdded extends Error {}

/** Browsers offer passkeys only on HTTPS with a domain name, or on localhost. */
export function passkeysSupported(): boolean {
  return (
    window.isSecureContext &&
    typeof PublicKeyCredential !== "undefined" &&
    typeof PublicKeyCredential.parseCreationOptionsFromJSON === "function" &&
    typeof PublicKeyCredential.parseRequestOptionsFromJSON === "function" &&
    !isIPAddress(window.location.hostname)
  );
}

function isIPAddress(hostname: string): boolean {
  return hostname.startsWith("[") || /^\d+(\.\d+){3}$/.test(hostname);
}

async function askBrowser(ask: () => Promise<Credential | null>): Promise<unknown> {
  try {
    const credential = await ask();
    if (credential === null) throw new PasskeyCancelled();
    return (credential as PublicKeyCredential).toJSON();
  } catch (error) {
    if (error instanceof DOMException) {
      if (error.name === "NotAllowedError" || error.name === "AbortError") {
        throw new PasskeyCancelled();
      }
      if (error.name === "InvalidStateError") throw new PasskeyAlreadyAdded();
    }
    throw error;
  }
}

export async function passkeyLoginAvailable(signal?: AbortSignal): Promise<boolean> {
  const response = await sendRequest("/api/auth/passkey", { signal });
  if (!response.ok) throw await toRequestFailed(response);
  const body = (await response.json()) as components["schemas"]["PasskeyLogin"];
  return body.available;
}

export async function loginWithPasskey(next?: string): Promise<AuthRedirect> {
  const begun = await sendRequest("/api/auth/passkey/options", { method: "POST" });
  if (!begun.ok) throw await toRequestFailed(begun);
  const { ceremonyId, options } = (await begun.json()) as Ceremony;
  const publicKey = PublicKeyCredential.parseRequestOptionsFromJSON(
    options as unknown as PublicKeyCredentialRequestOptionsJSON,
  );
  const credential = await askBrowser(() => navigator.credentials.get({ publicKey }));
  return redirectFrom(
    await postJSON("/api/auth/passkey", { ceremonyId, credential, next }),
  );
}

export async function listPasskeys(signal?: AbortSignal): Promise<Passkey[]> {
  const list = await request<components["schemas"]["PasskeyList"]>("/api/passkeys", {
    signal,
  });
  return list.items;
}

/** Throws LoginThrottled after too many wrong passwords. */
export async function addPasskey(
  name: string,
  currentPassword: string,
): Promise<Passkey> {
  const begun = await apiFetch(
    "/api/passkeys/options",
    jsonPost({ name, currentPassword }),
  );
  if (begun.status === 429) throw await throttledFailure(begun);
  if (!begun.ok) throw await toRequestFailed(begun);
  const { ceremonyId, options } = (await begun.json()) as Ceremony;
  const publicKey = PublicKeyCredential.parseCreationOptionsFromJSON(
    options as unknown as PublicKeyCredentialCreationOptionsJSON,
  );
  const credential = await askBrowser(() => navigator.credentials.create({ publicKey }));
  return request<Passkey>("/api/passkeys", jsonPost({ ceremonyId, credential }));
}

function jsonPost(body: unknown): RequestInit {
  return {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  };
}

/** Deleting an absent ID succeeds. */
export async function deletePasskey(id: number): Promise<void> {
  const response = await apiFetch(`/api/passkeys/${String(id)}`, { method: "DELETE" });
  if (!response.ok) throw await toRequestFailed(response);
}
