import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";

import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { Transfer } from "@/api/types";
import { renderWithProviders } from "@/test/render";

import { fallbackRenderer } from "./fallback";
import { createRenderContext, registry, rendererFor } from "./registry";
import type { RenderMessage } from "./types";

// vitest runs from ui/.
const DIR = path.resolve("test/fixtures/messages") + path.sep;

function fixture(name: string): RenderMessage {
  return { msg_index: 0, ...JSON.parse(readFileSync(`${DIR}${name}.json`, "utf8")) };
}

const A = "bze18uf09nx6tnyaalrruegljgwgfz88vyeq5k9zhw";
const B = "bze1m3kq7xzx2c0w6wyd5ys8xhzm8wxdq0p9fz9ds4";
const V1 = "bzevaloper1hc9t7nwlq3n9y4n4ld0r0z5sfg3l5egwqk5w6c";
const V2 = "bzevaloper1x7ym3n6d9kjwz0q4u5r2a8l4tqs9vfmyh2gz3e";
const ATOM = "ibc/27394FB092D2ECCD56123C74F36E4C1F926001CEADA9CA97EA622B25F41E5EB2";
const USDC = "ibc/6490A7EAB61059BFC1CDDEB05917DD70BDF3A611654162A1A47DB930D40D8AF4";
const HONEY = `factory/${A}/uhoney`;

const transfers: Transfer[] = [
  {
    seq: 0,
    msg_index: 0,
    kind: "mint",
    sender: null,
    sender_label: null,
    recipient: B,
    recipient_label: null,
    denom: USDC,
    amount: "320000000",
    symbol: "USDC",
    exponent: 6,
  },
];

const ctx = createRenderContext({
  transfers,
  tokens: new Map([
    ["ubze", { symbol: "BZE", exponent: 6, price_usd: "0.0015" }],
    [ATOM, { symbol: "ATOM", exponent: 6, price_usd: null }],
    [USDC, { symbol: "USDC", exponent: 6, price_usd: "1" }],
    [HONEY, { symbol: "HONEY", exponent: 6, price_usd: null }],
  ]),
  validators: new Map([
    [V1, { moniker: "Honeycomb" }],
    [V2, { moniker: "Thamar Node" }],
  ]),
});

// Every fixture in test/fixtures/messages and the title it must read as.
const TITLES: Record<string, string> = {
  "bank-send": "Send 10 BZE to bze1m3k…9ds4",
  "bank-multi-send": "Send to 2 recipients",
  "staking-delegate": "Stake 500 BZE with Honeycomb",
  "staking-undelegate": "Unstake 500 BZE from Honeycomb · back on Oct 27, 2026",
  "staking-begin-redelegate": "Move 250 BZE of stake from Honeycomb to Thamar Node",
  "staking-cancel-unbonding": "Cancel unstaking 100 BZE from Honeycomb",
  "staking-create-validator": "Create validator Honeycomb",
  "staking-edit-validator": "Edit validator Honeycomb",
  "slashing-unjail": "Unjail Honeycomb",
  "distribution-withdraw-reward": "Claim staking rewards from Honeycomb",
  "distribution-withdraw-commission": "Claim the commission of Honeycomb",
  "distribution-set-withdraw-address": "Send future staking rewards to bze1m3k…9ds4",
  "distribution-fund-community-pool": "Fund the community pool with 100 BZE",
  "gov-submit-proposal": "Submit proposal #14: Raise the block size",
  "gov-submit-proposal-v1beta1": "Submit proposal #15: Community call",
  "gov-deposit": "Deposit 1,000 BZE on proposal #14",
  "gov-vote": "Vote Yes on proposal #14",
  "gov-vote-weighted": "Vote Yes 70%, No 30% on proposal #14",
  "ibc-transfer": "Cross-chain transfer · 2 ATOM → cosmos1k4y…7fha through channel-3",
  "ibc-recv-packet": "Cross-chain transfer received: 320 USDC to bze1m3k…9ds4",
  "ibc-acknowledgement": "Cross-chain delivery confirmed",
  "ibc-timeout": "Cross-chain transfer timed out",
  "ibc-update-client": "Cross-chain client update",
  "ibc-channel-open-init": "Cross-chain channel setup",
  "authz-grant": "Allow bze1m3k…9ds4 to vote",
  "authz-revoke": "Stop allowing bze1m3k…9ds4 to delegate",
  "authz-exec": "Run 2 actions with a permission",
  "authz-exec-single": "Vote No on proposal #14",
  "feegrant-grant-allowance": "Pay the fees of bze1m3k…9ds4",
  "feegrant-revoke-allowance": "Stop paying the fees of bze1m3k…9ds4",
  "tradebin-create-order": "Buy order · 1,000 BZE at 0.0125 USDC",
  "tradebin-cancel-order": "Cancel order #1042 on BZE/USDC",
  "tradebin-fill-orders": "Fill 2 orders on BZE/USDC",
  "tradebin-multi-swap": "Swap 50 USDC → BZE",
  "tradebin-add-liquidity": "Add liquidity to the USDC/BZE pool · 1.25 USDC + 100 BZE",
  "tradebin-remove-liquidity": "Remove liquidity from the USDC/BZE pool",
  "tradebin-create-liquidity-pool": "Create the BZE/HONEY pool",
  "tradebin-create-market": "Open the HONEY/BZE market",
  "burner-fund-burner": "Fund the Burner · 250 BZE",
  "burner-join-raffle": "Join the HONEY raffle · 2 tickets",
  "burner-start-raffle": "Start a raffle for HONEY · prize 1,000 HONEY",
  "burner-move-ibc-locked-coins": "Move locked cross-chain coins to the Burner",
  "tokenfactory-create-denom": "Create token uhoney",
  "tokenfactory-mint": "Mint 1,000,000 HONEY to bze18uf…9zhw",
  "tokenfactory-burn": "Burn 500 HONEY",
  "tokenfactory-change-admin": "Hand HONEY's admin to bze1m3k…9ds4",
  "tokenfactory-change-admin-renounce": "Renounce HONEY's admin",
  "tokenfactory-set-denom-metadata": "Update HONEY's metadata (name, symbol, decimals)",
  "tokenfactory-set-denom-branding": "Update HONEY's branding (font and colours)",
  "dao-create-dao": "Created DAO “Hive Council” (member list, 5 members)",
  "dao-submit-proposal": "Proposed “Fund the market maker” in DAO #3",
  "dao-vote": "Voted Yes on DAO proposal #12",
  "dao-settle-proposal": "Settled DAO proposal #12 · passed and executed",
  "dao-settle-proposal-rejected": "Settled DAO proposal #12 · rejected",
  "dao-settle-proposal-failed": "Settled DAO proposal #12 · passed, but its actions failed",
  "dao-cancel-proposal": "Cancelled DAO proposal #12",
  "dao-cleanup-proposal": "Cleaned up DAO proposal #12",
  "dao-cleanup-top-up-records": "Cleaned up old DAO voting records",
  "dao-admin-execute": "Ran 2 actions as DAO #3",
  "dao-nominate-admin": "Nominated bze1m3k…9ds4 as admin of DAO #3",
  "dao-accept-admin-nomination": "Accepted the admin role of DAO #3",
  "dao-withdraw-admin-nomination": "Withdrew the admin nomination",
  "dao-update-dao-config": "Changed the rules of DAO #3",
  "dao-update-metadata": "Renamed and re-described DAO #3",
  "dao-update-electorate": "Changed the voters of DAO #3",
  "dao-update-members": "Added 2 and removed 1 members of DAO #3",
  "dao-update-params": "Changed the settings of the DAO module",
  "guardian-tighten-rate-limit": "Emergency: lowered the IBC limit of HONEY on channel-3 to 1% send / 0% receive",
  "guardian-block-denom": "Emergency: blocked HONEY from crossing chains",
  "guardian-unblock-denom": "Unblocked HONEY for crossing chains",
  "guardian-disable-messages": "Emergency: switched off 3 kinds of actions",
  "guardian-halt-trading-denoms": "Emergency: halted trading of HONEY, BZE",
  "guardian-halt-chain": "Emergency: scheduled a chain halt at block 25200000",
  "guardian-pause-automation": "Emergency: paused fee conversion and burning",
  "guardian-resume-automation": "Resumed fee conversion and burning",
  "guardian-close-channel": "Emergency: closed channel-3",
  "guardian-reopen-channel": "Reopened channel-3",
  "guardian-update-params": "Changed the emergency key holder to bze1m3k…9ds4",
  "ratelimit-add-rate-limit": "Added an IBC limit for HONEY on channel-0: 2% out / 2% in per 24 h",
  "ratelimit-update-rate-limit": "Changed the IBC limit for HONEY on channel-0: 2% out / 2% in per 24 h",
  "ratelimit-remove-rate-limit": "Removed the IBC limit for HONEY on channel-0",
  "ratelimit-reset-rate-limit": "Reset the used-up IBC limit for HONEY on channel-0",
  "tokenfactory-disable-minting": "Turned off minting of HONEY for good",
  "tokenfactory-set-denom-config": "Set HONEY's community pool to bze1m3k…9ds4, transfer fee 1%, gas surcharge 50%",
  "tokenfactory-set-denom-admin": "Governance gave control of HONEY to bze1m3k…9ds4",
  "tradebin-update-pools": "Changed the fees of 3 pools",
  "rewards-create-staking-reward": "Open a staking reward for HONEY · 100 BZE per day for 30 days",
  "rewards-update-staking-reward": "Extend staking reward #12 by 10 days",
  "rewards-join-staking": "Join staking reward #12",
  "rewards-exit-staking": "Leave staking reward #12",
  "rewards-claim-staking-rewards": "Claim staking-reward prizes",
  "rewards-distribute-staking-rewards": "Add prizes to staking reward #12",
  "rewards-delete-staking-reward": "Close staking reward #12",
  "rewards-create-trading-reward": "Open a trading reward on BZE/HONEY · 500 BZE",
  "rewards-activate-trading-reward": "Start trading reward #4",
  "rewards-create-denom-reward": "Open the HONEY denom reward",
  "rewards-create-denom-reward-schedule": "Schedule 20 BZE a day for the HONEY denom reward for 30 days",
  "rewards-update-denom-reward-schedule": "Extend schedule #2 of the HONEY denom reward by 15 days",
  "rewards-join-denom-reward": "Lock 1,000 HONEY in the HONEY denom reward",
  "rewards-exit-denom-reward": "Leave the HONEY denom reward",
  "rewards-claim-denom-rewards": "Claim the prizes of the HONEY denom reward",
  "rewards-distribute-denom-rewards": "Add 70 BZE to the HONEY denom reward",
  "cointrunk-add-article": "Publish an article on CoinTrunk · BZE v8.2 is live",
  "cointrunk-pay-publisher-respect": "Pay 10 BZE of respect to bze1m3k…9ds4",
  fallback: "Create denom reward",
  "fallback-undecoded": "From the future",
};

const names = readdirSync(DIR)
  .filter((f) => f.endsWith(".json"))
  .map((f) => f.slice(0, -".json".length));

describe("message renderers", () => {
  it("has an expected title for every fixture", () => {
    expect(names.sort()).toEqual(Object.keys(TITLES).sort());
  });

  it.each(names)("%s reads in plain words and renders its body", (name) => {
    const msg = fixture(name);
    const r = rendererFor(msg.type_url);
    expect(r.title(msg, ctx)).toBe(TITLES[name]);
    expect(r.summary(msg, ctx)).not.toBe("");
    renderWithProviders(<r.Body msg={msg} ctx={ctx} />);
  });

  it("covers every registered type except the one-line relay and handshake messages with a fixture", () => {
    const covered = new Set(names.map((n) => fixture(n).type_url));
    const uncovered = [...registry.keys()].filter((t) => !covered.has(t) && !t.startsWith("/ibc.core."));
    // The v1beta1 gov aliases share their v1 renderer.
    expect(uncovered.filter((t) => !t.startsWith("/cosmos.gov.v1beta1."))).toEqual([]);
  });

  it("falls back for an unknown type", () => {
    expect(rendererFor("/bze.burner.MsgSomethingNew")).toBe(fallbackRenderer);
  });

  it("summarises a send for lists", () => {
    const msg = fixture("bank-send");
    expect(rendererFor(msg.type_url).summary(msg, ctx)).toBe("Send · 10 BZE → bze1m3k…9ds4");
  });

  it("shows a send's parties as chips and its USD value", () => {
    const msg = fixture("bank-send");
    const r = rendererFor(msg.type_url);
    renderWithProviders(<r.Body msg={msg} ctx={ctx} />);
    expect(screen.getByRole("link", { name: "bze18uf…9zhw" })).toHaveAttribute("href", `/accounts/${A}`);
    expect(screen.getByRole("link", { name: "bze1m3k…9ds4" })).toHaveAttribute("href", `/accounts/${B}`);
    expect(screen.getByText("10 BZE")).toBeInTheDocument();
    expect(screen.getByText("≈ $0.02")).toBeInTheDocument();
  });

  it("reads a claimed reward from the withdraw_rewards event", () => {
    const msg = fixture("distribution-withdraw-reward");
    const r = rendererFor(msg.type_url);
    renderWithProviders(<r.Body msg={msg} ctx={ctx} />);
    expect(screen.getByText("1.234567 BZE")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Honeycomb" })).toHaveAttribute("href", `/validators/${V1}`);
  });

  it("unwraps MsgExec's messages through the registry", () => {
    const msg = fixture("authz-exec");
    const r = rendererFor(msg.type_url);
    renderWithProviders(<r.Body msg={msg} ctx={ctx} />);
    const inner = screen.getAllByTestId("exec-inner");
    expect(inner).toHaveLength(2);
    expect(within(inner[0]).getByText("1. Claim staking rewards from Honeycomb")).toBeInTheDocument();
    expect(within(inner[1]).getByText("2. Stake 1.234567 BZE with Honeycomb")).toBeInTheDocument();
  });

  it("shows the fallback's body as a key/value table", () => {
    const msg = fixture("fallback");
    renderWithProviders(<fallbackRenderer.Body msg={msg} ctx={ctx} />);
    expect(screen.getByText("Prize denom")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "bze18uf…9zhw" })).toBeInTheDocument();
    expect(screen.getByText("30 BZE")).toBeInTheDocument();
    expect(screen.getByText(/"nested": true/)).toBeInTheDocument();
  });

  it("says so when the backend could not decode a body", () => {
    const msg = fixture("fallback-undecoded");
    renderWithProviders(<fallbackRenderer.Body msg={msg} ctx={ctx} />);
    expect(screen.getByText(/cannot read this action/)).toBeInTheDocument();
  });

  it("never crashes on a body missing every field", () => {
    for (const typeUrl of registry.keys()) {
      const msg: RenderMessage = { type_url: typeUrl, sender: null, module: null, body: {}, events: null, msg_index: 0 };
      const r = rendererFor(typeUrl);
      expect(typeof r.title(msg, ctx)).toBe("string");
      const { unmount } = renderWithProviders(<r.Body msg={msg} ctx={ctx} />);
      unmount();
    }
  });

  it("shows the raw amount and denom when the denom is unknown", () => {
    const msg = fixture("bank-send");
    const bare = createRenderContext({ transfers: [] });
    expect(rendererFor(msg.type_url).title(msg, bare)).toBe("Send 10000000 ubze to bze1m3k…9ds4");
  });
});
