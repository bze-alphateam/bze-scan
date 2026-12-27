package dto

import (
	"encoding/base64"
	"encoding/json"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bze-alphateam/bze-scan/backend/app/repository"
	"github.com/bze-alphateam/bze-scan/backend/internal/logourl"
)

// TokenSummary is one row of the tokens list. The holders count and the
// price fields are null until the holders and prices jobs fill them; the
// 24-hour change is the native denom's only (from the BZE/USDC pool).
// PriceSource tells where the price comes from: dex (the DEX price chain)
// or coingecko (by chain-registry id), null while unpriced. The
// origin chain is an IBC denom's, null for the others and until the IBC
// channel is known. CreatedTime is the denom's first sight (its `created`
// token event), null when the explorer did not index one. IBCHops is an
// IBC denom's number of hops (port/channel pairs of its path), null for
// other denoms and until traced; ViaChain is a multi-hop denom's first hop
// chain (the counterparty of the BZE channel), null for one hop. LPPair is
// an LP denom's pool assets, null for other denoms and when unknown.
// IBCChannel is BZE's channel of an IBC denom's first hop, null for other
// denoms and until the channel is known. Stranded is an IBC denom that can
// no longer travel back: its channel is closed, its light client expired or
// frozen, or its origin or first-hop chain was shut down (killed in the
// chain registry).
type TokenSummary struct {
	Denom             string       `json:"denom"`
	Symbol            *string      `json:"symbol"`
	Name              *string      `json:"name"`
	Kind              string       `json:"kind"`
	Exponent          int          `json:"exponent"`
	Supply            *string      `json:"supply"`
	HoldersCount      *int64       `json:"holders_count"`
	PriceUSD          *string      `json:"price_usd"`
	PriceChange24hPct *string      `json:"price_change_24h_pct"`
	PriceSource       *string      `json:"price_source"`
	Halted            bool         `json:"halted"`
	LogoURL           *string      `json:"logo_url"`
	OriginChain       *OriginChain `json:"origin_chain"`
	IBCHops           *int         `json:"ibc_hops"`
	ViaChain          *OriginChain `json:"via_chain"`
	LPPair            *LPPair      `json:"lp_pair"`
	CreatedTime       *time.Time   `json:"created_time"`
	IBCChannel        *TokenIBC    `json:"ibc_channel"`
	Stranded          bool         `json:"stranded"`
}

// TokenIBC is BZE's channel of an IBC denom's first hop. State is the
// channel's (open, closed…), ClientStatus its light client's (active,
// expired, frozen); each null until known.
type TokenIBC struct {
	ChannelID    string  `json:"channel_id"`
	State        *string `json:"state"`
	ClientStatus *string `json:"client_status"`
}

// LPPair is the two pool assets of an LP denom.
type LPPair struct {
	Base  string `json:"base"`
	Quote string `json:"quote"`
}

// OriginChain is where an IBC denom comes from. Name, LogoURL and Status
// (live, upcoming, killed) are the chain registry's, null for a chain the
// registry does not know (shown by its chain id).
type OriginChain struct {
	ChainID string  `json:"chain_id"`
	Name    *string `json:"name"`
	LogoURL *string `json:"logo_url"`
	Status  *string `json:"status"`
}

// TokenHolder is one holder of a denom in the last snapshot. SharePct is
// the balance over the supply in percent (five decimals), null when the
// supply is unknown or zero.
type TokenHolder struct {
	Rank     int64   `json:"rank"`
	Address  string  `json:"address"`
	Label    *Label  `json:"label"`
	Balance  string  `json:"balance"`
	SharePct *string `json:"share_pct"`
}

// Token is the token page: the denom with its origin, first sight, admin,
// markets and raw bank metadata, its newest events and the cursor to the
// rest of them.
type Token struct {
	TokenSummary
	TokenSettings
	Description      *string         `json:"description"`
	OriginChainID    *string         `json:"origin_chain_id"`
	IBCBaseDenom     *string         `json:"ibc_base_denom"`
	IBCPath          *string         `json:"ibc_path"`
	Creator          *string         `json:"creator"`
	CreatorLabel     *Label          `json:"creator_label"`
	Admin            *string         `json:"admin"`
	AdminLabel       *Label          `json:"admin_label"`
	CreatedHeight    *int64          `json:"created_height"`
	CreatedTxHash    *string         `json:"created_tx_hash"`
	Website          *string         `json:"website"`
	Markets          []string        `json:"markets"`
	PriceUpdatedAt   *time.Time      `json:"price_updated_at"`
	Metadata         json.RawMessage `json:"metadata"`
	UpdatedAt        time.Time       `json:"updated_at"`
	Events           []TokenEvent    `json:"events"`
	EventsNextCursor *string         `json:"events_next_cursor"`
	// Transfers24h is what moved in the 24 hours before the latest indexed
	// block.
	Transfers24h TransferVolume `json:"transfers_24h"`
	Pool         *PoolPrice     `json:"pool"` // LP denoms only, see pool_price.go
	// RateLimits are the denom's IBC rate limits (chain v8.3.0), empty when
	// it has none; see ratelimits.go.
	RateLimits []RateLimit `json:"rate_limits"`
}

// TransferVolume counts the transfers of a denom in a window; Amount is
// their sum in base units.
type TransferVolume struct {
	Count  int64  `json:"count"`
	Amount string `json:"amount"`
}

// TokenEvent is one event in a denom's history. TxHash is null for a
// block-level event (a halt enacted by governance).
type TokenEvent struct {
	Height     int64           `json:"height"`
	TxIndex    int64           `json:"tx_index"`
	Seq        int64           `json:"seq"`
	TxHash     *string         `json:"tx_hash"`
	Kind       string          `json:"kind"`
	Actor      *string         `json:"actor"`
	ActorLabel *Label          `json:"actor_label"`
	Amount     *string         `json:"amount"`
	Details    json.RawMessage `json:"details"`
	Time       time.Time       `json:"time"`
}

// TokenTransfer is one move of a denom, with where it happened.
type TokenTransfer struct {
	Height  int64     `json:"height"`
	TxIndex int64     `json:"tx_index"`
	TxHash  *string   `json:"tx_hash"`
	Time    time.Time `json:"time"`
	// MsgType is the type_url of the transfer's message, null for the fee
	// and block-level rows.
	MsgType *string `json:"msg_type"`
	Transfer
}

// NewTokenSummary maps a tokens list row; logos decides its logo and its
// chains' logos.
func NewTokenSummary(t repository.TokenSummary, logos logourl.Sanitizer) TokenSummary {
	out := TokenSummary{
		Denom: t.Denom, Symbol: t.Symbol, Name: t.Name, Kind: t.Kind, Exponent: t.Exponent, Supply: t.Supply,
		HoldersCount: t.HoldersCount, PriceUSD: t.PriceUSD, PriceChange24hPct: t.PriceChange24hPct,
		PriceSource: t.PriceSource, Halted: t.Halted, LogoURL: logo(logos, t.LogoURL), CreatedTime: utc(t.CreatedTime),
	}
	if t.OriginChainID != nil {
		out.OriginChain = &OriginChain{ChainID: *t.OriginChainID, Name: t.OriginChainName, LogoURL: logo(logos, t.OriginChainLogo),
			Status: t.OriginChainStatus}
	}
	if t.Kind == "ibc" && t.IBCPath != nil {
		out.IBCHops = ibcHops(*t.IBCPath)
	}
	if t.ViaChainID != nil {
		out.ViaChain = &OriginChain{ChainID: *t.ViaChainID, Name: t.ViaChainName, LogoURL: logo(logos, t.ViaChainLogo),
			Status: t.ViaChainStatus}
	}
	if t.ChannelID != nil {
		out.IBCChannel = &TokenIBC{ChannelID: *t.ChannelID, State: t.ChannelState, ClientStatus: t.ClientStatus}
	}
	out.Stranded = t.Kind == "ibc" && (is(t.ChannelState, "closed") || is(t.ClientStatus, "expired", "frozen") ||
		is(t.OriginChainStatus, killed) || is(t.ViaChainStatus, killed))
	if t.Kind == "lp" && t.LPBase != nil && t.LPQuote != nil {
		out.LPPair = &LPPair{Base: *t.LPBase, Quote: *t.LPQuote}
	}
	return out
}

// killed is the chain registry's status of a chain whose network was shut
// down.
const killed = "killed"

// is tells whether s is set to one of values.
func is(s *string, values ...string) bool {
	return s != nil && slices.Contains(values, *s)
}

// ibcHops counts the port/channel pairs of an IBC path; nil for a path that
// is not pairs.
func ibcHops(path string) *int {
	parts := strings.Split(path, "/")
	if path == "" || len(parts)%2 != 0 {
		return nil
	}
	n := len(parts) / 2
	return &n
}

// NewTokenHolder maps a holders row of a denom whose supply is supply.
func NewTokenHolder(h repository.TokenHolder, supply *string) TokenHolder {
	out := TokenHolder{Rank: h.Rank, Address: h.Address, Label: newLabel(h.Label), Balance: h.Balance}
	if supply == nil {
		return out
	}
	whole, ok := new(big.Int).SetString(*supply, 10)
	part, okPart := new(big.Int).SetString(h.Balance, 10)
	if ok && okPart && whole.Sign() > 0 && part.Sign() >= 0 {
		share := pct(part, whole)
		out.SharePct = &share
	}
	return out
}

// holderCursor is the JSON of a holders list cursor.
type holderCursor struct {
	Balance string `json:"b"`
	Address string `json:"a"`
	Rank    int64  `json:"r"`
}

// EncodeHolderCursor is the cursor after a holders row: base64 (URL
// alphabet, no padding) of its balance, address and rank.
func EncodeHolderCursor(h repository.TokenHolder) string {
	raw, _ := json.Marshal(holderCursor{Balance: h.Balance, Address: h.Address, Rank: h.Rank}) // strings and an int always marshal
	return base64.RawURLEncoding.EncodeToString(raw)
}

// DecodeHolderCursor reverses EncodeHolderCursor.
func DecodeHolderCursor(cursor string) (*repository.HolderKey, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || !utf8.Valid(raw) {
		return nil, ErrInvalidCursor
	}
	var c holderCursor
	if err := json.Unmarshal(raw, &c); err != nil || c.Address == "" || c.Rank < 1 {
		return nil, ErrInvalidCursor
	}
	if b, ok := new(big.Int).SetString(c.Balance, 10); !ok || b.Sign() < 0 {
		return nil, ErrInvalidCursor
	}
	return &repository.HolderKey{Balance: c.Balance, Address: c.Address, Rank: c.Rank}, nil
}

// NewToken maps the token page: the denom, the first page of its events
// (eventsNext continues them, nil when complete) and its 24-hour volume;
// logos decides the logos.
func NewToken(t *repository.Token, events []repository.TokenEvent, eventsNext *string,
	volume repository.TransferVolume, logos logourl.Sanitizer) Token {
	out := Token{
		TokenSummary: NewTokenSummary(t.TokenSummary, logos),
		Description:  t.Description, OriginChainID: t.OriginChainID, IBCBaseDenom: t.IBCBaseDenom, IBCPath: t.IBCPath,
		Creator: t.Creator, CreatorLabel: newLabel(t.CreatorLabel), Admin: t.Admin, AdminLabel: newLabel(t.AdminLabel),
		CreatedHeight: t.CreatedHeight, CreatedTxHash: t.CreatedTxHash,
		Website: t.Website, Markets: nonNil(t.Markets), PriceUpdatedAt: utc(t.PriceUpdatedAt),
		Metadata: jsonOrNull(t.Metadata), UpdatedAt: t.UpdatedAt.UTC(),
		Events: make([]TokenEvent, 0, len(events)), EventsNextCursor: eventsNext,
		Transfers24h: TransferVolume{Count: volume.Count, Amount: volume.Amount}, RateLimits: []RateLimit{},
	}
	for _, e := range events {
		out.Events = append(out.Events, NewTokenEvent(e))
	}
	return out
}

// NewTokenEvent maps a token_events row.
func NewTokenEvent(e repository.TokenEvent) TokenEvent {
	return TokenEvent{
		Height: e.Height, TxIndex: e.TxIndex, Seq: e.Seq, TxHash: e.TxHash, Kind: e.Kind,
		Actor: e.Actor, ActorLabel: newLabel(e.ActorLabel), Amount: e.Amount,
		Details: jsonOrNull(e.Details), Time: e.Time.UTC(),
	}
}

// NewTokenTransfer maps a transfers row of one denom.
func NewTokenTransfer(x repository.DenomTransfer) TokenTransfer {
	return TokenTransfer{
		Height: x.Height, TxIndex: x.TxIndex, TxHash: x.TxHash, Time: x.Time.UTC(), MsgType: x.MsgType,
		Transfer: NewTransfers([]repository.Transfer{x.Transfer})[0],
	}
}

// EncodeEventCursor is the cursor after a row keyed by (height, tx_index,
// seq). tx_index is shifted by one: a block-level row's is -1 and cursor
// keys are non-negative.
func EncodeEventCursor(k repository.EventKey) string {
	return EncodeCursor(k.Height, k.TxIndex+1, k.Seq)
}

// DecodeEventCursor reverses EncodeEventCursor.
func DecodeEventCursor(cursor string) (*repository.EventKey, error) {
	keys, err := DecodeCursor(cursor, 3)
	if err != nil {
		return nil, err
	}
	return &repository.EventKey{Height: keys[0], TxIndex: keys[1] - 1, Seq: keys[2]}, nil
}

// tokenCursor is the JSON of a tokens list cursor.
type tokenCursor struct {
	Rank  int    `json:"r"`
	Sort  string `json:"s"`
	Denom string `json:"d"`
}

// EncodeTokenCursor is the cursor after a tokens list row: base64 (URL
// alphabet, no padding) of its keyset position, which holds text.
func EncodeTokenCursor(k repository.TokenKey) string {
	raw, _ := json.Marshal(tokenCursor{Rank: k.KindRank, Sort: k.SortKey, Denom: k.Denom}) // strings and an int always marshal
	return base64.RawURLEncoding.EncodeToString(raw)
}

// DecodeTokenCursor reverses EncodeTokenCursor.
func DecodeTokenCursor(cursor string) (*repository.TokenKey, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || !utf8.Valid(raw) {
		return nil, ErrInvalidCursor
	}
	var c tokenCursor
	if err := json.Unmarshal(raw, &c); err != nil || c.Denom == "" || c.Rank < 0 {
		return nil, ErrInvalidCursor
	}
	return &repository.TokenKey{KindRank: c.Rank, SortKey: c.Sort, Denom: c.Denom}, nil
}

// TokenKeyOf is the keyset position of a tokens list row.
func TokenKeyOf(t repository.TokenSummary) repository.TokenKey {
	return repository.TokenKey{KindRank: t.KindRank, SortKey: t.SortKey, Denom: t.Denom}
}
