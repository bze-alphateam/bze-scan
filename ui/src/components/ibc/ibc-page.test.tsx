import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { act } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError, type ExplorerApi } from "@/api/client";
import type { Emergency, IbcChannel, Page, RateLimitList } from "@/api/types";
import { fakeApi, renderWithProviders } from "@/test/render";

import channelsJson from "../../../test/fixtures/api/v1/ibc/channels.json";
import limitsJson from "../../../test/fixtures/api/v1/ibc/rate-limits.json";
import emergencyJson from "../../../test/fixtures/api/v1/emergency.json";
import tokens from "../../../test/fixtures/api/v1/tokens.json";

import { IbcPage } from "./ibc-page";

const channels = channelsJson as Page<IbcChannel>;
const limits = limitsJson as RateLimitList;
const clear = emergencyJson as Emergency;
const closedOsmosis: Emergency = {
  ...clear,
  active: true,
  closed_channels: [{ channel_id: "channel-0", counterparty_chain_id: "osmosis-1", counterparty_chain_name: "Osmosis" }],
};

function api(extra: Partial<ExplorerApi> = {}): ExplorerApi {
  return fakeApi({
    ibcChannels: () => Promise.resolve(channels),
    rateLimits: () => Promise.resolve(limits),
    tokens: () => Promise.resolve(tokens as never),
    ...extra,
  });
}

const channelIds = (root: HTMLElement) => within(root).queryAllByTestId("channel-id").map((e) => e.textContent);

/** The inactive group once the emergency read has moved the closed channel into it. */
async function inactiveWithClosed(): Promise<HTMLElement> {
  await vi.waitFor(() => expect(channelIds(screen.getByTestId("inactive-channels"))).toEqual(["channel-0", "channel-12"]));
  return screen.getByTestId("inactive-channels");
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"], now: new Date("2099-10-11T18:48:00Z") });
});
afterEach(() => vi.useRealTimers());

describe("IbcPage", () => {
  it("lists every channel with its chain, state and client status", async () => {
    renderWithProviders(<IbcPage />, { api: api() });
    const cards = await screen.findAllByTestId("channel-card");
    expect(cards).toHaveLength(8);
    expect(within(cards[0]).getByTestId("channel-chain")).toHaveTextContent("Osmosis");
    expect(within(cards[0]).getByTestId("channel-id")).toHaveTextContent("channel-0");
    expect(within(cards[0]).getByTestId("channel-state")).toHaveTextContent("Open");
    expect(within(cards[0]).getByTestId("channel-client")).toHaveTextContent("Client active");
    expect(within(cards[7]).getByTestId("channel-client")).toHaveTextContent("Client expired");
  });

  it("lists the working channels first and the inactive ones last, under their own heading", async () => {
    renderWithProviders(<IbcPage />, { api: api() });
    const inactive = await screen.findByRole("region", { name: "Inactive channels" });
    expect(channelIds(inactive)).toEqual(["channel-12"]);
    expect(inactive).toHaveTextContent("The channel is not open, or its light client has expired or is frozen, so transfers over it do not work.");
    expect(channelIds(document.body)).toEqual(["channel-0", "channel-2", "channel-3", "channel-6", "channel-10", "channel-11", "channel-13", "channel-12"]);
  });

  it("has no inactive heading when every channel works", async () => {
    const working = { ...channels, items: channels.items.filter((c) => c.client_status === "active") };
    renderWithProviders(<IbcPage />, { api: api({ ibcChannels: () => Promise.resolve(working) }) });
    expect(await screen.findAllByTestId("channel-card")).toHaveLength(7);
    expect(screen.queryByTestId("inactive-channels")).not.toBeInTheDocument();
  });

  it("shows only the inactive group when no channel works", async () => {
    const dead = { ...channels, items: channels.items.map((c) => ({ ...c, client_status: "expired" as const })) };
    renderWithProviders(<IbcPage />, { api: api({ ibcChannels: () => Promise.resolve(dead) }) });
    const inactive = await screen.findByRole("region", { name: "Inactive channels" });
    expect(within(inactive).getAllByTestId("channel-card")).toHaveLength(8);
    expect(screen.getAllByTestId("channel-card")).toHaveLength(8);
    expect(screen.queryByTestId("ibc-empty")).not.toBeInTheDocument();
  });

  it("shows each channel's limits with the used bars and the reset", async () => {
    renderWithProviders(<IbcPage />, { api: api() });
    const [osmosis] = await screen.findAllByTestId("channel-card");
    expect(within(osmosis).getByTestId("limit-out")).toHaveTextContent("1.2M of 2M BZE used (60%)");
    expect(within(osmosis).getByTestId("limit-in")).toHaveTextContent("net inflow 300K BZE, room above the limit");
    expect(within(osmosis).getByTestId("limit-reset")).toHaveTextContent("resets in 5 h 12 m (00:00 UTC)");
    // Noble carries the 100% / 0% route of USDC.n next to BZE's.
    const noble = screen.getAllByTestId("channel-card")[2];
    const rows = within(noble).getAllByTestId("limit-row");
    expect(rows).toHaveLength(2);
    expect(within(rows[1]).getByTestId("limit-out")).toHaveTextContent("No practical limit");
    expect(within(rows[1]).getByTestId("limit-in")).toHaveTextContent("Incoming transfers of this token are not allowed on this route");
  });

  it("turns the bar red at 90% used", async () => {
    renderWithProviders(<IbcPage />, { api: api() });
    const atone = (await screen.findAllByTestId("channel-card"))[3];
    expect(within(atone).getAllByRole("progressbar", { name: "Out used" })[0]).toHaveAttribute("data-tone", "bad");
  });

  it("explains the limits in the ? pop-up", async () => {
    renderWithProviders(<IbcPage />, { api: api() });
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(await screen.findByTestId("limits-help"));
    expect(await screen.findByText(/Limits count the net flow \(out minus in\) of a 24-hour window/)).toBeInTheDocument();
  });

  it("lists the tokens blocked from crossing chains", async () => {
    renderWithProviders(<IbcPage />, { api: api() });
    const blocked = await screen.findByTestId("blocked-denoms");
    expect(within(blocked).getByRole("link")).toHaveAttribute("href", expect.stringContaining("uhoney"));
  });

  it("hides the blocked list when it is empty", async () => {
    renderWithProviders(<IbcPage />, { api: api({ rateLimits: () => Promise.resolve({ ...limits, blacklisted_denoms: [] }) }) });
    await screen.findAllByTestId("channel-card");
    expect(screen.queryByTestId("blocked-denoms")).not.toBeInTheDocument();
  });

  it("offers a retry when the channels cannot be loaded", async () => {
    renderWithProviders(<IbcPage />, { api: api({ ibcChannels: () => Promise.reject(new ApiError(502, "upstream_error", "down")) }) });
    expect(await screen.findByTestId("ibc-error")).toHaveTextContent("The channels could not be loaded");
  });

  it("says so, with a retry, when the limits cannot be loaded, and still lists the channels", async () => {
    const rateLimits = vi.fn().mockRejectedValueOnce(new ApiError(502, "upstream_error", "down")).mockResolvedValue(limits);
    renderWithProviders(<IbcPage />, { api: api({ rateLimits }) });
    expect(await screen.findAllByTestId("channel-card")).toHaveLength(8);
    const note = await screen.findByTestId("limits-error");
    expect(note).toHaveTextContent("The limits could not be loaded");
    await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(within(note).getByRole("button", { name: "Try again" }));
    expect(await screen.findAllByTestId("limit-row")).not.toHaveLength(0);
    expect(screen.queryByTestId("limits-error")).not.toBeInTheDocument();
  });

  it("shows the limits of a channel the list does not have under Other channels", async () => {
    const stray = { ...limits.items[0], channel_id: "channel-99" };
    renderWithProviders(<IbcPage />, { api: api({ rateLimits: () => Promise.resolve({ ...limits, items: [...limits.items, stray] }) }) });
    const other = await screen.findByTestId("other-channels");
    expect(within(other).getByTestId("limit-row")).toHaveTextContent("BZE · channel-99");
  });

  it("calls a channel without a state Unknown", async () => {
    const stateless = { ...channels, items: [{ ...channels.items[0], state: null }] };
    renderWithProviders(<IbcPage />, { api: api({ ibcChannels: () => Promise.resolve(stateless) }) });
    expect(await screen.findByTestId("channel-state")).toHaveTextContent("Unknown");
  });

  it("lists an unknown blocked token by its raw denom", async () => {
    const long = "factory/bze1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq/uunknown";
    renderWithProviders(<IbcPage />, { api: api({ rateLimits: () => Promise.resolve({ ...limits, blacklisted_denoms: [long] }) }) });
    const link = await within(await screen.findByTestId("blocked-denoms")).findByRole("link", { name: long });
    expect(link).toHaveAttribute("href", expect.stringContaining("uunknown"));
  });

  it("keeps the reset countdown moving while the polled data does not change", async () => {
    vi.useRealTimers();
    vi.useFakeTimers({ now: new Date("2099-10-11T18:48:00Z"), shouldAdvanceTime: false });
    renderWithProviders(<IbcPage />, { api: api() });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    const [osmosis] = screen.getAllByTestId("channel-card");
    expect(within(osmosis).getByTestId("limit-reset")).toHaveTextContent("resets in 5 h 12 m (00:00 UTC)");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000);
    });
    expect(within(osmosis).getByTestId("limit-reset")).toHaveTextContent("resets in 5 h 11 m (00:00 UTC)");
  });

  describe("emergency-closed channels", () => {
    it("moves the channel to the inactive group, with 'Closed by an emergency switch', an explainer and a link on it only", async () => {
      renderWithProviders(<IbcPage />, { api: api({ emergency: () => Promise.resolve(closedOsmosis) }) });
      const [osmosis, dungeon] = within(await inactiveWithClosed()).getAllByTestId("channel-card");
      expect(within(osmosis).getByTestId("channel-state")).toHaveTextContent("Closed by an emergency switch");
      expect(within(dungeon).getByTestId("channel-state")).toHaveTextContent("Open");
      expect(screen.getAllByTestId("channel-closed-help")).toHaveLength(1);
      await userEvent.setup({ advanceTimers: vi.advanceTimersByTime }).click(within(osmosis).getByTestId("channel-closed-help"));
      expect(await screen.findByText(/Only a governance vote can reopen it/)).toBeInTheDocument();
      expect(screen.getByTestId("channel-closed-link")).toHaveAttribute("href", "/guardian");
    });

    it("keeps the limits of a closed channel", async () => {
      renderWithProviders(<IbcPage />, { api: api({ emergency: () => Promise.resolve(closedOsmosis) }) });
      const [osmosis] = within(await inactiveWithClosed()).getAllByTestId("channel-card");
      expect(await within(osmosis).findByTestId("limit-out")).toHaveTextContent("1.2M of 2M BZE used (60%)");
    });

    it("keeps the IBC states while the emergency read is loading", async () => {
      renderWithProviders(<IbcPage />, { api: api({ emergency: () => new Promise(() => {}) }) });
      const [osmosis] = await screen.findAllByTestId("channel-card");
      expect(within(osmosis).getByTestId("channel-state")).toHaveTextContent("Open");
      expect(screen.queryByTestId("channel-closed-help")).not.toBeInTheDocument();
    });

    it("keeps the IBC states, with no error box, when the emergency read fails", async () => {
      const emergency = vi.fn().mockRejectedValue(new ApiError(502, "upstream_error", "down"));
      renderWithProviders(<IbcPage />, { api: api({ emergency }) });
      const [osmosis] = await screen.findAllByTestId("channel-card");
      await vi.waitFor(() => expect(emergency).toHaveBeenCalled());
      expect(within(osmosis).getByTestId("channel-state")).toHaveTextContent("Open");
      expect(screen.queryByTestId("ibc-error")).not.toBeInTheDocument();
      expect(screen.queryByTestId("limits-error")).not.toBeInTheDocument();
    });
  });
});
