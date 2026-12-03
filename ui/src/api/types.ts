// Shapes of the backend API (`backend/README.md`, "HTTP API"). Amounts and
// other big decimals are strings in base units, times RFC 3339 strings in UTC,
// and an absent value is null, never a missing field.

/** A list page: `next_cursor` is null on the last page. */
export interface Page<T> {
  items: T[];
  next_cursor: string | null;
}

/** Paging of every list route. `limit` is 1 to 100 (the API defaults to 25). */
export interface PageParams {
  cursor?: string;
  limit?: number;
}

/** `/blocks`: a page, or with `before` the blocks below that height (exclusive), newest first. */
export interface BlockListParams extends PageParams {
  before?: number;
}

/** The error envelope every failed request answers with. */
export interface ErrorBody {
  error: { code: string; message: string };
}

export interface Coin {
  denom: string;
  amount: string;
}

/** A coin with its display data when the denom is known. */
export interface Balance extends Coin {
  symbol: string | null;
  exponent: number | null;
}

/** Labels: `module` accounts, `ibc_escrow`, `validator_owner`, `known`, `dao` (named "DAO #id · name"). */
export interface Label {
  name: string;
  kind: "module" | "ibc_escrow" | "validator_owner" | "known" | "dao" | (string & {});
}

// Blocks

export interface Proposer {
  operator_address: string;
  moniker: string;
}

export interface BlockSummary {
  height: number;
  time: string;
  hash: string;
  tx_count: number;
  tx_failed_count: number;
  proposer_cons_address: string | null;
  block_time_ms: number | null;
  size_bytes: number | null;
  proposer: Proposer | null;
}

/** A transaction's first message (`msg_index` 0), for one-line summaries in lists. */
export interface FirstMessage {
  type_url: string;
  module: string | null;
  body: Record<string, unknown> | null;
}

export interface BlockTx {
  height: number;
  tx_index: number;
  hash: string;
  success: boolean;
  msg_types: string[];
  fee: Coin[];
  signer: string | null;
  gas_wanted: number | null;
  gas_used: number | null;
  first_message: FirstMessage | null;
}

export interface Transfer {
  seq: number;
  msg_index: number | null;
  kind: "transfer" | "mint" | "burn";
  sender: string | null;
  sender_label: Label | null;
  recipient: string | null;
  recipient_label: Label | null;
  denom: string;
  amount: string;
  symbol: string | null;
  exponent: number | null;
}

/** An item of `/blocks/{height}/transfers`: a transfer with its transaction, `tx_index` -1 and `tx_hash` null for the block's own. */
export interface BlockTransfer extends Transfer {
  tx_index: number;
  tx_hash: string | null;
}

export interface BlockEvent {
  seq: number;
  type: string;
  attrs: Record<string, unknown>;
}

export interface Block extends BlockSummary {
  minted: string | null;
  inflation: string | null;
  fees_distributed: Coin[] | null;
  signatures_count: number | null;
  signatures_power_pct: string | null;
  transactions: BlockTx[];
  /** The block's own transfers (`msg_index` null). */
  transfers: Transfer[];
  /** Every transfer at the height, the transactions' included. */
  transfers_count: number;
  events: BlockEvent[];
  events_next_cursor: string | null;
  /**
   * The upgrade planned at this height (the chain halted after deciding the block; `GET /upgrades/{height}`
   * has who came back when); null when none. Optional: older answers lack it.
   */
  upgrade?: BlockUpgrade | null;
}

/**
 * `governance`: a passed software upgrade proposal planned it. `emergency`: an emergency halt (chain v8.3.0), which
 * the guardian or governance schedules at the next block, with no proposal behind it.
 */
export type UpgradeKind = "governance" | "emergency";

/** The upgrade planned at a block's height. An emergency halt has no `proposal_id`, a reason and its signer. */
export interface BlockUpgrade {
  kind: UpgradeKind;
  name: string;
  proposal_id: number | null;
  reason: string | null;
  scheduled_by: string | null;
  /** Null when governance ran the halt at block level. */
  scheduled_tx_hash: string | null;
}

// Transactions

export type TxStatusFilter = "success" | "failed";

export interface TxListParams extends PageParams {
  status?: TxStatusFilter;
}

export interface TxSummary {
  height: number;
  tx_index: number;
  hash: string;
  time: string;
  success: boolean;
  msg_count: number;
  msg_types: string[];
  fee: Coin[];
  signer: string | null;
  first_message: FirstMessage | null;
}

/** An event of a message: SDK attribute values are strings, typed (`bze.*`) ones decoded JSON. */
export interface MessageEvent {
  type: string;
  attrs: Record<string, unknown>;
}

export interface Message {
  msg_index: number;
  type_url: string;
  sender: string | null;
  module: string | null;
  /** The message as proto JSON (snake_case fields); null for a type the backend cannot decode. */
  body: Record<string, unknown> | null;
  /** Null for a failed transaction's messages. */
  events: MessageEvent[] | null;
}

export interface Order {
  order_id: string;
  market_id: string;
  owner: string;
  side: string;
  price: string;
  amount: string;
  filled_amount: string;
  status: "open" | "filled" | "cancelled" | "merged";
  created_height: number;
  created_time: string;
  created_tx_hash: string | null;
  message_id: string | null;
  closed_height: number | null;
  closed_time: string | null;
  /** The resting order this one replaced when it was merged into it (chain v8.3.0); absent or null otherwise. */
  merged_from?: string | null;
  /** What this order added to the order it replaced; its `amount` is the merged total. */
  added_amount?: string | null;
  /** The order that replaced this one, when its status is `merged`. */
  merged_into?: string | null;
}

export interface Fill {
  height: number;
  time: string;
  order_id: string;
  market_id: string;
  side: string;
  price: string;
  amount: string;
  maker: string;
  taker: string;
  taker_tx_hash: string | null;
  taker_message_id: string | null;
  /** The id of the taker's own order (chain v8.3.0); absent before. */
  taker_order_id?: string | null;
}

/**
 * Why the order book sent part of an order back (chain v8.3.0): `max_fills_reached` when one order took the
 * most fills it may, `upgrade` for a message still queued at the v8.3.0 upgrade.
 */
export type RefundReason = "no_match" | "unfilled_remainder" | "below_min_amount" | "max_fills_reached" | "upgrade";

/**
 * The part of an order that was not executed and went back to its owner (chain v8.3.0). A refund of the
 * transaction's own events names the taker order (`order_id`) and has no `message_id`; the upgrade block's
 * refund of a v8.2.x transaction names its queue message in both; a pre-release build's has `message_id` only.
 */
export interface Refund {
  height: number;
  message_id?: string;
  order_id?: string;
  market_id: string;
  order_type: string;
  /** Base amount not executed. */
  amount: string;
  /** The coin sent back; null when it rounded to zero and only dust was kept. */
  refund: Coin | null;
  reason: RefundReason | string;
}

export interface TxDex {
  placed: Order[];
  fills: Fill[];
  cancelled: Order[];
  /** Empty before chain v8.3.0; absent from older API answers. */
  refunds?: Refund[];
  pending: boolean;
}

export interface CounterpartyChain {
  chain_id: string | null;
  pretty_name: string | null;
  logo_url: string | null;
  explorer_account_url: string | null;
  explorer_tx_url: string | null;
}

export interface IbcTransfer {
  channel_id: string;
  sequence: number;
  direction: "out" | "in";
  status: "pending" | "delivered" | "refunded_rejected" | "refunded_timeout" | "received" | "rejected";
  expired: boolean;
  sender: string;
  receiver: string;
  denom: string;
  amount: string;
  memo: string | null;
  counterparty: CounterpartyChain;
  created_height: number;
  created_tx_hash: string;
  created_time: string;
  timeout_height: string | null;
  timeout_time: string | null;
  result_height: number | null;
  result_tx_hash: string | null;
  result_time: string | null;
  ack_error: string | null;
}

export interface Tx extends TxSummary {
  code: number;
  codespace: string | null;
  error_log: string | null;
  gas_wanted: number | null;
  gas_used: number | null;
  fee_payer: string | null;
  signers: string[];
  memo: string | null;
  messages: Message[];
  transfers: Transfer[];
  dex: TxDex | null;
  ibc_transfers: IbcTransfer[] | null;
}

// Validators

export type ValidatorStatus = "bonded" | "unbonding" | "unbonded";

export interface ValidatorListParams extends PageParams {
  status?: ValidatorStatus | "all";
}

export interface Validator {
  rank: number | null;
  moniker: string;
  operator_address: string;
  tokens: string;
  voting_power_pct: string | null;
  commission_rate: string;
  /** Null outside the active set (not bonded, or jailed): the slashing module stops counting there; null too while `jailed_in_window`. */
  uptime: string | null;
  jailed: boolean;
  status: ValidatorStatus;
  /** The Keybase picture of the validator's identity; null without one. */
  logo_url: string | null;
  /** Blocks missed in the last `signed_blocks_window` blocks (the slashing module's signing info); null until known. */
  missed_blocks: number | null;
  signed_blocks_window: number | null;
  /** Of the last `of` proposals whose voting ended (ten, fewer while the chain has fewer), how many it voted on. */
  recent_votes: { voted: number; of: number };
  /** An active validator that missed the last 10 blocks or more in a row; null outside the active set or while unknown. */
  offline: boolean | null;
  /** How many blocks in a row up to the latest indexed one an active validator did not sign; null like `offline`. */
  missed_in_a_row: number | null;
  /** The highest block it was seen signing; null when none since the explorer watches signatures. */
  last_signed_height: number | null;
  /** The time of the `last_signed_height` block; null when unknown. */
  last_signed_time: string | null;
  /** How a currently jailed validator was jailed; null for any other. */
  jail: ValidatorJail | null;
  /**
   * Slashed, jailed or unjailed within the last `signed_blocks_window` blocks: the jail reset the slashing module's count, so
   * `missed_blocks` covers only the blocks since the unjail and `uptime` is null. Absent from older backends.
   */
  jailed_in_window?: boolean;
}

/** The latest `slashed` event of a jailed validator (unless an `unjailed` one is newer); the fields are null when the jail is below the indexed history. */
export interface ValidatorJail {
  height: number | null;
  time: string | null;
  reason: "downtime" | "double_sign" | null;
}

export interface ValidatorsSummary {
  bonded_tokens: string | null;
  staked_share: string | null;
  reward_rate: string | null;
  unbonding_period: number | null;
  top5_share: string | null;
  max_validators: number | null;
}

export interface ValidatorList extends Page<Validator> {
  summary: ValidatorsSummary | null;
}

/**
 * The Hall of Fame rule as the API states it: a vote on each of the last `proposals` closed proposals, at most
 * `max_missed_blocks` missed of the last `signed_blocks_window` blocks (null until known) and, when `upgrade` is set,
 * back at most `max_seconds_back` after that upgrade's halt.
 */
export interface HallOfFameRules {
  proposals: number;
  max_missed_blocks: number;
  signed_blocks_window: number | null;
  max_seconds_back: number;
  /** The upgrade whose halt members came back from in time; null while none is decided. */
  upgrade: { height: number; name: string } | null;
}

/** `GET /v1/validators/hall-of-fame`: the members, the smallest first, in one page, and the rule. */
export interface HallOfFame extends Page<Validator> {
  rules: HallOfFameRules;
}

export interface ValidatorEvent {
  height: number;
  tx_index: number;
  tx_hash: string | null;
  kind: string;
  details: Record<string, unknown> | null;
  time: string;
}

export interface ValidatorVote {
  proposal_id: number;
  title: string | null;
  option: string | null;
  options: unknown;
  height: number;
  time: string;
}

export interface ValidatorDetail extends Validator {
  account_address: string;
  consensus_address: string | null;
  consensus_pubkey: string | null;
  identity: string | null;
  website: string | null;
  security_contact: string | null;
  details: string | null;
  tombstoned: boolean;
  jailed_until: string | null;
  delegator_shares: string;
  commission_max_rate: string;
  commission_max_change_rate: string;
  commission_update_time: string | null;
  min_self_delegation: string | null;
  self_delegation: string | null;
  delegator_count: number | null;
  missed_blocks: number | null;
  signed_blocks_window: number | null;
  first_seen_height: number | null;
  first_seen_time: string | null;
  updated_at: string;
  recent_blocks: BlockSummary[];
  events: ValidatorEvent[];
  votes: ValidatorVote[];
}

/** A validator's net stake change in ubze, signed, over the last 24 hours and the last 7 days. */
export interface StakeChange {
  "24h": string;
  "7d": string;
}

/** `GET /v1/validators/stake-changes`, keyed by operator; a validator without movements in the last 7 days is left out. */
export interface StakeChanges {
  /** False while the 7-day window is not fully indexed: the figures are then partial. */
  complete: boolean;
  as_of_height: number;
  items: Record<string, StakeChange>;
}

export type StakeMovementKind = "delegate" | "undelegate" | "redelegate_in" | "redelegate_out" | "cancel_unbonding" | "create";

/** An item of `GET /v1/validators/{operator}/movements`. */
export interface StakeMovement {
  height: number;
  tx_hash: string;
  time: string;
  kind: StakeMovementKind;
  delegator: string;
  /** The other validator of a redelegation; null on every other kind. */
  counterparty_validator: { operator_address: string; moniker: string | null } | null;
  /** Positive ubze; `kind` tells the direction. */
  amount: string;
}

/** One numbered page of a validator's movements of the last 7 days, newest first. */
export interface StakeMovements {
  complete: boolean;
  /** The window's start; null before the backend has loaded it. */
  window_from: string | null;
  page: number;
  total: number;
  items: StakeMovement[];
}

// Accounts

export interface AccountDelegation {
  validator: string;
  moniker: string | null;
  amount: string;
}

export interface AccountUnbonding extends AccountDelegation {
  completion_time: string;
}

export interface AccountReward {
  validator: string;
  coins: Coin[];
}

export interface Account {
  address: string;
  label: Label | null;
  first_seen: { height: number; time: string } | null;
  last_seen_height: number | null;
  tx_count: number;
  activity_count: number;
  balances: Balance[];
  delegations: AccountDelegation[];
  unbonding: AccountUnbonding[];
  rewards: AccountReward[];
  total_staked: string | null;
  total_rewards: Coin[];
  live: { available: boolean };
}

/** What the account's open orders on one market lock of an asset: its sells under the base denom, its buys under the quote. */
export interface OpenOrdersMarket {
  market_id: string;
  base: string;
  quote: string;
  /** Base units of the asset. */
  amount: string;
  orders_count: number;
}

/** What the account's open orders lock of one denom, per market (largest first). */
export interface OpenOrdersAsset {
  denom: string;
  amount: string;
  orders_count: number;
  markets: OpenOrdersMarket[];
}

/** `/accounts/{address}/open-orders`: the tokens locked in the account's open DEX orders. */
export interface OpenOrders {
  /** "index" or "node": for debugging, the UI ignores it. */
  source: string;
  height: number;
  orders_count: number;
  markets_count: number;
  assets: OpenOrdersAsset[];
}

/** The activity list's category filters. */
export type ActivityCategory =
  | "sent"
  | "received"
  | "staking"
  | "dex"
  | "governance"
  | "tokens"
  | "rewards"
  | "burner"
  | "cross_chain"
  | "other";

export interface ActivityParams extends PageParams {
  category?: ActivityCategory;
  /** Only the rows whose deltas hold this base denom (the fee included). */
  denom?: string;
  /** A numbered page (1 = newest), `limit` rows each; the answer then carries `total`. */
  page?: number;
}

/** A numbered page of activity: `total` counts the address's rows (of the category, with one). */
export interface ActivityPage extends Page<Activity> {
  total: number;
}

/** The other party of an activity row: an account, a validator operator (with its moniker) or a module account (with its label). */
export interface ActivityCounterparty {
  address: string;
  label: Label | null;
  moniker: string | null;
}

/** A typed event naming the address, on a block-level row: attribute values decoded (strings, or arrays for repeated fields). */
export interface ActivityDetail {
  type: string;
  attrs: Record<string, unknown>;
}

/** What one transaction (`tx_hash` set) or one block's own events (`tx_hash` null) did to an address. */
export interface Activity {
  time: string;
  height: number;
  tx_hash: string | null;
  /** The classification's kind (`send`, `dex_fill`, …): `backend/internal/classify/classify.go`. */
  kind: string;
  category: ActivityCategory;
  is_signer: boolean;
  success: boolean;
  /** Null unless there is exactly one other party. */
  counterparty: ActivityCounterparty | null;
  /** The net balance change per denom, the fee included. */
  deltas: Balance[];
  msg_types: string[];
  /** Block-level rows, and the fills of a maker's `dex_maker_fill` row (chain v8.3.0); null on other transaction rows. */
  details: ActivityDetail[] | null;
  /** The transaction's fee when the address signed or paid it; null otherwise. */
  fee: Balance[] | null;
}

export interface IbcListParams extends PageParams {
  direction?: "in" | "out";
}

// Tokens

export type TokenKind = "native" | "factory" | "ibc" | "lp" | "unknown";

export interface TokenListParams extends PageParams {
  kind?: TokenKind;
}

export interface OriginChain {
  chain_id: string;
  name: string | null;
  logo_url: string | null;
  /** The chain registry's status: live, upcoming, or killed (the chain was shut down); null when unknown. */
  status: string | null;
}

/** BZE's channel of an IBC denom's first hop: its state (open, closed…) and its light client's status (active, expired, frozen). */
export interface TokenIbcChannel {
  channel_id: string;
  state: string | null;
  client_status: string | null;
}

/** `dex`: the USDC pool's spot price, else the last trade, averaged over the USDC and BZE routes; `coingecko`: CoinGecko by chain-registry id. */
export type PriceSource = "dex" | "coingecko";

export interface TokenSummary {
  denom: string;
  symbol: string | null;
  name: string | null;
  kind: TokenKind | (string & {});
  exponent: number;
  supply: string | null;
  holders_count: number | null;
  price_usd: string | null;
  price_change_24h_pct: string | null;
  /** Where `price_usd` comes from: the DEX price chain or CoinGecko; null while unpriced. */
  price_source: PriceSource | null;
  halted: boolean;
  logo_url: string | null;
  origin_chain: OriginChain | null;
  /** The block time of the denom's `created` token event; null without one. */
  created_time: string | null;
  /** The port/channel pairs of an IBC denom's path; null for the other kinds. */
  ibc_hops: number | null;
  /** The chain of the first hop of a multi-hop IBC denom (it came through it); null otherwise. */
  via_chain: OriginChain | null;
  /** The two assets of a liquidity-pool share; null for the other kinds. */
  lp_pair: LpPair | null;
  /** BZE's channel of an IBC denom's first hop; null for the other kinds and until known. */
  ibc_channel: TokenIbcChannel | null;
  /** An IBC denom that can no longer travel back: closed channel, expired or frozen client, or a shut-down chain. */
  stranded: boolean;
}

export interface LpPair {
  base: string;
  quote: string;
}

/** A module account: GET /api/v1/modules. */
export interface ModuleAccount {
  address: string;
  name: string;
  module: string;
  /** True for a module account the chain retired in v8.3.0; its history stays. */
  retired: boolean;
}

/** What moved of a denom in a window: `amount` summed in base units. */
export interface TransferVolume {
  count: number;
  amount: string;
}

/** One event in a denom's history; `tx_hash` is null for a block-level halt. */
export interface TokenEvent {
  height: number;
  tx_index: number;
  seq: number;
  tx_hash: string | null;
  kind:
    | "created"
    | "minted"
    | "burned"
    | "admin_changed"
    | "metadata_changed"
    | "branding_changed"
    | "market_created"
    | "pool_created"
    | "halted"
    | "unhalted"
    | (string & {});
  actor: string | null;
  actor_label: Label | null;
  amount: string | null;
  details: Record<string, unknown> | null;
  time: string;
}

/** The token page: the list item plus its origin, first sight, admin, markets, metadata and newest events. */
export interface Token extends TokenSummary {
  /** An LP token's pool price state (see pool-price.ts); null for other kinds or when unreadable. */
  pool?: import("./pool-price").PoolPrice | null;
  description: string | null;
  origin_chain_id: string | null;
  ibc_base_denom: string | null;
  ibc_path: string | null;
  creator: string | null;
  creator_label: Label | null;
  /** Null once renounced (and for every denom that is not a factory one). */
  admin: string | null;
  admin_label: Label | null;
  created_height: number | null;
  created_tx_hash: string | null;
  website: string | null;
  /** Tradebin market ids, `base/quote`. */
  markets: string[];
  price_updated_at: string | null;
  metadata: unknown;
  updated_at: string;
  /** The newest 20 events, newest first. */
  events: TokenEvent[];
  events_next_cursor: string | null;
  transfers_24h: TransferVolume;
  /** Factory tokens, chain v8.3.0: false once minting is off for good; null when unknown or not a factory token. */
  mintable: boolean | null;
  /** Factory tokens, chain v8.3.0: the fee settings; null when unknown or not a factory token. */
  config: TokenConfig | null;
  /** The denom's IBC rate limits (chain v8.3.0); absent from older API answers, empty without any. */
  rate_limits?: RateLimit[];
}

/** A factory token's fee settings; the ratios are decimal strings, the pool is null for none (or a module account). */
export interface TokenConfig {
  community_pool: string | null;
  community_pool_label: Label | null;
  transfer_fee: string;
  gas_surcharge: string;
}

/** A holder in the last snapshot; `share_pct` of the supply, null without one. */
export interface TokenHolder {
  rank: number;
  address: string;
  label: Label | null;
  balance: string;
  share_pct: string | null;
}

/** One move of a denom, with where it happened. */
export interface TokenTransfer extends Transfer {
  height: number;
  tx_index: number;
  tx_hash: string | null;
  time: string;
  /** type_url of the transfer's message (an authz MsgExec's inner type when its messages share one); null for the fee and block-level rows */
  msg_type: string | null;
}

// Proposals

export type ProposalKind =
  | "software_upgrade"
  | "community_pool_spend"
  | "parameter_change"
  | "cointrunk_publisher"
  | "ibc_client_update"
  | "text"
  | "other";

export type ProposalStatus = "deposit_period" | "voting_period" | "passed" | "rejected" | "failed" | "canceled" | "dropped";

export interface ProposalListParams extends PageParams {
  status?: ProposalStatus;
}

/** A proposal's vote count in base units of the bond denom. */
export interface Tally {
  yes: string;
  no: string;
  abstain: string;
  no_with_veto: string;
}

export interface ProposalSummary {
  id: number;
  title: string;
  kind: ProposalKind | (string & {});
  status: ProposalStatus;
  expedited: boolean;
  submit_time: string;
  deposit_end_time: string | null;
  voting_start_time: string | null;
  voting_end_time: string | null;
  /** Null until the state sync tallies the proposal. */
  tally: Tally | null;
  /** The share of the bonded tokens that voted, percent with five decimals. */
  turnout_pct: string | null;
  /**
   * Where the bonded tokens behind the turnout come from: `sync` while the
   * proposal voted, `archive` read after the fact by the snapshots command
   * (historical); null without them.
   */
  tally_source: "sync" | "archive" | null;
}

export interface Proposal extends ProposalSummary {
  summary: string | null;
  metadata: string | null;
  proposer: string | null;
  proposer_label: Label | null;
  message_types: string[];
  /** Proto JSON; a legacy content inside its `MsgExecLegacyContent`. */
  messages: Record<string, unknown>[] | null;
  total_deposit: Coin[] | null;
  tally_bonded_tokens: string | null;
  tally_updated_at: string | null;
  submit_height: number | null;
  submit_tx_hash: string | null;
  resolved_height: number | null;
  /** Bonded validators whose owner voted, of all bonded validators. */
  /** Validators whose owner voted, whatever their status today; `total` is the active set while voting, null once voting ended. */
  validators_voted: { voted: number; total: number | null };
  /** The accounts that voted (one vote each, the latest). */
  votes_count: number;
  /**
   * The validator set the tally counted (the CometBFT set at `height`, the
   * validators jailed in the tally's block left out): `size` validators, of
   * which `non_voters_count` did not vote. Null until the state sync recorded
   * it, and while voting is open.
   */
  active_set: ActiveSet | null;
  /** A passed software upgrade's halt (`GET /upgrades/{height}` has who came back when); null for every other proposal. */
  upgrade: ProposalUpgrade | null;
  updated_at: string;
}

export interface ActiveSet {
  height: number;
  size: number;
  non_voters_count: number;
}

/**
 * The halt of a passed software upgrade planned at `height`: the old binary
 * decides that block and stops, so `halt_time` is when `height` was decided
 * and `resume_time` when the next block was. Both null until the explorer has
 * read the blocks after the halt; `watched` when its halt watch ran during it.
 */
export interface ProposalUpgrade {
  height: number;
  halt_time: string | null;
  resume_time: string | null;
  watched: boolean;
  downtime_seconds: number | null;
}

/** `GET /upgrades/{height}`: the upgrade's halt and every validator of the set at the halt, with when it came back. */
export interface Upgrade extends ProposalUpgrade {
  /** Null for an emergency halt. */
  proposal_id: number | null;
  name: string;
  kind: UpgradeKind;
  reason: string | null;
  scheduled_by: string | null;
  scheduled_tx_hash: string | null;
  /** A governance plan an emergency halt at that height replaced on chain: the chain never halted for it. */
  superseded_by_height: number | null;
  active_set_size: number | null;
  /** The last height read for signatures: the window ends `window_end_height − height` blocks after the halt. */
  window_end_height: number | null;
  /** Null while the blocks after the halt are still being read. */
  computed_at: string | null;
  /** Sorted by `back_time`, the ones not back (null) last, then by power. */
  members: UpgradeMember[];
}

/**
 * A validator of the set at an upgrade's halt. `back_source` `halt_vote`: the
 * halt watch saw it voting during the halt, `back_time` is that poll (about
 * 5 s precise); `commit`: `back_time` is when the first block it signed was
 * decided (the restart itself for one that signed the first block), with
 * `first_signed_height` and `blocks_needed` (blocks after the halt). All
 * null while it is not back.
 */
export interface UpgradeMember {
  /** Null (and `moniker` too) when no validator is known with the consensus address. */
  operator_address: string | null;
  /** Upper-case hex. */
  consensus_address: string;
  moniker: string | null;
  voting_power: number;
  /** Its share of the set's power, percent with five decimals. */
  power_pct: string;
  back_time: string | null;
  back_source: "halt_vote" | "commit" | null;
  vote_time: string | null;
  /** `back_time` minus the halt, never negative. */
  seconds_back: number | null;
  first_signed_height: number | null;
  blocks_needed: number | null;
}

/** A validator of a closed proposal's tally set that did not vote, largest power first. */
export interface ProposalNonVoter {
  /** Null (and `moniker` too) when no validator is known with the consensus address. */
  operator_address: string | null;
  /** Upper-case hex. */
  consensus_address: string;
  moniker: string | null;
  voting_power: number;
  /** Its share of the set's power, percent with five decimals. */
  power_pct: string;
}

export type VoteOption = "yes" | "no" | "abstain" | "no_with_veto";

export interface VoteListParams extends PageParams {
  /** A single option, or `weighted` for the split votes. */
  option?: VoteOption | "weighted";
  /** `validators`: the votes of accounts owning a validator. */
  voter?: "validators";
}

/** Where a vote or deposit row comes from: an indexed transaction, or the archive's state before the tally. */
export type RowSource = "event" | "archive";

export interface ProposalVote {
  voter: string;
  voter_label: Label | null;
  /** Null for a split vote (`options` holds the weights). */
  option: VoteOption | null;
  options: unknown;
  height: number;
  tx_index: number;
  tx_hash: string | null;
  time: string;
  /** The validator the voter owns, with its current share; null for other voters. */
  validator: string | null;
  validator_operator: string | null;
  voting_power_pct: string | null;
  /** `archive`: read from the state before the tally (historical: tx_index -1, no tx_hash, the tally block's time). */
  source: RowSource;
}

export interface ProposalDeposit {
  depositor: string;
  depositor_label: Label | null;
  amount: Coin[] | null;
  height: number;
  tx_index: number;
  tx_hash: string | null;
  time: string;
  /** `archive`: the depositor's total read from the state before the tally (historical, no tx_hash). */
  source: RowSource;
}

// Statistics

/** One stored UTC day of `/stats`. */
export interface StatsDay {
  day: string;
  blocks: number;
  txs: number;
  txs_failed: number;
  active_addresses: number;
  new_addresses: number;
  transfers: number;
  fees: string;
  avg_block_time_ms: number | null;
}

/** The average block time from `from_height` to the latest indexed block; null when `from_height` is not indexed. */
export interface BlockTimeWindow {
  blocks: number;
  from_height: number;
  avg_block_time_ms: number | null;
}

/** `GET /stats`: the home tiles; every chain-state field is null until its row exists. */
export interface Stats {
  latest_height: number | null;
  latest_time: string | null;
  avg_block_time_ms: number | null;
  /** Over the last 10k, 30k, 50k and 100k blocks, in this order; empty before the first block. */
  block_time_windows: BlockTimeWindow[];
  txs_24h: number | null;
  bonded_tokens: string | null;
  supply: string | null;
  community_pool: string | null;
  staked_share: string | null;
  inflation: string | null;
  reward_rate: string | null;
  validators: { active: number; total: number } | null;
  max_validators: number | null;
  unbonding_period: number | null;
  price_usd: string | null;
  price_change_24h_pct: string | null;
  daily: StatsDay[];
  today: StatsDay | null;
}

// Search

export interface SearchResult {
  type: "block" | "transaction" | "account" | "validator" | (string & {});
  id: string;
  label: string;
  /** Accounts only: whether the explorer has seen the address. */
  indexed?: boolean;
}

export interface SearchResponse {
  results: SearchResult[];
}

// Status

export interface Status {
  live_fill: {
    healthy: boolean;
    checked_at: string | null;
    db_height: number | null;
    node_height: number | null;
    archive_height: number | null;
  };
  back_fill: {
    status: "finished" | "in_progress";
    oldest_height: number | null;
  };
}

// Parameters

/** A module's live parameters (proto JSON as the node answers) and its latest recorded change. */
export interface ModuleParams {
  params: Record<string, unknown>;
  last_change: { height: number; time: string; proposal_id: number | null } | null;
}

/** The modules `GET /params` answers. */
export type ParamModule =
  | "txfeecollector"
  | "staking"
  | "mint"
  | "distribution"
  | "slashing"
  | "gov"
  | "tradebin"
  | "tokenfactory"
  | "rewards"
  | "burner"
  | "cointrunk"
  | "dao"
  | "guardian";

/**
 * `GET /params`: by module name; a module the node failed to answer is absent.
 * Beside the modules the answer holds `chain: { v830: boolean }` (false only
 * when the node runs a chain older than v8.3.0).
 */
export type ChainParams = Partial<Record<ParamModule, ModuleParams>> & { chain?: { v830: boolean } };

// Raw JSON proxied from archive nodes

/** A node's JSON-RPC response body, verbatim. */
export type RawRpcResponse = Record<string, unknown>;

export interface RawTx {
  height: number;
  index: number;
  /** The base64 transaction. */
  tx: string;
  tx_result: Record<string, unknown>;
}

/** `GET /upgrades/live` while the chain is not halted for a software upgrade (or the explorer is merely behind). */
export interface NotHalted {
  halted: false;
}

/** A validator of the set at the halt height, by voting power. `back`: voted at the halt height, any round; `prevote`/`precommit`: in the current round. */
export interface LiveHaltMember {
  consensus_address: string;
  operator_address: string | null;
  moniker: string | null;
  voting_power: string;
  back: boolean;
  prevote: boolean;
  precommit: boolean;
}

/** `GET /upgrades/live` while consensus waits at `halt_height` for the upgrade planned at `height`. Powers are consensus powers; the chain resumes once precommits pass two thirds of `total_power`. */
export interface Halted {
  halted: true;
  height: number;
  halt_height: number;
  /** Null for an emergency halt. */
  proposal_id: number | null;
  name: string;
  kind: UpgradeKind;
  /** An emergency halt's reason and signer; null for a governance upgrade. */
  reason: string | null;
  scheduled_by: string | null;
  round: number;
  halted_since: string;
  checked_at: string;
  total_power: string;
  back_power: string;
  prevote_power: string;
  precommit_power: string;
  members: LiveHaltMember[];
}

export type LiveHalt = NotHalted | Halted;

// DAOs

export type DaoType = "static_list" | "stake";

export interface DaoListParams extends PageParams {
  type?: DaoType;
  /** DAOs run by this address. */
  admin?: string;
}

/** An item of `/daos`. */
export interface DaoSummary {
  id: number;
  name: string;
  type: DaoType | (string & {});
  address: string;
  admin: string;
  admin_label: Label | null;
  self_governed: boolean;
  created_time: string | null;
  /** Proposals open for votes; present once the proposals backend ships. */
  proposals_open?: number;
}

/** `/daos`: `supported` is false on a node that has not upgraded to chain v8.3.0. */
export interface DaoList extends Page<DaoSummary> {
  supported: boolean;
}

export interface DaoConfig {
  min_quorum: string;
  threshold: string;
  voting_period_seconds: number;
  allow_expedite: boolean;
  expedited_period_seconds: number;
  expedite_quorum: string;
  expedite_threshold: string;
  open_submission: boolean;
  proposal_cost: Balance | null;
  proposal_deposit: Balance | null;
  deposit_refund_policy: string;
  cost_destination: string;
  kept_deposit_destination: string;
}

export interface DaoStakeSource {
  sr_id: string | null;
  dr_denom: string | null;
  staking_denom: string;
  staked_amount: Balance;
}

/** The DAO as the chain holds it now; only `available` is set when the node did not answer. */
export interface DaoLive {
  available: boolean;
  id?: number;
  address?: string;
  type?: DaoType | (string & {});
  name?: string;
  admin_seq?: number;
  pending_admin_seq?: number;
  admin?: string;
  pending_admin?: string;
  description?: string;
  config?: DaoConfig;
  members?: string[];
  electorate?: { sr_ids: string[]; dr_denom: string };
  created_at?: string;
  electorate_stake?: { sources: DaoStakeSource[]; voting_stake: Balance };
}

/** The account that ultimately runs a DAO, following the admin chain. */
export interface DaoController {
  address: string;
  label: Label | null;
  end_reason: string;
  /** The DAO addresses the chain visited, in order, starting with the queried DAO itself. */
  path: string[];
}

/** `/daos/{id}`. */
export interface Dao extends DaoSummary {
  address_label: Label | null;
  created_height: number | null;
  created_tx_hash: string | null;
  creator: string | null;
  creator_label: Label | null;
  updated_height: number | null;
  live: DaoLive;
  controller: DaoController | null;
  treasury: Balance[];
}

/** An item of `/daos/{id}/history`: `attrs` are the chain event's attributes. */
export interface DaoEvent {
  height: number;
  tx_index: number;
  msg_index: number;
  seq: number;
  type: string;
  attrs: Record<string, unknown>;
  tx_hash: string | null;
  time: string;
}

export type DaoProposalStatus = "voting" | "rejected" | "executed" | "execution_failed" | "expired" | "cancelled";

export interface DaoProposalListParams extends PageParams {
  status?: DaoProposalStatus;
}

/** An item of `/daos/{id}/proposals`. Tallies are base units of the DAO's stake denom (member votes for a member list), decimal strings. */
export interface DaoProposalSummary {
  id: number;
  dao_id: number | null;
  title: string | null;
  /** Null on a placeholder row (not open). */
  status: DaoProposalStatus | (string & {}) | null;
  proposer: string | null;
  proposer_label: Label | null;
  expedited: boolean | null;
  submit_time: string | null;
  voting_end: string | null;
  yes: string | null;
  no: string | null;
  abstain: string | null;
  /** The voting power the votes are measured against, pinned at submission. */
  denominator: string | null;
  settled_height: number | null;
  message_types: string[];
}

/** The decision bars of the regular rule at voting end. */
export interface DaoRegularChecks {
  quorum_met: boolean;
  threshold_met: boolean;
  passes: boolean;
}

/** The early-settle bars of an expedited proposal, against the full voting power. */
export interface DaoExpediteChecks {
  quorum_met: boolean;
  yes_met: boolean;
  passes: boolean;
}

/** The denom a stake DAO's weights are counted in; null for member lists. */
export interface DaoWeightDenom {
  denom: string;
  symbol: string | null;
  exponent: number | null;
}

/** `/dao-proposals/{id}`. */
export interface DaoProposal extends DaoProposalSummary {
  dao: { id: number; name: string; type: DaoType | (string & {}) } | null;
  summary: string | null;
  /** The messages the proposal runs as the DAO, as proto JSON with `@type`. */
  msgs: Record<string, unknown>[] | null;
  submit_height: number | null;
  submit_tx_hash: string | null;
  pinned_config: Record<string, unknown> | null;
  tally_updated_at: string | null;
  /** Voting and past its end: anyone can settle it now. */
  voting_ended: boolean;
  expedite_settleable: boolean;
  retry_deadline: string | null;
  settled_tx_hash: string | null;
  expedited_early: boolean | null;
  executed: boolean | null;
  execution_error: string | null;
  deposit_refunded: boolean | null;
  deposit_destination: string | null;
  deposit_amount: string | null;
  cancelled_height: number | null;
  cleaned_height: number | null;
  votes_count: number;
  weight_denom: DaoWeightDenom | null;
  checks: { regular: DaoRegularChecks; expedite: DaoExpediteChecks | null } | null;
}

export type DaoVoteOption = "yes" | "no" | "abstain";

export interface DaoVoteListParams extends PageParams {
  option?: DaoVoteOption;
}

/** An item of `/dao-proposals/{id}/votes`: `effective_weight` is what is left of `weight` after later stake or membership changes. */
export interface DaoVote {
  voter: string;
  voter_label: Label | null;
  option: DaoVoteOption | (string & {});
  weight: string;
  effective_weight: string;
  height: number;
  tx_hash: string | null;
  time: string;
}

export interface DaoVoteList extends Page<DaoVote> {
  weight_denom: DaoWeightDenom | null;
}

// Cross-chain (IBC channels and the rate limits of chain v8.3.0)

export interface IbcChannel {
  channel_id: string;
  port_id: string;
  /** `open`, `closed`, `init`, `tryopen`… */
  state: string | null;
  /** Its light client; null until asked. */
  client_status: "active" | "expired" | "frozen" | null;
  client_id: string | null;
  connection_id: string | null;
  counterparty_channel_id: string | null;
  counterparty: CounterpartyChain;
  escrow_address: string;
  updated_at: string;
}

/** One direction of a rate limit in its current window; amounts are base units. */
export interface RateLimitDirection {
  /** The quota: a percent of the channel value, as a decimal string. */
  max_percent: string;
  threshold: string;
  /** This direction's flow minus the opposite one; negative when more went the other way. */
  net_flow: string;
  /** The net flow floored at 0. */
  used: string;
  remaining: string;
  /** One decimal; null for a threshold of 0. */
  used_pct: number | null;
  /** False only for a channel value of 0, which the module never refuses. */
  enforced: boolean;
}

export interface RateLimit {
  denom: string;
  symbol: string | null;
  exponent: number;
  logo_url: string | null;
  channel_id: string;
  counterparty: CounterpartyChain;
  window_hours: number;
  /** The next reset; null when the window does not divide 24 hours. */
  next_reset: string | null;
  channel_value: string;
  inflow: string;
  outflow: string;
  send: RateLimitDirection;
  recv: RateLimitDirection;
}

export interface RateLimitList {
  /** False (and no items) for a node from before chain v8.3.0. */
  supported: boolean;
  items: RateLimit[];
  blacklisted_denoms: string[];
}

// Emergency (chain v8.3.0, x/guardian)

export interface EmergencyDenom {
  denom: string;
  symbol: string | null;
  exponent: number;
  logo_url: string | null;
}

export interface EmergencyChannel {
  channel_id: string;
  counterparty_chain_id: string | null;
  counterparty_chain_name: string | null;
}

export interface EmergencyPlan {
  name: string;
  height: number;
  info: string;
  /** The plan of an emergency halt, not a governance upgrade. */
  emergency: boolean;
}

/** `GET /emergency`: every emergency switch at `height`. */
export interface Emergency {
  /** False on a node from before chain v8.3.0 (every list is then empty). */
  supported: boolean;
  height: number;
  active: boolean;
  /** `label_kind` is `dao` for a DAO (its label reads "DAO #id · name"). */
  guardian: { address: string; label: string | null; label_kind: string | null } | null;
  automation_paused: boolean;
  closed_channels: EmergencyChannel[];
  blocked_denoms: EmergencyDenom[];
  /** Type URLs the circuit breaker switched off. */
  disabled_messages: string[];
  halted_denoms: EmergencyDenom[];
  plan: EmergencyPlan | null;
}

export type EmergencyActionName =
  | "tighten_rate_limit"
  | "block_denom"
  | "unblock_denom"
  | "disable_messages"
  | "enable_messages"
  | "halt_trading"
  | "unhalt_trading"
  | "halt_chain"
  | "pause_automation"
  | "resume_automation"
  | "close_channel"
  | "reopen_channel"
  | "set_guardian";

/** One item of `GET /emergency/actions`. `tx_hash` is null for a block-level row and a proposal's message. */
export interface EmergencyAction {
  height: number;
  time: string;
  tx_hash: string | null;
  action: EmergencyActionName | (string & {});
  by: "guardian" | "governance";
  signer: string | null;
  details: Record<string, unknown>;
  proposal_id: number | null;
  /** How a guardian action run inside another message reached the chain; null for the others. */
  via: EmergencyVia | null;
}

/** The wrapper of a nested guardian action: a grantee's authz `MsgExec`, or a DAO (its admin, or one of its proposals); `dao_id` is null when the indexer could not read it. */
export type EmergencyVia = { kind: "authz"; grantee: string } | { kind: "dao"; dao_id: number | null; proposal_id: number | null };
