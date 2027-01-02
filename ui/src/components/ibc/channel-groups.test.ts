import { describe, expect, it } from "vitest";

import type { IbcChannel } from "@/api/types";

import { groupChannels } from "./channel-groups";

function channel(id: number, extra: Partial<IbcChannel> = {}): IbcChannel {
  return {
    channel_id: `channel-${id}`,
    port_id: "transfer",
    state: "open",
    client_status: "active",
    client_id: null,
    connection_id: null,
    counterparty_channel_id: null,
    counterparty: {} as IbcChannel["counterparty"],
    escrow_address: "",
    updated_at: "2099-10-11T18:48:00Z",
    ...extra,
  };
}

function ids(channels: IbcChannel[], closed: string[] = []) {
  const { working, inactive } = groupChannels(channels, new Set(closed));
  return { working: working.map((c) => c.channel_id), inactive: inactive.map((c) => c.channel_id) };
}

describe("groupChannels", () => {
  it.each<[string, Partial<IbcChannel>]>([
    ["open with an active client", {}],
    ["with an unknown client status", { client_status: null }],
    ["with an unknown state", { state: null }],
  ])("counts a channel %s as working", (_, extra) => {
    expect(ids([channel(1, extra)])).toEqual({ working: ["channel-1"], inactive: [] });
  });

  it.each<[string, Partial<IbcChannel>]>([
    ["with an expired client", { client_status: "expired" }],
    ["with a frozen client", { client_status: "frozen" }],
    ["that is closed", { state: "closed" }],
    ["that is closed, its client status unknown", { state: "closed", client_status: null }],
    ["that never finished opening", { state: "tryopen" }],
  ])("counts a channel %s as inactive", (_, extra) => {
    expect(ids([channel(1, extra)])).toEqual({ working: [], inactive: ["channel-1"] });
  });

  it("counts a channel closed by an emergency switch as inactive", () => {
    expect(ids([channel(1), channel(2)], ["channel-1"])).toEqual({ working: ["channel-2"], inactive: ["channel-1"] });
  });

  it("keeps the order of the list inside each group", () => {
    const expired = { client_status: "expired" } as const;
    const list = [channel(0), channel(1, expired), channel(2), channel(9, expired), channel(10), channel(11, expired)];
    expect(ids(list)).toEqual({ working: ["channel-0", "channel-2", "channel-10"], inactive: ["channel-1", "channel-9", "channel-11"] });
  });

  it("returns two empty groups for no channels", () => {
    expect(ids([])).toEqual({ working: [], inactive: [] });
  });
});
