import { expect, test } from "@playwright/test";

import { ownerAccount } from "./owner-account";

// Verify browser cookie login through the Vite proxy with an independent session. See docs/design-docs/web-testing.md for lower-level auth coverage.
test.use({ storageState: { cookies: [], origins: [] } });

test("ゲストで設定画面を開くとログイン画面になり、ログインすると設定画面に戻る", async ({
  page,
}) => {
  await page.goto("/settings");
  await expect(page).toHaveURL("/login?next=%2Fsettings");

  await page.getByLabel("Username").fill(ownerAccount.username);
  await page.getByLabel("Password").fill(ownerAccount.password);
  await page.keyboard.press("Enter");

  await expect(page).toHaveURL("/settings");
  // The settings Scan page is visible from the sm breakpoint.
  await expect(page.getByRole("heading", { level: 1, name: "Scan" })).toBeVisible();
});

// A virtual authenticator stands in for the device; passkeys need localhost rather than the base URL's 127.0.0.1.
test("設定でパスキーを足すと、ログアウトの後にパスキーだけでログインできる", async ({
  page,
}) => {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("WebAuthn.enable");
  await cdp.send("WebAuthn.addVirtualAuthenticator", {
    options: {
      protocol: "ctap2",
      transport: "internal",
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  });
  const origin = "http://localhost:15173";
  await page.goto(`${origin}/login?next=%2Fsettings%2Faccount`);
  await page.getByLabel("Username").fill(ownerAccount.username);
  await page.getByLabel("Password").fill(ownerAccount.password);
  await page.keyboard.press("Enter");

  await page.getByRole("button", { name: "Add passkey" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("E2E key");
  await dialog.getByLabel("Current password").fill(ownerAccount.password);
  await dialog.getByRole("button", { name: "Add passkey" }).click();
  await expect(page.getByText("E2E key")).toBeVisible();

  await page.context().clearCookies();
  await page.goto(`${origin}/login?next=%2Fsettings%2Faccount`);
  await page.getByRole("button", { name: "Sign in with a passkey" }).click();
  await expect(page).toHaveURL(`${origin}/settings/account`);

  await page.getByRole("button", { name: "Delete E2E key" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete" }).click();
  await expect(page.getByText("No passkeys yet")).toBeVisible();
});
