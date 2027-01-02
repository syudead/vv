import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Passkey } from "../api/passkeys";
import { t } from "../i18n";
import { browserCredential, stubPasskeys } from "../testing/passkeys";
import { ToastProvider } from "../ui/Toast";
import PasskeysSection from "./PasskeysSection";

const text = t.settings.passkeys;

function json(body: unknown, status = 200): Response {
  return new Response(status === 204 ? null : JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", "X-VV-Audience": "owner" },
  });
}

function passkey(id: number, name: string): Passkey {
  return {
    id,
    name,
    domain: "vv.example.com",
    createdAt: "2026-12-01T00:00:00Z",
    lastUsedAt: null,
  };
}

describe("PasskeysSection", () => {
  const fetchMock = vi.fn<typeof fetch>();
  let items: Passkey[];
  let options: () => Response;

  beforeEach(() => {
    items = [];
    options = () => json({ ceremonyId: "c1", options: { challenge: "abc" } });
    fetchMock.mockImplementation((input, init) => {
      const call = `${init?.method ?? "GET"} ${String(input)}`;
      if (call === "GET /api/passkeys") return Promise.resolve(json({ items }));
      if (call === "POST /api/passkeys/options") return Promise.resolve(options());
      if (call === "POST /api/passkeys") {
        return Promise.resolve(json(passkey(2, "Phone"), 201));
      }
      if (call === "DELETE /api/passkeys/1") return Promise.resolve(json(null, 204));
      throw new Error(`unexpected request: ${call}`);
    });
    vi.stubGlobal("fetch", fetchMock);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  const renderSection = () =>
    render(
      <ToastProvider>
        <PasskeysSection />
      </ToastProvider>,
    );

  async function submitDialog() {
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: text.add }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText(text.name), "Phone");
    await user.type(
      within(dialog).getByLabelText(t.settings.account.currentPassword),
      "secret",
    );
    await user.click(within(dialog).getByRole("button", { name: text.add }));
    return dialog;
  }

  const body = (path: string) =>
    JSON.parse(
      String(
        fetchMock.mock.calls.find(
          ([input, init]) => input === path && init?.method === "POST",
        )?.[1]?.body,
      ),
    ) as unknown;

  it("パスワードを確かめてから作り、一覧に足す", async () => {
    const { create } = stubPasskeys();
    create.mockResolvedValue(browserCredential);
    renderSection();
    await submitDialog();

    expect(await screen.findByText("Phone")).toBeDefined();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(body("/api/passkeys/options")).toEqual({
      name: "Phone",
      currentPassword: "secret",
    });
    expect(create).toHaveBeenCalledWith({ publicKey: { challenge: "abc" } });
    expect(body("/api/passkeys")).toEqual({ ceremonyId: "c1", credential: { id: "x" } });
  });

  it("パスワードが違えばその欄に出し、ブラウザには尋ねない", async () => {
    const { create } = stubPasskeys();
    options = () => json({ code: "invalid_credentials", message: "" }, 403);
    renderSection();
    const dialog = await submitDialog();

    expect(
      await within(dialog).findByText(t.settings.account.currentPasswordWrong),
    ).toBeDefined();
    expect(create).not.toHaveBeenCalled();
  });

  it.each([
    ["取り消し", "NotAllowedError", text.cancelled],
    ["登録済みの端末", "InvalidStateError", text.alreadyAdded],
  ])("%s はダイアログの中で知らせる", async (_, name, message) => {
    const { create } = stubPasskeys();
    create.mockRejectedValue(new DOMException("", name));
    renderSection();
    const dialog = await submitDialog();
    expect(await within(dialog).findByText(message)).toBeDefined();
  });

  it("使えないアドレスでは追加の代わりに条件を示し、一覧と削除は残す", async () => {
    items = [passkey(1, "Laptop")];
    renderSection();
    const user = userEvent.setup();

    await user.click(
      await screen.findByRole("button", { name: text.deleteNamed("Laptop") }),
    );
    expect(screen.queryByRole("button", { name: text.add })).toBeNull();
    expect(screen.getByText(text.unsupported)).toBeDefined();
    await user.click(
      within(screen.getByRole("alertdialog")).getByRole("button", { name: text.delete }),
    );
    await waitFor(() => expect(screen.queryByText("Laptop")).toBeNull());
  });
});
