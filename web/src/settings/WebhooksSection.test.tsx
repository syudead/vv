import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { Webhook } from "../api/client";
import { ToastProvider } from "../ui/Toast";
import WebhooksSection from "./WebhooksSection";

const SECRET = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw";

const registered: Webhook = {
  id: 1,
  url: "http://a.test/hook",
  events: ["video.added"],
  enabled: true,
  createdAt: "2026-09-21T06:04:00Z",
  lastDelivery: { at: "2026-09-21T06:04:00Z", delivered: false, status: 500 },
};

function json(body: unknown, status = 200): Response {
  return new Response(status === 204 ? null : JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

/** Answers the list with stored and every write with what answer returns, keeping the writes. */
function renderSection(stored: Webhook[], answer: (method: string) => Response) {
  const writes: { method: string; url: string; body: unknown }[] = [];
  vi.stubGlobal("fetch", (input: RequestInfo | URL, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    if (method === "GET") return Promise.resolve(json({ items: stored }));
    const body =
      typeof init?.body === "string" ? (JSON.parse(init.body) as unknown) : null;
    writes.push({ method, url: String(input), body });
    return Promise.resolve(answer(method));
  });
  render(
    <ToastProvider>
      <WebhooksSection />
    </ToastProvider>,
  );
  return writes;
}

afterEach(() => vi.unstubAllGlobals());

describe("WebhooksSection", () => {
  it("adds a webhook and shows its signing key once", async () => {
    const user = userEvent.setup();
    const created = { ...registered, lastDelivery: null };
    const writes = renderSection([], () =>
      json({ webhook: created, secret: SECRET }, 201),
    );
    await user.click(await screen.findByRole("button", { name: "Add webhook" }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText("URL"), created.url);
    await user.click(within(dialog).getByLabelText("Video updated"));
    await user.click(within(dialog).getByLabelText("Video removed"));
    await user.click(within(dialog).getByRole("button", { name: "Add" }));

    await screen.findByText(SECRET);
    expect(writes).toEqual([
      {
        method: "POST",
        url: "/api/webhooks",
        body: { url: created.url, events: ["video.added"], secret: "" },
      },
    ]);
    screen.getByText("Nothing sent since VVMDM started");
    await user.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.queryByText(SECRET)).toBeNull();
  });

  it("shows a failed delivery and switches the webhook off", async () => {
    const user = userEvent.setup();
    const writes = renderSection([registered], () =>
      json({ ...registered, enabled: false }),
    );
    await screen.findByText(/HTTP 500/);
    await user.click(screen.getByRole("switch"));
    await waitFor(() =>
      expect(screen.getByRole("switch").getAttribute("aria-checked")).toBe("false"),
    );
    expect(writes[0]).toEqual({
      method: "PUT",
      url: "/api/webhooks/1",
      body: { url: registered.url, events: registered.events, enabled: false },
    });
  });

  it("keeps the edit dialog open with the reason for a refused URL", async () => {
    const user = userEvent.setup();
    renderSection([registered], () =>
      json(
        { code: "invalid_request", reason: "webhook_url_invalid", message: "bad URL" },
        400,
      ),
    );
    await user.click(await screen.findByRole("button", { name: /^Edit/ }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    const reason = await within(dialog).findByText(
      "Enter a URL that starts with http:// or https://.",
    );
    expect(reason.closest("[role=dialog]")).toBe(dialog);
  });

  it("deletes a webhook after confirmation", async () => {
    const user = userEvent.setup();
    const writes = renderSection([registered], () => json(null, 204));
    await user.click(await screen.findByRole("button", { name: /^Delete/ }));
    const dialog = screen.getByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));
    await screen.findByText("No webhooks yet");
    expect(writes[0]).toMatchObject({ method: "DELETE", url: "/api/webhooks/1" });
  });
});
