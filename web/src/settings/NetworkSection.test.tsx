import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { NetworkSettings } from "../api/client";
import { enablePseudoLocale, expectCatalogTextOnly } from "../i18n/pseudo";
import NetworkSection from "./NetworkSection";

const NETWORK = "/api/settings/network";
const ADDRESS = "http://192.168.1.20:47880/";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const notFound = () => json({ code: "not_found", message: "not found" }, 404);
const serverError = () => json({ code: "internal", message: "x" }, 500);

function settings(values: Partial<NetworkSettings> = {}): NetworkSettings {
  return { lanAccess: false, port: 47880, addresses: [], ...values };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

function lanSwitch(): HTMLElement {
  return screen.getByRole("switch", { name: "Allow connections from the local network" });
}

type Handler = (init?: RequestInit) => Response | Promise<Response>;

describe("NetworkSection", () => {
  const fetchMock = vi.fn<typeof fetch>();

  function serve(network: Handler) {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url === NETWORK) return Promise.resolve(network(init));
      throw new Error(`unexpected request: ${url}`);
    });
  }

  const putCalls = (url: string) =>
    fetchMock.mock.calls.filter(
      ([input, init]) => String(input) === url && init?.method === "PUT",
    );

  beforeEach(() => vi.stubGlobal("fetch", fetchMock));
  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  it("renders nothing until the request answers", async () => {
    const network = deferred<Response>();
    serve(() => network.promise);
    const { container } = render(<NetworkSection />);

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    expect(container.innerHTML).toBe("");
    network.resolve(notFound());
    expect(await screen.findByRole("heading", { name: "Local network" })).toBeDefined();
  });

  it("says LAN access is in the desktop app outside it (404)", async () => {
    serve(notFound);
    render(<NetworkSection />);

    expect(
      await screen.findByRole("heading", { level: 2, name: "Local network" }),
    ).toBeDefined();
    expect(screen.getByText("Who can connect to VVMDM.")).toBeDefined();
    expect(
      screen.getByText(/LAN access is set in the Windows desktop app\./),
    ).toBeDefined();
    expect(screen.queryByRole("switch")).toBeNull();
    expect(screen.queryByText("Before you turn this on")).toBeNull();
  });

  it("shows the caution and no addresses while LAN access is off", async () => {
    serve(() => json(settings()));
    render(<NetworkSection />);

    expect(
      await screen.findByRole("heading", { level: 2, name: "Local network" }),
    ).toBeDefined();
    expect(lanSwitch().getAttribute("aria-checked")).toBe("false");
    expect(screen.getByText("Before you turn this on")).toBeDefined();
    expect(
      screen.getByText(/Windows Firewall asks, allow VVMDM on private networks/),
    ).toBeDefined();
    expect(screen.getByText(/uses HTTP, so passwords travel unencrypted/)).toBeDefined();
    expect(
      screen.queryByRole("list", { name: /Open one of these addresses/ }),
    ).toBeNull();
  });

  it("sends PUT with the switch and lists the returned addresses", async () => {
    const put = deferred<Response>();
    serve((init) => (init?.method === "PUT" ? put.promise : json(settings())));
    const user = userEvent.setup();
    render(<NetworkSection />);

    await screen.findByRole("switch");
    await user.click(lanSwitch());

    expect(fetchMock).toHaveBeenCalledWith(
      NETWORK,
      expect.objectContaining({
        method: "PUT",
        body: JSON.stringify({ lanAccess: true }),
      }),
    );
    expect(lanSwitch().getAttribute("aria-checked")).toBe("true");
    expect(lanSwitch().getAttribute("aria-disabled")).toBe("true");
    await user.click(lanSwitch());
    expect(putCalls(NETWORK)).toHaveLength(1);

    put.resolve(json(settings({ lanAccess: true, addresses: [ADDRESS] })));
    const list = await screen.findByRole("list", { name: /Open one of these addresses/ });
    expect(list.textContent).toBe(ADDRESS);
    expect(lanSwitch().getAttribute("aria-checked")).toBe("true");
    expect(lanSwitch().getAttribute("aria-disabled")).toBeNull();
    expect(screen.queryByText("Before you turn this on")).toBeNull();
  });

  it("lists the addresses when LAN access is already on", async () => {
    serve(() =>
      json(settings({ lanAccess: true, addresses: [ADDRESS, "http://10.0.0.5:47880/"] })),
    );
    render(<NetworkSection />);

    const list = await screen.findByRole("list", { name: /Open one of these addresses/ });
    expect(list.querySelectorAll("li")).toHaveLength(2);
    expect(lanSwitch().getAttribute("aria-checked")).toBe("true");
  });

  it("says so when LAN access is on but there is no address", async () => {
    serve(() => json(settings({ lanAccess: true })));
    render(<NetworkSection />);

    expect(
      await screen.findByText(/has no local network address right now/),
    ).toBeDefined();
  });

  it("shows the error and puts the switch back on 409 listen_failed", async () => {
    serve((init) =>
      init?.method === "PUT"
        ? json({ code: "conflict", reason: "listen_failed", message: "x" }, 409)
        : json(settings()),
    );
    const user = userEvent.setup();
    render(<NetworkSection />);

    await screen.findByRole("switch");
    await user.click(lanSwitch());

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toBe(
      "Couldn't change the setting: vv couldn't change who can connect, so the previous setting is kept.",
    );
    expect(lanSwitch().getAttribute("aria-checked")).toBe("false");
    expect(screen.getByText("Before you turn this on")).toBeDefined();
  });

  it("shows a retryable error when the settings cannot be loaded", async () => {
    let failing = true;
    serve(() => (failing ? serverError() : json(settings())));
    const user = userEvent.setup();
    render(<NetworkSection />);

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toMatch(/^Couldn't load the network settings: /);
    expect(screen.getAllByRole("button", { name: "Retry" })).toHaveLength(1);
    failing = false;
    await user.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("switch")).toBeDefined();
  });

  it("renders only catalog text", async () => {
    enablePseudoLocale();
    serve((init) =>
      init?.method === "PUT"
        ? json({ code: "conflict", reason: "listen_failed", message: "x" }, 409)
        : json(settings()),
    );
    const user = userEvent.setup();
    const { container } = render(<NetworkSection />);

    const toggle = await screen.findByRole("switch");
    expectCatalogTextOnly(container);
    await user.click(toggle);
    await screen.findByRole("alert");
    expectCatalogTextOnly(container);
  });
});
