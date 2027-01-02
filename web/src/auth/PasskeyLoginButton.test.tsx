import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { t } from "../i18n";
import { browserCredential, stubPasskeys } from "../testing/passkeys";
import LoginPage from "./LoginPage";
import { assignPage } from "./pageNavigation";

vi.mock("./pageNavigation", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./pageNavigation")>()),
  assignPage: vi.fn(),
}));

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("PasskeyLoginButton", () => {
  const fetchMock = vi.fn<typeof fetch>();
  let browser: ReturnType<typeof stubPasskeys>;
  let available: boolean;
  let finish: () => Response;

  beforeEach(() => {
    browser = stubPasskeys();
    available = true;
    finish = () => json({ redirectTo: "/tags" });
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url === "/api/auth/passkey/options") {
        return Promise.resolve(json({ ceremonyId: "c1", options: { challenge: "abc" } }));
      }
      return Promise.resolve(
        fetchMock.mock.lastCall?.[1]?.method === "POST" ? finish() : json({ available }),
      );
    });
    vi.stubGlobal("fetch", fetchMock);
    vi.mocked(assignPage).mockClear();
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    fetchMock.mockReset();
  });

  const renderLogin = () =>
    render(
      <MemoryRouter initialEntries={["/login?next=%2Ftags"]}>
        <LoginPage />
      </MemoryRouter>,
    );
  const press = async () =>
    userEvent.click(await screen.findByRole("button", { name: t.auth.login.passkey }));

  it("ブラウザの応答を手続きの ID と next とともに送り、返された先へ移る", async () => {
    browser.get.mockResolvedValue(browserCredential);
    renderLogin();
    await press();

    await waitFor(() => expect(assignPage).toHaveBeenCalledWith("/tags"));
    expect(browser.get).toHaveBeenCalledWith({ publicKey: { challenge: "abc" } });
    expect(JSON.parse(String(fetchMock.mock.lastCall?.[1]?.body))).toEqual({
      ceremonyId: "c1",
      credential: { id: "x" },
      next: "/tags",
    });
  });

  it("このアドレスのパスキーが無ければボタンを出さない", async () => {
    available = false;
    renderLogin();
    await waitFor(() => expect(fetchMock).toHaveBeenCalledOnce());
    expect(screen.queryByRole("button", { name: t.auth.login.passkey })).toBeNull();
  });

  it("取り消すと知らせ、パスワードでもう一度ログインできる", async () => {
    browser.get.mockRejectedValue(new DOMException("", "NotAllowedError"));
    renderLogin();
    await press();

    expect((await screen.findByRole("alert")).textContent).toBe(
      t.auth.login.passkeyCancelled,
    );
    const submit = screen.getByRole("button", { name: t.auth.login.submit });
    expect((submit as HTMLButtonElement).disabled).toBe(false);
  });

  it("サーバーが拒んだときはパスキーの文を出す", async () => {
    browser.get.mockResolvedValue(browserCredential);
    finish = () => json({ code: "invalid_credentials", message: "" }, 401);
    renderLogin();
    await press();

    expect((await screen.findByRole("alert")).textContent).toBe(
      t.auth.login.passkeyRejected,
    );
  });
});
