package controller

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	"github.com/labstack/echo/v5"

	"github.com/bze-alphateam/bze-scan/backend/app/dto"
	"github.com/bze-alphateam/bze-scan/backend/app/repository"
	"github.com/bze-alphateam/bze-scan/backend/internal/chain"
	"github.com/bze-alphateam/bze-scan/backend/internal/classify"
	"github.com/bze-alphateam/bze-scan/backend/internal/labels"
	"github.com/bze-alphateam/bze-scan/backend/internal/logourl"
)

// Page sizes of the list routes.
const (
	DefaultLimit = 25
	MaxLimit     = 100
)

// Cache-Control values. Lists, search and errors change with every block.
// What the chain stored at a height never changes (finality is instant), but
// a block or a transaction as served also joins what syncs later: denom
// symbols, labels, the counterparty chain, a block time. Those are cached for
// the state sync's minute, never for good.
const (
	CacheNoStore   = "no-store"
	CacheIndexed   = "public, max-age=60"
	CacheImmutable = "public, max-age=31536000, immutable"
)

// Bech32 prefixes of the chain.
const (
	accountPrefix   = "bze"
	validatorPrefix = "bzevaloper"
)

// ExplorerReader is the read side of the explorer tables the controller
// needs. Implemented by repository.Explorer; missing rows are
// repository.ErrNotFound.
type ExplorerReader interface {
	Blocks(ctx context.Context, before *int64, limit int) ([]repository.BlockSummary, error)
	Block(ctx context.Context, height int64) (*repository.Block, error)
	Txs(ctx context.Context, before *repository.TxKey, success *bool, typeURL string, limit int) ([]repository.TxSummary, error)
	Tx(ctx context.Context, hash string) (*repository.Tx, error)
	// Transfers returns the transfers of the transaction at (height,
	// txIndex), or of the block itself for repository.BlockTxIndex.
	Transfers(ctx context.Context, height, txIndex int64) ([]repository.Transfer, error)
	// BlockTransfers returns up to limit transfers of the block at height,
	// the block's own first, then by transaction index and seq, after the
	// key after (from the first when nil).
	BlockTransfers(ctx context.Context, height int64, after *repository.TransferKey, limit int) ([]repository.BlockTransfer, error)
	// BlockEvents returns up to limit stored events of the block at height
	// after seq after (from the first when negative).
	BlockEvents(ctx context.Context, height, after int64, limit int) ([]repository.BlockEvent, error)
	// ChainEvents returns up to limit stored block events of every block,
	// newest first, of type typ when it is not empty, after before when it
	// is not nil.
	ChainEvents(ctx context.Context, typ string, before *repository.ChainEventKey, limit int) ([]repository.ChainEvent, error)
	// TxDex returns the order book outcome of the transaction with hash at
	// (height, txIndex).
	TxDex(ctx context.Context, height, txIndex int64, hash string) (*repository.TxDex, error)
	// Order returns an order by its 24-digit id; OrderFills its number of
	// fills and the newest limit of them.
	Order(ctx context.Context, id string) (*repository.Order, error)
	OrderFills(ctx context.Context, id string, limit int) (int64, []repository.OrderFill, error)
	// TxIBCTransfers returns the cross-chain transfers the transaction
	// with hash created or settled.
	TxIBCTransfers(ctx context.Context, hash string) ([]repository.IBCTransfer, error)
	// IBCChannels returns every IBC channel with its counterparty chain.
	IBCChannels(ctx context.Context) ([]repository.IBCChannel, error)
	// ModuleAccounts returns the module account labels, by name.
	ModuleAccounts(ctx context.Context) ([]repository.ModuleAccount, error)
	// TxPosition returns the height and the index in the block of a
	// transaction.
	TxPosition(ctx context.Context, hash string) (height, index int64, err error)
	BlockExists(ctx context.Context, height int64) (bool, error)
	TxExists(ctx context.Context, hash string) (bool, error)
	AccountIndexed(ctx context.Context, address string) (bool, error)
	ValidatorMoniker(ctx context.Context, operator string) (string, error)
	// Validators lists the validators of status (all when nil) in rank
	// order, after the list position after.
	Validators(ctx context.Context, status *string, after int64, limit int) ([]repository.ValidatorSummary, error)
	Validator(ctx context.Context, operator string) (*repository.ValidatorDetail, error)
	// HallOfFame returns the validators that meet the Hall of Fame rule,
	// by voting power ascending.
	HallOfFame(ctx context.Context) (*repository.HallOfFame, error)
	// ValidatorBlocks lists the blocks proposed by consensus address cons,
	// below before when it is set.
	ValidatorBlocks(ctx context.Context, cons string, before *int64, limit int) ([]repository.BlockSummary, error)
	ValidatorEvents(ctx context.Context, operator string, limit int) ([]repository.ValidatorEvent, error)
	VotesOf(ctx context.Context, account string, limit int) ([]repository.ValidatorVote, error)
	// SearchLabels returns the labels whose name contains q, any case.
	SearchLabels(ctx context.Context, q string, limit int) ([]repository.Label, error)
	// DaoByAddress returns the DAO whose treasury account is address; not
	// found is repository.ErrNotFound.
	DaoByAddress(ctx context.Context, address string) (*repository.Dao, error)
	// SearchValidators returns the validators whose moniker contains q, any
	// case.
	SearchValidators(ctx context.Context, q string, limit int) ([]repository.ValidatorMatch, error)
}

// Search by name: matches of each kind returned, and the shortest text
// searched.
const (
	SearchNameMatches = 5
	SearchNameMinLen  = 2
)

// BlockEventsInline is how many events the block route carries; the
// events route pages through the rest.
const BlockEventsInline = MaxLimit

// Sizes of the lists of the validator page.
const (
	ValidatorRecentBlocks = 10
	ValidatorRecentEvents = 20
	ValidatorRecentVotes  = 20
)

// ExplorerController serves the block, transaction and search routes under
// /api/v1.
type ExplorerController struct {
	repo  ExplorerReader
	stats StatsReader
	// Logos decides which logo URLs are served; nil serves none.
	Logos logourl.Sanitizer
}

// NewExplorerController returns a controller reading from repo; stats
// reads the validators list's header, and nil answers it as null.
func NewExplorerController(repo ExplorerReader, stats StatsReader) *ExplorerController {
	return &ExplorerController{repo: repo, stats: stats}
}

// Blocks serves GET /api/v1/blocks?cursor|before&limit: blocks by height
// descending, below the cursor's height or below before (exclusive), which
// numbered pages pinned to a top height use.
func (h *ExplorerController) Blocks(c *echo.Context) error {
	limit, err := parseLimit(c)
	if err != nil {
		return err
	}
	var before *int64
	if keys, err := parseCursor(c, 1); err != nil {
		return err
	} else if keys != nil {
		before = &keys[0]
	}
	if s := c.QueryParam("before"); s != "" {
		if before != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "use either before or cursor")
		}
		b, err := strconv.ParseInt(s, 10, 64)
		if err != nil || !isDigits(s) || b < 1 {
			return echo.NewHTTPError(http.StatusBadRequest, "before must be a block height")
		}
		before = &b
	}

	rows, err := h.repo.Blocks(c.Request().Context(), before, limit+1)
	if err != nil {
		return err
	}
	resp := dto.List[dto.BlockSummary]{Items: make([]dto.BlockSummary, 0, min(len(rows), limit))}
	for i, b := range rows {
		if i == limit {
			next := dto.EncodeCursor(rows[i-1].Height)
			resp.NextCursor = &next
			break
		}
		resp.Items = append(resp.Items, dto.NewBlockSummary(b))
	}
	c.Response().Header().Set(echo.HeaderCacheControl, CacheNoStore)
	return c.JSON(http.StatusOK, resp)
}

// Block serves GET /api/v1/blocks/{height}: every column of the block, its
// transactions, its own transfers and its first BlockEventsInline events.
func (h *ExplorerController) Block(c *echo.Context) error {
	height, err := parseHeight(c.Param("height"))
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	b, err := h.repo.Block(ctx, height)
	if errors.Is(err, repository.ErrNotFound) {
		return echo.NewHTTPError(http.StatusNotFound, fmt.Sprintf("block %d is not indexed", height))
	}
	if err != nil {
		return err
	}
	transfers, err := h.repo.Transfers(ctx, height, repository.BlockTxIndex)
	if err != nil {
		return err
	}
	events, err := h.repo.BlockEvents(ctx, height, -1, BlockEventsInline+1)
	if err != nil {
		return err
	}
	var eventsNext *string
	if len(events) > BlockEventsInline {
		events = events[:BlockEventsInline]
		next := dto.EncodeCursor(events[len(events)-1].Seq)
		eventsNext = &next
	}
	// The proposer's name is null until the state sync knows the validator.
	cache := CacheIndexed
	if b.ProposerConsAddress != nil && b.Proposer == nil {
		cache = CacheNoStore
	}
	c.Response().Header().Set(echo.HeaderCacheControl, cache)
	return c.JSON(http.StatusOK, dto.NewBlock(b, transfers, events, eventsNext))
}

// BlockEvents serves GET /api/v1/blocks/{height}/events?cursor&limit: the
// block's stored events in order. An indexed block's events never change.
func (h *ExplorerController) BlockEvents(c *echo.Context) error {
	height, err := parseHeight(c.Param("height"))
	if err != nil {
		return err
	}
	limit, err := parseLimit(c)
	if err != nil {
		return err
	}
	after := int64(-1)
	if keys, err := parseCursor(c, 1); err != nil {
		return err
	} else if keys != nil {
		after = keys[0]
	}
	ctx := c.Request().Context()
	ok, err := h.repo.BlockExists(ctx, height)
	if err != nil {
		return err
	}
	if !ok {
		return echo.NewHTTPError(http.StatusNotFound, fmt.Sprintf("block %d is not indexed", height))
	}

	rows, err := h.repo.BlockEvents(ctx, height, after, limit+1)
	if err != nil {
		return err
	}
	resp := dto.List[dto.BlockEvent]{Items: make([]dto.BlockEvent, 0, min(len(rows), limit))}
	for i, e := range rows {
		if i == limit {
			next := dto.EncodeCursor(rows[i-1].Seq)
			resp.NextCursor = &next
			break
		}
		resp.Items = append(resp.Items, dto.NewBlockEvent(e))
	}
	c.Response().Header().Set(echo.HeaderCacheControl, CacheImmutable)
	return c.JSON(http.StatusOK, resp)
}

// BlockTransfers serves GET /api/v1/blocks/{height}/transfers?cursor&limit:
// every transfer of the block, its own (tx_index -1) first, then the
// transactions' in index and seq order. Their symbols and labels sync later.
func (h *ExplorerController) BlockTransfers(c *echo.Context) error {
	height, err := parseHeight(c.Param("height"))
	if err != nil {
		return err
	}
	limit, err := parseLimit(c)
	if err != nil {
		return err
	}
	var after *repository.TransferKey
	if s := c.QueryParam("cursor"); s != "" {
		if after, err = dto.DecodeTransferCursor(s); err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "cursor is not valid")
		}
	}
	ctx := c.Request().Context()
	ok, err := h.repo.BlockExists(ctx, height)
	if err != nil {
		return err
	}
	if !ok {
		return echo.NewHTTPError(http.StatusNotFound, fmt.Sprintf("block %d is not indexed", height))
	}

	rows, err := h.repo.BlockTransfers(ctx, height, after, limit+1)
	if err != nil {
		return err
	}
	resp := dto.List[dto.BlockTransfer]{Items: make([]dto.BlockTransfer, 0, min(len(rows), limit))}
	for i, x := range rows {
		if i == limit {
			last := rows[i-1]
			next := dto.EncodeTransferCursor(repository.TransferKey{TxIndex: last.TxIndex, Seq: last.Seq})
			resp.NextCursor = &next
			break
		}
		resp.Items = append(resp.Items, dto.NewBlockTransfer(x))
	}
	c.Response().Header().Set(echo.HeaderCacheControl, CacheIndexed)
	return c.JSON(http.StatusOK, resp)
}

// ChainEvents serves GET /api/v1/block-events?type&cursor&limit: the stored
// block events of every block, newest first (height, then position,
// descending), of one classified type when type is given (burns, raffle
// results, reward distributions…).
func (h *ExplorerController) ChainEvents(c *echo.Context) error {
	typ := c.QueryParam("type")
	if _, ok := classify.LookupBlockEvent(typ); typ != "" && !ok {
		return echo.NewHTTPError(http.StatusBadRequest, fmt.Sprintf("type %q is not a stored block event type", typ))
	}
	limit, err := parseLimit(c)
	if err != nil {
		return err
	}
	var before *repository.ChainEventKey
	if keys, err := parseCursor(c, 2); err != nil {
		return err
	} else if keys != nil {
		before = &repository.ChainEventKey{Height: keys[0], Seq: keys[1]}
	}

	rows, err := h.repo.ChainEvents(c.Request().Context(), typ, before, limit+1)
	if err != nil {
		return err
	}
	resp := dto.List[dto.ChainEvent]{Items: make([]dto.ChainEvent, 0, min(len(rows), limit))}
	for i, e := range rows {
		if i == limit {
			next := dto.EncodeCursor(rows[i-1].Height, rows[i-1].Seq)
			resp.NextCursor = &next
			break
		}
		resp.Items = append(resp.Items, dto.NewChainEvent(e))
	}
	c.Response().Header().Set(echo.HeaderCacheControl, CacheNoStore)
	return c.JSON(http.StatusOK, resp)
}

// Txs serves GET /api/v1/txs?cursor&limit&status=success|failed&type:
// transactions by height and index descending; with type (a message type
// URL), only those with at least one top-level message of that type.
func (h *ExplorerController) Txs(c *echo.Context) error {
	limit, err := parseLimit(c)
	if err != nil {
		return err
	}
	var before *repository.TxKey
	if keys, err := parseCursor(c, 2); err != nil {
		return err
	} else if keys != nil {
		before = &repository.TxKey{Height: keys[0], TxIndex: keys[1]}
	}
	var success *bool
	switch s := c.QueryParam("status"); s {
	case "":
	case "success", "failed":
		ok := s == "success"
		success = &ok
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "status must be success or failed")
	}
	typeURL, err := parseMsgType(c)
	if err != nil {
		return err
	}

	rows, err := h.repo.Txs(c.Request().Context(), before, success, typeURL, limit+1)
	if err != nil {
		return err
	}
	resp := dto.List[dto.TxSummary]{Items: make([]dto.TxSummary, 0, min(len(rows), limit))}
	for i, t := range rows {
		if i == limit {
			next := dto.EncodeCursor(rows[i-1].Height, rows[i-1].TxIndex)
			resp.NextCursor = &next
			break
		}
		resp.Items = append(resp.Items, dto.NewTxSummary(t))
	}
	c.Response().Header().Set(echo.HeaderCacheControl, CacheNoStore)
	return c.JSON(http.StatusOK, resp)
}

// Tx serves GET /api/v1/txs/{hash}: every column of the transaction, its
// messages, its transfers and the order book outcome of its order
// messages. A well-formed hash that is not indexed is a 404, which the UI
// shows as pending. The answer is cached for a minute unless an order or
// cross-chain outcome is still pending.
func (h *ExplorerController) Tx(c *echo.Context) error {
	hash, ok := normaliseHash(c.Param("hash"))
	if !ok {
		return echo.NewHTTPError(http.StatusBadRequest, "hash must be 64 hexadecimal characters")
	}
	ctx := c.Request().Context()
	t, err := h.repo.Tx(ctx, hash)
	if errors.Is(err, repository.ErrNotFound) {
		return echo.NewHTTPError(http.StatusNotFound, fmt.Sprintf("transaction %s is not indexed", hash))
	}
	if err != nil {
		return err
	}
	transfers, err := h.repo.Transfers(ctx, t.Height, t.TxIndex)
	if err != nil {
		return err
	}
	dex, err := h.repo.TxDex(ctx, t.Height, t.TxIndex, t.Hash)
	if err != nil {
		return err
	}
	ibc, err := h.repo.TxIBCTransfers(ctx, t.Hash)
	if err != nil {
		return err
	}
	// The outcome of a pending order or cross-chain transfer lands later.
	cache := CacheIndexed
	if dex != nil && dex.Pending || slices.ContainsFunc(ibc, func(r repository.IBCTransfer) bool { return r.Status == "pending" }) {
		cache = CacheNoStore
	}
	c.Response().Header().Set(echo.HeaderCacheControl, cache)
	return c.JSON(http.StatusOK, dto.NewTx(t, transfers, dex, ibc, h.Logos))
}

// Validators serves GET
// /api/v1/validators?status=bonded|unbonding|unbonded|all&cursor&limit: the
// bonded validators by rank, then the others by tokens. status defaults to
// all.
func (h *ExplorerController) Validators(c *echo.Context) error {
	limit, err := parseLimit(c)
	if err != nil {
		return err
	}
	var after int64
	if keys, err := parseCursor(c, 1); err != nil {
		return err
	} else if keys != nil {
		after = keys[0]
	}
	var status *string
	switch s := c.QueryParam("status"); s {
	case "", "all":
	case "bonded", "unbonding", "unbonded":
		status = &s
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "status must be bonded, unbonding, unbonded or all")
	}

	ctx := c.Request().Context()
	rows, err := h.repo.Validators(ctx, status, after, limit+1)
	if err != nil {
		return err
	}
	resp := dto.ValidatorList{List: dto.List[dto.Validator]{Items: make([]dto.Validator, 0, min(len(rows), limit))}}
	if h.stats != nil {
		if resp.Summary, err = validatorsSummary(ctx, h.stats); err != nil {
			return err
		}
	}
	for i, v := range rows {
		if i == limit {
			next := dto.EncodeCursor(rows[i-1].Position)
			resp.NextCursor = &next
			break
		}
		resp.Items = append(resp.Items, dto.NewValidator(v))
	}
	c.Response().Header().Set(echo.HeaderCacheControl, CacheNoStore)
	return c.JSON(http.StatusOK, resp)
}

// HallOfFame serves GET /api/v1/validators/hall-of-fame: the bonded,
// unjailed validators that voted on every one of the last proposals whose
// voting ended, missed at most a few blocks of the signing window, were not
// slashed, jailed or unjailed within it nor since the last decided upgrade
// and came back in time from that upgrade's halt, by voting power
// ascending, in one page, with the rule.
func (h *ExplorerController) HallOfFame(c *echo.Context) error {
	fame, err := h.repo.HallOfFame(c.Request().Context())
	if err != nil {
		return err
	}
	c.Response().Header().Set(echo.HeaderCacheControl, CacheNoStore)
	return c.JSON(http.StatusOK, dto.NewHallOfFame(fame))
}

// Validator serves GET /api/v1/validators/{operator}: the validator, its
// last proposed blocks, its last events and its owner's last votes.
func (h *ExplorerController) Validator(c *echo.Context) error {
	ctx := c.Request().Context()
	v, err := h.validator(c)
	if err != nil {
		return err
	}
	var blocks []repository.BlockSummary
	if v.ConsensusAddress != nil {
		if blocks, err = h.repo.ValidatorBlocks(ctx, *v.ConsensusAddress, nil, ValidatorRecentBlocks); err != nil {
			return err
		}
	}
	events, err := h.repo.ValidatorEvents(ctx, v.OperatorAddress, ValidatorRecentEvents)
	if err != nil {
		return err
	}
	votes, err := h.repo.VotesOf(ctx, v.AccountAddress, ValidatorRecentVotes)
	if err != nil {
		return err
	}
	c.Response().Header().Set(echo.HeaderCacheControl, CacheNoStore)
	return c.JSON(http.StatusOK, dto.NewValidatorDetail(v, blocks, events, votes))
}

// ValidatorBlocks serves GET /api/v1/validators/{operator}/blocks?cursor&limit:
// the blocks the validator proposed, by height descending.
func (h *ExplorerController) ValidatorBlocks(c *echo.Context) error {
	v, err := h.validator(c)
	if err != nil {
		return err
	}
	limit, err := parseLimit(c)
	if err != nil {
		return err
	}
	var before *int64
	if keys, err := parseCursor(c, 1); err != nil {
		return err
	} else if keys != nil {
		before = &keys[0]
	}
	resp := dto.List[dto.BlockSummary]{Items: []dto.BlockSummary{}}
	if v.ConsensusAddress != nil {
		rows, err := h.repo.ValidatorBlocks(c.Request().Context(), *v.ConsensusAddress, before, limit+1)
		if err != nil {
			return err
		}
		for i, b := range rows {
			if i == limit {
				next := dto.EncodeCursor(rows[i-1].Height)
				resp.NextCursor = &next
				break
			}
			resp.Items = append(resp.Items, dto.NewBlockSummary(b))
		}
	}
	c.Response().Header().Set(echo.HeaderCacheControl, CacheNoStore)
	return c.JSON(http.StatusOK, resp)
}

// validator loads the validator of the operator path parameter: 400 for
// anything but a bzevaloper1 address, 404 when it is not synced.
func (h *ExplorerController) validator(c *echo.Context) (*repository.ValidatorDetail, error) {
	hrp, operator, ok := bech32Address(c.Param("operator"))
	if !ok || hrp != validatorPrefix {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "operator must be a bzevaloper1 address")
	}
	v, err := h.repo.Validator(c.Request().Context(), operator)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, echo.NewHTTPError(http.StatusNotFound, fmt.Sprintf("validator %s is not known", operator))
	}
	return v, err
}

// Search serves GET /api/v1/search?q=. The input decides what is looked
// up: digits a block, 64 hex characters a transaction, a bze1 address an
// account (always returned, with whether it is indexed), a bzevaloper1
// address a validator; any other text of at least SearchNameMinLen
// characters the validators by moniker and the labelled accounts by name.
// No match is an empty list, not an error.
func (h *ExplorerController) Search(c *echo.Context) error {
	q := strings.TrimSpace(c.QueryParam("q"))
	if q == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "q is required")
	}
	ctx := c.Request().Context()
	results := []dto.SearchResult{}

	if hash, ok := normaliseHash(q); ok {
		found, err := h.repo.TxExists(ctx, hash)
		if err != nil {
			return err
		}
		if found {
			results = append(results, dto.SearchResult{Type: dto.ResultTransaction, ID: hash,
				Label: "Transaction " + hash[:8] + "…" + hash[len(hash)-8:]})
		}
	} else if height, err := strconv.ParseInt(q, 10, 64); err == nil && isDigits(q) && height > 0 {
		found, err := h.repo.BlockExists(ctx, height)
		if err != nil {
			return err
		}
		if found {
			id := strconv.FormatInt(height, 10)
			results = append(results, dto.SearchResult{Type: dto.ResultBlock, ID: id, Label: "Block " + id})
		}
	} else if hrp, addr, ok := bech32Address(q); ok {
		switch hrp {
		case accountPrefix:
			indexed, err := h.repo.AccountIndexed(ctx, addr)
			if err != nil {
				return err
			}
			results = append(results, dto.SearchResult{Type: dto.ResultAccount, ID: addr, Label: addr, Indexed: &indexed})
			// A DAO's treasury account is a DAO too.
			dao, err := h.repo.DaoByAddress(ctx, addr)
			if err != nil && !errors.Is(err, repository.ErrNotFound) {
				return err
			}
			if err == nil {
				results = append(results, dto.SearchResult{Type: dto.ResultDao, ID: strconv.FormatInt(dao.ID, 10),
					Label: daoName(dao.ID, dao.Name)})
			}
		case validatorPrefix:
			moniker, err := h.repo.ValidatorMoniker(ctx, addr)
			if err != nil && !errors.Is(err, repository.ErrNotFound) {
				return err
			}
			if err == nil {
				results = append(results, dto.SearchResult{Type: dto.ResultValidator, ID: addr, Label: moniker})
			}
		}
	} else if len([]rune(q)) >= SearchNameMinLen {
		found, err := h.searchNames(ctx, q)
		if err != nil {
			return err
		}
		results = append(results, found...)
	}

	c.Response().Header().Set(echo.HeaderCacheControl, CacheNoStore)
	return c.JSON(http.StatusOK, dto.SearchResponse{Results: results})
}

// searchNames returns the validators whose moniker and the labelled
// accounts whose name contain q.
func (h *ExplorerController) searchNames(ctx context.Context, q string) ([]dto.SearchResult, error) {
	vals, err := h.repo.SearchValidators(ctx, q, SearchNameMatches)
	if err != nil {
		return nil, err
	}
	named, err := h.repo.SearchLabels(ctx, q, SearchNameMatches)
	if err != nil {
		return nil, err
	}
	out := make([]dto.SearchResult, 0, len(vals)+len(named))
	for _, v := range vals {
		out = append(out, dto.SearchResult{Type: dto.ResultValidator, ID: v.OperatorAddress, Label: v.Moniker})
	}
	for _, l := range named {
		if id, ok := daoLabelID(l); ok {
			out = append(out, dto.SearchResult{Type: dto.ResultDao, ID: id, Label: l.Name})
			continue
		}
		out = append(out, dto.SearchResult{Type: dto.ResultAccount, ID: l.Address, Label: l.Name})
	}
	return out, nil
}

// maxMsgTypeLen bounds a message type URL query parameter.
const maxMsgTypeLen = 256

// msgTypeURL is a message type URL: a slash, then a dotted protobuf full
// name (/cosmos.bank.v1beta1.MsgSend, /bze.rewards.MsgExitStaking).
var msgTypeURL = regexp.MustCompile(`^/[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)+$`)

// parseMsgType returns the type query parameter as the canonical type URL
// the explorer stores (a pre-v8 BZE URL maps to its current one), or "" when
// there is none (absent or empty, as for every other filter). A type URL no
// message has is valid and matches nothing.
func parseMsgType(c *echo.Context) (string, error) {
	s := c.QueryParam("type")
	if s == "" {
		return "", nil
	}
	if len(s) > maxMsgTypeLen || !msgTypeURL.MatchString(s) {
		return "", echo.NewHTTPError(http.StatusBadRequest,
			"type must be a message type URL such as /cosmos.bank.v1beta1.MsgSend")
	}
	return chain.CanonicalTypeURL(s), nil
}

func parseLimit(c *echo.Context) (int, error) {
	s := c.QueryParam("limit")
	if s == "" {
		return DefaultLimit, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > MaxLimit {
		return 0, echo.NewHTTPError(http.StatusBadRequest, fmt.Sprintf("limit must be an integer from 1 to %d", MaxLimit))
	}
	return n, nil
}

// maxPage bounds a page number so its offset cannot overflow.
const maxPage = 1 << 31

// parsePage returns the page query parameter, or 0 when there is none.
func parsePage(c *echo.Context) (int64, error) {
	s := c.QueryParam("page")
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || !isDigits(s) || n < 1 || n > maxPage {
		return 0, echo.NewHTTPError(http.StatusBadRequest, "page must be a positive integer")
	}
	return n, nil
}

// parseCursor returns the n keys of the cursor query parameter, or nil when
// there is none.
func parseCursor(c *echo.Context, n int) ([]int64, error) {
	s := c.QueryParam("cursor")
	if s == "" {
		return nil, nil
	}
	keys, err := dto.DecodeCursor(s, n)
	if err != nil {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "cursor is not valid")
	}
	return keys, nil
}

func parseHeight(s string) (int64, error) {
	h, err := strconv.ParseInt(s, 10, 64)
	if err != nil || !isDigits(s) || h < 1 {
		return 0, echo.NewHTTPError(http.StatusBadRequest, "height must be a positive integer")
	}
	return h, nil
}

// normaliseHash accepts 64 hex characters in any case and returns them upper
// case, the form the explorer stores.
func normaliseHash(s string) (string, bool) {
	if len(s) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", false
	}
	return strings.ToUpper(s), true
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// bech32Address decodes a bech32 address and returns its prefix and its
// canonical lower-case form.
func bech32Address(s string) (string, string, bool) {
	hrp, _, err := bech32.DecodeAndConvert(s)
	if err != nil {
		return "", "", false
	}
	return hrp, strings.ToLower(s), true
}

// daoLabelRe reads the id off the label the daos set writes for a DAO's
// treasury account: "DAO #<id>" or "DAO #<id> · <name>".
var daoLabelRe = regexp.MustCompile(`^DAO #([0-9]+)`)

// daoLabelID returns the DAO id a label of kind dao names.
func daoLabelID(l repository.Label) (string, bool) {
	if l.Kind != labels.KindDao {
		return "", false
	}
	m := daoLabelRe.FindStringSubmatch(l.Name)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// daoName is how a DAO is shown: "DAO #<id> · <name>", as its label reads.
func daoName(id int64, name string) string {
	if name == "" {
		return fmt.Sprintf("DAO #%d", id)
	}
	return fmt.Sprintf("DAO #%d · %s", id, name)
}
