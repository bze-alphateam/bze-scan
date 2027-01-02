import type { IbcChannel } from "@/api/types";

export interface ChannelGroups {
  working: IbcChannel[];
  inactive: IbcChannel[];
}

/** A state or client status the explorer does not know (null) is not a sign of a dead channel. */
function works(channel: IbcChannel, closedByEmergency: ReadonlySet<string>): boolean {
  const open = channel.state === null || channel.state === "open";
  const clientAlive = channel.client_status === null || channel.client_status === "active";
  return open && clientAlive && !closedByEmergency.has(channel.channel_id);
}

/** Splits the channels into those that carry transfers and those that do not; each group keeps the order of the list. */
export function groupChannels(channels: readonly IbcChannel[], closedByEmergency: ReadonlySet<string>): ChannelGroups {
  const groups: ChannelGroups = { working: [], inactive: [] };
  for (const c of channels) groups[works(c, closedByEmergency) ? "working" : "inactive"].push(c);
  return groups;
}
