// Package dto holds the JSON shapes of the /api/v1 routes and the keyset
// cursor. Field names are snake_case; amounts and other big decimals are
// strings; times are RFC 3339 in UTC; an absent value is null, never a
// missing field.
package dto

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/bze-alphateam/bze-scan/backend/app/repository"
	"github.com/bze-alphateam/bze-scan/backend/internal/logourl"
)

// List is the shape of every list response. NextCursor is null on the last
// page.
type List[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

// PagedList is a List with the number of rows across every page, for
// numbered pages; Total is only set when a page number was asked for.
type PagedList[T any] struct {
	List[T]
	Total *int64 `json:"total,omitempty"`
}

// ErrInvalidCursor is returned for a cursor this API did not produce.
var ErrInvalidCursor = errors.New("invalid cursor")

// EncodeCursor turns the key tuple of the last item of a page into the
// opaque cursor of the next page: base64 (URL alphabet, no padding) of the
// keys joined by ":".
func EncodeCursor(keys ...int64) string {
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = strconv.FormatInt(k, 10)
	}
	return base64.RawURLEncoding.EncodeToString([]byte(strings.Join(parts, ":")))
}

// DecodeCursor returns the n keys of a cursor made by EncodeCursor. Every key
// must be a non-negative integer.
func DecodeCursor(cursor string, n int) ([]int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	parts := strings.Split(string(raw), ":")
	if len(parts) != n {
		return nil, ErrInvalidCursor
	}
	keys := make([]int64, n)
	for i, p := range parts {
		k, err := strconv.ParseInt(p, 10, 64)
		if err != nil || k < 0 || strconv.FormatInt(k, 10) != p {
			return nil, ErrInvalidCursor
		}
		keys[i] = k
	}
	return keys, nil
}

// BlockSummary is an item of GET /api/v1/blocks.
type BlockSummary struct {
	Height              int64     `json:"height"`
	Time                time.Time `json:"time"`
	Hash                string    `json:"hash"`
	TxCount             int64     `json:"tx_count"`
	TxFailedCount       int64     `json:"tx_failed_count"`
	ProposerConsAddress *string   `json:"proposer_cons_address"`
	BlockTimeMs         *int64    `json:"block_time_ms"`
	SizeBytes           *int64    `json:"size_bytes"`
	// Proposer is null while no synced validator has the proposer's
	// consensus address.
	Proposer *Proposer `json:"proposer"`
}

// Proposer names the validator that proposed a block.
type Proposer struct {
	OperatorAddress string `json:"operator_address"`
	Moniker         string `json:"moniker"`
}

// Block is GET /api/v1/blocks/{height}.
type Block struct {
	BlockSummary
	Minted             *string         `json:"minted"`
	Inflation          *string         `json:"inflation"`
	FeesDistributed    json.RawMessage `json:"fees_distributed"`
	SignaturesCount    *int64          `json:"signatures_count"`
	SignaturesPowerPct *string         `json:"signatures_power_pct"`
	Transactions       []BlockTx       `json:"transactions"`
	// Transfers are the moves the chain made by itself in the block, the
	// routine minting and fee distribution left out.
	Transfers []Transfer `json:"transfers"`
	// TransfersCount counts every transfer of the block, the transactions'
	// and the block's own; /blocks/{height}/transfers lists them.
	TransfersCount int64 `json:"transfers_count"`
	// Events are the block's first classified finalize-block events;
	// EventsNextCursor continues them on /blocks/{height}/events, null when
	// they are all here.
	Events           []BlockEvent `json:"events"`
	EventsNextCursor *string      `json:"events_next_cursor"`
	// Upgrade is the upgrade planned at this height (the chain halted after
	// deciding the block; GET /upgrades/{height} has who came back when),
	// null when none.
	Upgrade *BlockUpgrade `json:"upgrade"`
}

// BlockUpgrade is the upgrade planned at a block's height: Kind
// "governance" (ProposalID planned it) or "emergency" (an emergency halt:
// ProposalID null, Reason, ScheduledBy and ScheduledTxHash set, the
// transaction null when governance ran it).
type BlockUpgrade struct {
	Kind            string  `json:"kind"`
	Name            string  `json:"name"`
	ProposalID      *int64  `json:"proposal_id"`
	Reason          *string `json:"reason"`
	ScheduledBy     *string `json:"scheduled_by"`
	ScheduledTxHash *string `json:"scheduled_tx_hash"`
}

// Transfer is one coin moved by a transfer, a mint or a burn, in base
// units. MsgIndex is null for the fee and for a block's own transfers;
// Sender is null for a mint, Recipient for a burn. Symbol and Exponent are
// null when the explorer does not know the denom, the labels when it does
// not know the address.
type Transfer struct {
	Seq            int64   `json:"seq"`
	MsgIndex       *int64  `json:"msg_index"`
	Kind           string  `json:"kind"`
	Sender         *string `json:"sender"`
	SenderLabel    *Label  `json:"sender_label"`
	Recipient      *string `json:"recipient"`
	RecipientLabel *Label  `json:"recipient_label"`
	Denom          string  `json:"denom"`
	Amount         string  `json:"amount"`
	Symbol         *string `json:"symbol"`
	Exponent       *int    `json:"exponent"`
}

// BlockEvent is a classified finalize-block event: its position in the
// block's events, its type and its attributes (typed-event values decoded).
type BlockEvent struct {
	Seq   int64           `json:"seq"`
	Type  string          `json:"type"`
	Attrs json.RawMessage `json:"attrs"`
}

// BlockTx is a transaction of the block page.
type BlockTx struct {
	Height       int64           `json:"height"`
	TxIndex      int64           `json:"tx_index"`
	Hash         string          `json:"hash"`
	Success      bool            `json:"success"`
	MsgTypes     []string        `json:"msg_types"`
	Fee          json.RawMessage `json:"fee"`
	Signer       *string         `json:"signer"`
	GasWanted    *int64          `json:"gas_wanted"`
	GasUsed      *int64          `json:"gas_used"`
	FirstMessage *FirstMessage   `json:"first_message"`
}

// FirstMessage is the message at index 0 of a transaction, what a list
// summarises the transaction by. Body is the decoded message as proto
// JSON, null when it could not be decoded.
type FirstMessage struct {
	TypeURL string          `json:"type_url"`
	Module  *string         `json:"module"`
	Body    json.RawMessage `json:"body"`
}

// TxSummary is an item of GET /api/v1/txs. FirstMessage is null for a
// transaction without messages.
type TxSummary struct {
	Height       int64           `json:"height"`
	TxIndex      int64           `json:"tx_index"`
	Hash         string          `json:"hash"`
	Time         time.Time       `json:"time"`
	Success      bool            `json:"success"`
	MsgCount     int64           `json:"msg_count"`
	MsgTypes     []string        `json:"msg_types"`
	Fee          json.RawMessage `json:"fee"`
	Signer       *string         `json:"signer"`
	FirstMessage *FirstMessage   `json:"first_message"`
}

// BlockTransfer is an item of GET /api/v1/blocks/{height}/transfers: a
// transfer with the index and hash of its transaction, -1 and null for the
// block's own.
type BlockTransfer struct {
	TxIndex int64   `json:"tx_index"`
	TxHash  *string `json:"tx_hash"`
	Transfer
}

// Tx is GET /api/v1/txs/{hash}.
type Tx struct {
	TxSummary
	Code      int64     `json:"code"`
	Codespace *string   `json:"codespace"`
	ErrorLog  *string   `json:"error_log"`
	GasWanted *int64    `json:"gas_wanted"`
	GasUsed   *int64    `json:"gas_used"`
	FeePayer  *string   `json:"fee_payer"`
	Signers   []string  `json:"signers"`
	Memo      *string   `json:"memo"`
	Messages  []Message `json:"messages"`
	// Transfers are the coins the transaction moved, the fee first; a failed
	// transaction has its fee only.
	Transfers []Transfer `json:"transfers"`
	// Dex is the order book outcome of the transaction's order messages;
	// null when it has none.
	Dex *TxDex `json:"dex"`
	// IBCTransfers are the cross-chain transfers the transaction created or
	// settled (a relayer's transaction may settle several); null when it has
	// none.
	IBCTransfers []IBCTransfer `json:"ibc_transfers"`
}

// Message is a message of the transaction page. Body is the decoded message
// as proto JSON, null when it could not be decoded; Events are the message's
// events in emission order.
type Message struct {
	MsgIndex int64           `json:"msg_index"`
	TypeURL  string          `json:"type_url"`
	Sender   *string         `json:"sender"`
	Module   *string         `json:"module"`
	Body     json.RawMessage `json:"body"`
	Events   json.RawMessage `json:"events"`
}

// Validator is an item of GET /api/v1/validators. VotingPowerPct and
// Uptime are percentages with five decimals; Rank and VotingPowerPct are
// null for a validator outside the active set, Uptime too (and while its
// signing window is unknown). LogoURL is the Keybase picture of its identity,
// null without an identity or a picture.
type Validator struct {
	Rank            *int64  `json:"rank"`
	Moniker         string  `json:"moniker"`
	OperatorAddress string  `json:"operator_address"`
	Tokens          string  `json:"tokens"`
	VotingPowerPct  *string `json:"voting_power_pct"`
	CommissionRate  string  `json:"commission_rate"`
	Uptime          *string `json:"uptime"`
	Jailed          bool    `json:"jailed"`
	Status          string  `json:"status"`
	LogoURL         *string `json:"logo_url"`
	// MissedBlocks and SignedBlocksWindow are the slashing module's signing
	// info: blocks missed in the last SignedBlocksWindow blocks; null until
	// known.
	MissedBlocks       *int64      `json:"missed_blocks"`
	SignedBlocksWindow *int64      `json:"signed_blocks_window"`
	RecentVotes        RecentVotes `json:"recent_votes"`
	// Offline is whether an active validator missed the last
	// repository.OfflineMissedInARow blocks or more in a row, null for a
	// validator outside the active set or while unknown. MissedInARow is
	// that count, LastSignedHeight the highest block it was seen signing.
	Offline          *bool  `json:"offline"`
	MissedInARow     *int64 `json:"missed_in_a_row"`
	LastSignedHeight *int64 `json:"last_signed_height"`
	// LastSignedTime is the time of the LastSignedHeight block, null when
	// unknown.
	LastSignedTime *time.Time `json:"last_signed_time"`
	// Jail is set for a currently jailed validator, null otherwise.
	Jail *Jail `json:"jail"`
	// JailedInWindow is whether the validator was slashed, jailed or
	// unjailed within the last SignedBlocksWindow blocks: the jail reset the slashing
	// module's count, so MissedBlocks covers only the blocks since the
	// unjail and Uptime is null.
	JailedInWindow bool `json:"jailed_in_window"`
}

// Jail is how a currently jailed validator was jailed: the latest slashed
// event after the latest unjailed one (the block that jailed it). Height and Time are null when
// that happened below the indexed range; Reason is downtime, double_sign or
// null when unknown. Its last signed block is the validator's top-level
// last_signed_height / last_signed_time.
type Jail struct {
	Height *int64     `json:"height"`
	Time   *time.Time `json:"time"`
	Reason *string    `json:"reason"`
}

// RecentVotes is how many (Voted) of the last Of proposals whose voting
// ended (ten, fewer while the chain has fewer) the validator voted on,
// whatever the option.
type RecentVotes struct {
	Voted int64 `json:"voted"`
	Of    int64 `json:"of"`
}

// NewValidator maps a validator list row. Uptime is 1 − missed / window,
// from the slashing module's signing info, in percent, null unless the
// validator is bonded and not jailed: the slashing module stops counting
// outside the active set, so the figure would be stale. It is null too
// while a slash or jail lies within the signing window: the jail reset the
// count, so the figure would cover only the blocks since the unjail.
//
// logos decides its logo.
func NewValidator(v repository.ValidatorSummary, logos logourl.Sanitizer) Validator {
	var up *string
	if v.Status == "bonded" && !v.Jailed && !v.JailedInWindow {
		up = uptime(v.MissedBlocks, v.SignedBlocksWindow)
	}
	return Validator{
		Rank: v.Rank, Moniker: v.Moniker, OperatorAddress: v.OperatorAddress, Tokens: v.Tokens,
		VotingPowerPct: v.VotingPowerPct, CommissionRate: v.CommissionRate, Jailed: v.Jailed, Status: v.Status,
		Uptime: up, LogoURL: logo(logos, v.LogoURL),
		MissedBlocks: v.MissedBlocks, SignedBlocksWindow: v.SignedBlocksWindow,
		RecentVotes:  RecentVotes{Voted: v.RecentVotes, Of: v.RecentProposals},
		Offline:      offline(v.MissedInARow),
		MissedInARow: v.MissedInARow, LastSignedHeight: v.LastSignedHeight,
		LastSignedTime: utc(v.LastSignedTime), Jail: newJail(v), JailedInWindow: v.JailedInWindow,
	}
}

// newJail is the jail object of a jailed validator, nil for any other.
func newJail(v repository.ValidatorSummary) *Jail {
	if !v.Jailed {
		return nil
	}
	j := &Jail{Height: v.JailHeight, Time: utc(v.JailTime)}
	switch {
	case v.JailReason == nil:
	case *v.JailReason == "missing_signature":
		r := "downtime"
		j.Reason = &r
	case *v.JailReason == "double_sign":
		r := "double_sign"
		j.Reason = &r
	}
	return j
}

// offline is whether missedInARow reaches repository.OfflineMissedInARow,
// nil when it is unknown.
func offline(missedInARow *int64) *bool {
	if missedInARow == nil {
		return nil
	}
	off := *missedInARow >= repository.OfflineMissedInARow
	return &off
}

// HallOfFame is GET /api/v1/validators/hall-of-fame: the validators that
// meet the rule, by voting power ascending, in one page, and the rule.
type HallOfFame struct {
	List[Validator]
	Rules HallOfFameRules `json:"rules"`
}

// HallOfFameRules is the Hall of Fame rule, for clients to word it: a vote
// on each of the last Proposals proposals whose voting ended, at most
// MaxMissedBlocks missed of the last SignedBlocksWindow blocks (null until
// known) and, when Upgrade is not null, back at most MaxSecondsBack after
// that upgrade's halt.
type HallOfFameRules struct {
	Proposals          int                `json:"proposals"`
	MaxMissedBlocks    int                `json:"max_missed_blocks"`
	SignedBlocksWindow *int64             `json:"signed_blocks_window"`
	MaxSecondsBack     int                `json:"max_seconds_back"`
	Upgrade            *HallOfFameUpgrade `json:"upgrade"`
}

// HallOfFameUpgrade is the upgrade the Hall of Fame counts.
type HallOfFameUpgrade struct {
	Height int64  `json:"height"`
	Name   string `json:"name"`
}

// NewHallOfFame maps the Hall of Fame and its rule; logos decides the
// members' logos.
func NewHallOfFame(h *repository.HallOfFame, logos logourl.Sanitizer) HallOfFame {
	out := HallOfFame{
		List: List[Validator]{Items: make([]Validator, 0, len(h.Members))},
		Rules: HallOfFameRules{
			Proposals:          repository.HallOfFameProposals,
			MaxMissedBlocks:    repository.HallOfFameMaxMissedBlocks,
			SignedBlocksWindow: h.SignedBlocksWindow,
			MaxSecondsBack:     repository.HallOfFameMaxSecondsBack,
		},
	}
	if h.Upgrade != nil {
		out.Rules.Upgrade = &HallOfFameUpgrade{Height: h.Upgrade.Height, Name: h.Upgrade.Name}
	}
	for _, v := range h.Members {
		out.Items = append(out.Items, NewValidator(v, logos))
	}
	return out
}

// uptime is 1 − missed / window in percent with five decimals, half up;
// nil while the window is unknown.
func uptime(missedBlocks, window *int64) *string {
	if missedBlocks == nil || window == nil || *window <= 0 {
		return nil
	}
	missed := min(max(*missedBlocks, 0), *window)
	// (window - missed) * 10^7 / window, half up.
	scaled := ((*window-missed)*20_000_000 + *window) / (2 * *window)
	s := strconv.FormatInt(scaled, 10)
	for len(s) < 6 {
		s = "0" + s
	}
	u := s[:len(s)-5] + "." + s[len(s)-5:]
	return &u
}

// ValidatorDetail is GET /api/v1/validators/{operator}: the list item, every
// other column, the last proposed blocks, the last events and the owner
// account's last governance votes.
type ValidatorDetail struct {
	Validator
	AccountAddress          string           `json:"account_address"`
	ConsensusAddress        *string          `json:"consensus_address"`
	ConsensusPubkey         *string          `json:"consensus_pubkey"`
	Identity                *string          `json:"identity"`
	Website                 *string          `json:"website"`
	SecurityContact         *string          `json:"security_contact"`
	Details                 *string          `json:"details"`
	Tombstoned              bool             `json:"tombstoned"`
	JailedUntil             *time.Time       `json:"jailed_until"`
	DelegatorShares         string           `json:"delegator_shares"`
	CommissionMaxRate       string           `json:"commission_max_rate"`
	CommissionMaxChangeRate string           `json:"commission_max_change_rate"`
	CommissionUpdateTime    *time.Time       `json:"commission_update_time"`
	MinSelfDelegation       *string          `json:"min_self_delegation"`
	SelfDelegation          *string          `json:"self_delegation"`
	DelegatorCount          *int64           `json:"delegator_count"`
	MissedBlocks            *int64           `json:"missed_blocks"`
	SignedBlocksWindow      *int64           `json:"signed_blocks_window"`
	FirstSeenHeight         *int64           `json:"first_seen_height"`
	FirstSeenTime           *time.Time       `json:"first_seen_time"`
	UpdatedAt               time.Time        `json:"updated_at"`
	RecentBlocks            []BlockSummary   `json:"recent_blocks"`
	Events                  []ValidatorEvent `json:"events"`
	Votes                   []ValidatorVote  `json:"votes"`
}

// ValidatorEvent is an event of the validator page. TxIndex is -1 and
// TxHash null for a block-level event (a slash) and for the transitions the
// state sync found (jailed, tombstoned, bonded, unbonded).
type ValidatorEvent struct {
	Height  int64           `json:"height"`
	TxIndex int64           `json:"tx_index"`
	TxHash  *string         `json:"tx_hash"`
	Kind    string          `json:"kind"`
	Details json.RawMessage `json:"details"`
	Time    time.Time       `json:"time"`
}

// ValidatorVote is a governance vote of the validator's owner account.
// Option is null for a weighted vote, whose split is in Options.
type ValidatorVote struct {
	ProposalID int64           `json:"proposal_id"`
	Title      *string         `json:"title"`
	Option     *string         `json:"option"`
	Options    json.RawMessage `json:"options"`
	Height     int64           `json:"height"`
	Time       time.Time       `json:"time"`
}

// NewValidatorDetail maps a validator row with its blocks, events and votes;
// logos decides its logo.
func NewValidatorDetail(v *repository.ValidatorDetail, blocks []repository.BlockSummary,
	events []repository.ValidatorEvent, votes []repository.ValidatorVote, logos logourl.Sanitizer) ValidatorDetail {
	out := ValidatorDetail{
		Validator:      NewValidator(v.ValidatorSummary, logos),
		AccountAddress: v.AccountAddress, ConsensusAddress: v.ConsensusAddress, ConsensusPubkey: v.ConsensusPubkey,
		Identity: v.Identity, Website: v.Website, SecurityContact: v.SecurityContact, Details: v.Details,
		Tombstoned: v.Tombstoned, JailedUntil: utc(v.JailedUntil), DelegatorShares: v.DelegatorShares,
		CommissionMaxRate: v.CommissionMaxRate, CommissionMaxChangeRate: v.CommissionMaxChangeRate,
		CommissionUpdateTime: utc(v.CommissionUpdateTime), MinSelfDelegation: v.MinSelfDelegation,
		SelfDelegation: v.SelfDelegation, DelegatorCount: v.DelegatorCount, MissedBlocks: v.MissedBlocks,
		SignedBlocksWindow: v.SignedBlocksWindow, FirstSeenHeight: v.FirstSeenHeight,
		FirstSeenTime: utc(v.FirstSeenTime), UpdatedAt: v.UpdatedAt.UTC(),
		RecentBlocks: make([]BlockSummary, 0, len(blocks)),
		Events:       make([]ValidatorEvent, 0, len(events)),
		Votes:        make([]ValidatorVote, 0, len(votes)),
	}
	for _, b := range blocks {
		out.RecentBlocks = append(out.RecentBlocks, NewBlockSummary(b))
	}
	for _, e := range events {
		out.Events = append(out.Events, ValidatorEvent{
			Height: e.Height, TxIndex: e.TxIndex, TxHash: e.TxHash, Kind: e.Kind,
			Details: jsonOrNull(e.Details), Time: e.Time.UTC(),
		})
	}
	for _, vote := range votes {
		out.Votes = append(out.Votes, ValidatorVote{
			ProposalID: vote.ProposalID, Title: vote.Title, Option: vote.Option,
			Options: jsonOr(vote.Options, "[]"), Height: vote.Height, Time: vote.Time.UTC(),
		})
	}
	return out
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// Search result types.
const (
	ResultBlock       = "block"
	ResultTransaction = "transaction"
	ResultAccount     = "account"
	ResultValidator   = "validator"
	// ResultDao is a DAO (chain v8.3.0); its id is the DAO's number.
	ResultDao = "dao"
)

// SearchResponse is GET /api/v1/search.
type SearchResponse struct {
	Results []SearchResult `json:"results"`
}

// SearchResult is one match. ID is what the UI routes with (a height, a
// hash, an address); Indexed is set for accounts only.
type SearchResult struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Label   string `json:"label"`
	Indexed *bool  `json:"indexed,omitempty"`
}

// NewBlockSummary maps a block list row.
func NewBlockSummary(b repository.BlockSummary) BlockSummary {
	out := BlockSummary{
		Height: b.Height, Time: b.Time.UTC(), Hash: b.Hash, TxCount: b.TxCount, TxFailedCount: b.TxFailedCount,
		ProposerConsAddress: b.ProposerConsAddress, BlockTimeMs: b.BlockTimeMs, SizeBytes: b.SizeBytes,
	}
	if b.Proposer != nil {
		out.Proposer = &Proposer{OperatorAddress: b.Proposer.OperatorAddress, Moniker: b.Proposer.Moniker}
	}
	return out
}

// NewBlock maps a block with its transactions, its own transfers and the
// first page of its events (eventsNext continues them, nil when complete).
func NewBlock(b *repository.Block, transfers []repository.Transfer, events []repository.BlockEvent, eventsNext *string) Block {
	out := Block{
		BlockSummary: NewBlockSummary(b.BlockSummary),
		Minted:       b.Minted, Inflation: b.Inflation, FeesDistributed: jsonOrNull(b.FeesDistributed),
		SignaturesCount: b.SignaturesCount, SignaturesPowerPct: b.SignaturesPowerPct,
		Transactions:     make([]BlockTx, 0, len(b.Transactions)),
		Transfers:        NewTransfers(transfers),
		TransfersCount:   b.TransfersCount,
		Events:           make([]BlockEvent, 0, len(events)),
		EventsNextCursor: eventsNext,
	}
	if u := b.Upgrade; u != nil {
		out.Upgrade = &BlockUpgrade{Kind: u.Kind, Name: u.Name, ProposalID: u.ProposalID, Reason: u.Reason,
			ScheduledBy: u.ScheduledBy, ScheduledTxHash: u.ScheduledTxHash}
	}
	for _, e := range events {
		out.Events = append(out.Events, NewBlockEvent(e))
	}
	for _, t := range b.Transactions {
		out.Transactions = append(out.Transactions, BlockTx{
			Height: b.Height, TxIndex: t.TxIndex, Hash: t.Hash, Success: t.Success,
			MsgTypes: nonNil(t.MsgTypes), Fee: jsonOr(t.Fee, "[]"), Signer: t.Signer,
			GasWanted: t.GasWanted, GasUsed: t.GasUsed, FirstMessage: newFirstMessage(t.FirstMessage),
		})
	}
	return out
}

// NewTxSummary maps a transaction list row.
func NewTxSummary(t repository.TxSummary) TxSummary {
	return TxSummary{
		Height: t.Height, TxIndex: t.TxIndex, Hash: t.Hash, Time: t.Time.UTC(), Success: t.Success,
		MsgCount: t.MsgCount, MsgTypes: nonNil(t.MsgTypes), Fee: jsonOr(t.Fee, "[]"), Signer: t.Signer,
		FirstMessage: newFirstMessage(t.FirstMessage),
	}
}

// NewBlockTransfer maps a transfers row of a block.
func NewBlockTransfer(x repository.BlockTransfer) BlockTransfer {
	return BlockTransfer{TxIndex: x.TxIndex, TxHash: x.TxHash, Transfer: NewTransfers([]repository.Transfer{x.Transfer})[0]}
}

// EncodeTransferCursor is the cursor after a block's transfers row. The
// transaction index is shifted by one: a block-level row's is -1 and
// cursor keys are non-negative.
func EncodeTransferCursor(k repository.TransferKey) string {
	return EncodeCursor(k.TxIndex+1, k.Seq)
}

// DecodeTransferCursor reverses EncodeTransferCursor.
func DecodeTransferCursor(cursor string) (*repository.TransferKey, error) {
	keys, err := DecodeCursor(cursor, 2)
	if err != nil {
		return nil, err
	}
	return &repository.TransferKey{TxIndex: keys[0] - 1, Seq: keys[1]}, nil
}

func newFirstMessage(m *repository.FirstMessage) *FirstMessage {
	if m == nil {
		return nil
	}
	return &FirstMessage{TypeURL: m.TypeURL, Module: m.Module, Body: jsonOrNull(m.Body)}
}

// NewTx maps a transaction with its messages, transfers, order book
// outcome and cross-chain transfers; logos decides the counterparties'
// logos.
func NewTx(t *repository.Tx, transfers []repository.Transfer, dex *repository.TxDex, ibc []repository.IBCTransfer,
	logos logourl.Sanitizer) Tx {
	out := Tx{
		TxSummary: NewTxSummary(t.TxSummary),
		Code:      t.Code, Codespace: t.Codespace, ErrorLog: t.ErrorLog, GasWanted: t.GasWanted, GasUsed: t.GasUsed,
		FeePayer: t.FeePayer, Signers: nonNil(t.Signers), Memo: t.Memo,
		Messages:     make([]Message, 0, len(t.Messages)),
		Transfers:    NewTransfers(transfers),
		Dex:          NewTxDex(dex),
		IBCTransfers: NewTxIBCTransfers(ibc, logos),
	}
	if len(t.Messages) > 0 && t.Messages[0].MsgIndex == 0 && out.FirstMessage == nil {
		m := t.Messages[0]
		out.FirstMessage = newFirstMessage(&repository.FirstMessage{TypeURL: m.TypeURL, Module: m.Module, Body: m.Body})
	}
	for _, m := range t.Messages {
		out.Messages = append(out.Messages, Message{
			MsgIndex: m.MsgIndex, TypeURL: m.TypeURL, Sender: m.Sender, Module: m.Module,
			Body: jsonOrNull(m.Body), Events: jsonOr(m.Events, "[]"),
		})
	}
	return out
}

// NewTransfers maps transfers rows; none is an empty list.
func NewTransfers(rows []repository.Transfer) []Transfer {
	out := make([]Transfer, 0, len(rows))
	for _, t := range rows {
		out = append(out, Transfer{
			Seq: t.Seq, MsgIndex: t.MsgIndex, Kind: t.Kind,
			Sender: t.Sender, SenderLabel: newLabel(t.SenderLabel),
			Recipient: t.Recipient, RecipientLabel: newLabel(t.RecipientLabel),
			Denom: t.Denom, Amount: t.Amount, Symbol: t.Symbol, Exponent: t.Exponent,
		})
	}
	return out
}

// NewBlockEvent maps a block_events row.
func NewBlockEvent(e repository.BlockEvent) BlockEvent {
	return BlockEvent{Seq: e.Seq, Type: e.Type, Attrs: jsonOr(e.Attrs, "{}")}
}

func newLabel(l *repository.Label) *Label {
	if l == nil {
		return nil
	}
	return &Label{Name: l.Name, Kind: l.Kind}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// jsonOr returns raw, or fallback when the column was NULL.
func jsonOr(raw json.RawMessage, fallback string) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(fallback)
	}
	return raw
}

func jsonOrNull(raw json.RawMessage) json.RawMessage {
	return jsonOr(raw, "null")
}
