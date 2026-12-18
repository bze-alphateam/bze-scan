import { expect, test } from "@playwright/test";

import actions from "../test/fixtures/api/v1/emergency/actions.json";
import active from "../test/fixtures/variants/emergency-active.json";
import { noHorizontalScroll } from "./layout";
import { mockApi } from "./mock-api";

test.describe("guardian page", () => {
  test("all clear: the page says so", async ({ page }) => {
    await page.goto("/guardian");
    await expect(page.getByTestId("emergency-status-card")).toContainText("No safety switch is on");
    await expect(page.getByTestId("emergency-normal")).toContainText("Everything is normal");
    await noHorizontalScroll(page);
  });

  test("active: every switch is listed", async ({ page }) => {
    await mockApi(page, { "v1/emergency": active });
    await page.goto("/guardian");
    await expect(page.getByTestId("emergency-status-card")).toContainText("5 safety switches are on");
    await expect(page.getByTestId("emergency-halted-note")).toContainText("2 tokens have trading halted on the DEX");
    await expect(page.getByTestId("emergency-channels")).toContainText("channel-0 to Osmosis");
    await expect(page.getByTestId("emergency-halt")).toContainText("Chain halt scheduled at block 25,120,900");
    await noHorizontalScroll(page);
  });

  test("a DAO guardian is shown as the DAO", async ({ page }) => {
    await mockApi(page, { "v1/emergency": { ...active, guardian: { address: "bze1dao", label: "DAO #3 · Ops", label_kind: "dao" } } });
    await page.goto("/guardian");
    await expect(page.getByTestId("emergency-status-card").getByRole("link", { name: "DAO #3 · Ops" })).toHaveAttribute("href", "/daos/3");
  });

  test("there is no site-wide banner, even with switches on", async ({ page }) => {
    await mockApi(page, { "v1/emergency": active });
    await page.goto("/");
    await expect(page.getByRole("main").getByRole("heading", { name: "Latest blocks" })).toBeVisible();
    await expect(page.getByText(/safety switch|emergency measure/i)).toHaveCount(0);
  });

  test("the old /emergency address leads to the guardian page", async ({ page }) => {
    await page.goto("/emergency");
    await expect(page).toHaveURL(/\/guardian$/);
    await expect(page.getByTestId("emergency-status-card")).toBeVisible();
  });

  test("history lists the actions with who acted", async ({ page }) => {
    await page.goto("/guardian");
    await page.getByTestId("emergency-tab-history").click();
    const rows = page.getByTestId("emergency-action");
    await expect(rows).toHaveCount(2);
    await expect(rows.first().getByRole("link", { name: "Proposal #52" })).toHaveAttribute("href", "/proposals/52");
    await expect(rows.nth(1).getByTestId("emergency-by")).toContainText("by guardian");
  });

  test("history says how a nested guardian action reached the chain", async ({ page }) => {
    const [, direct] = actions.items;
    const nested = {
      items: [
        { ...direct, height: 25120500, action: "close_channel", details: { channel_id: "channel-3" }, via: { kind: "authz", grantee: "bze1hotkey00000000000000000000000000000000" } },
        { ...direct, height: 25120400, via: { kind: "dao", dao_id: 3, proposal_id: 9 } },
        ...actions.items,
      ],
      next_cursor: null,
    };
    await mockApi(page, { "v1/emergency/actions": nested });
    await page.goto("/guardian");
    await page.getByTestId("emergency-tab-history").click();
    const rows = page.getByTestId("emergency-action");
    await expect(rows).toHaveCount(4);
    await expect(rows.first().getByTestId("emergency-via")).toContainText("via authz by");
    await expect(rows.first().getByTestId("emergency-via").getByRole("link")).toHaveAttribute("href", "/accounts/bze1hotkey00000000000000000000000000000000");
    await expect(rows.nth(1).getByTestId("emergency-via").getByRole("link", { name: "DAO #3" })).toHaveAttribute("href", "/daos/3");
    await expect(rows.nth(1).getByTestId("emergency-via").getByRole("link", { name: "proposal #9" })).toHaveAttribute("href", "/daos/3/proposals/9");
    await expect(rows.nth(1).getByTestId("emergency-by")).toContainText("by guardian");
    await expect(rows.nth(2).getByTestId("emergency-via")).toHaveCount(0);
    await noHorizontalScroll(page);
  });

  test("an older node says the guardian arrives with v8.3.0", async ({ page }) => {
    await mockApi(page, { "v1/emergency": { ...active, supported: false, active: false } });
    await page.goto("/guardian");
    await expect(page.getByTestId("emergency-unsupported")).toContainText("The guardian arrives with chain v8.3.0");
  });
});
