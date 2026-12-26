package controller_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/controller"
	"github.com/bze-alphateam/bze-scan/backend/app/dto"
	"github.com/bze-alphateam/bze-scan/backend/app/middleware"
	"github.com/bze-alphateam/bze-scan/backend/app/repository"
	"github.com/bze-alphateam/bze-scan/backend/internal/logourl"
)

const (
	hashUpper = "E580BFA56DE28886E51DDB9BE50DD610C1C832C579CA08FCF9177B04D2F7B7B9"
	account   = "bze18uf09nx6tnyaalrruegljgwgfz88vyeq5k9zhw"
)

var valoper = bech32Of("bzevaloper", account)

// bech32Of re-encodes the key bytes of addr under prefix.
func bech32Of(prefix, addr string) string {
	_, bz, err := bech32.DecodeAndConvert(addr)
	if err != nil {
		panic(err)
	}
	out, err := bech32.ConvertAndEncode(prefix, bz)
	if err != nil {
		panic(err)
	}
	return out
}

func zeroAddress(prefix string) string {
	out, err := bech32.ConvertAndEncode(prefix, make([]byte, 20))
	if err != nil {
		panic(err)
	}
	return out
}

// fakeReader is an in-memory ExplorerReader that records the arguments of
// the list calls.
type fakeReader struct {
	modules  []repository.ModuleAccount
	blocks   []repository.BlockSummary
	txs      []repository.TxSummary
	block    *repository.Block
	tx       *repository.Tx
	accounts map[string]bool
	// daosByAddress are the DAOs DaoByAddress finds, by treasury account.
	daosByAddress map[string]*repository.Dao
	monikers      map[string]string
	vals          []repository.ValidatorSummary
	fame          *repository.HallOfFame
	err           error
	// The validator page: one validator, its proposed blocks (newest
	// first), events and votes.
	validator   *repository.ValidatorDetail
	proposed    []repository.BlockSummary
	valEvents   []repository.ValidatorEvent
	votes       []repository.ValidatorVote
	gotCons     string
	gotOperator string
	gotAccount  string
	gotLimits   map[string]int

	gotBefore  *int64
	gotTxKey   *repository.TxKey
	gotSuccess *bool
	gotTxType  string
	gotLimit   int
	gotHash    string
	gotStatus  *string
	gotAfter   int64

	labels     []repository.Label
	gotSearch  []string
	searchErrs map[string]error

	// transfers by (height, tx_index); events of f.block.
	transfers map[[2]int64][]repository.Transfer
	// blockTransfers are every transfer of f.block in route order.
	blockTransfers []repository.BlockTransfer
	gotTransferKey *repository.TransferKey
	events         []repository.BlockEvent
	gotTransfers   [][2]int64
	transfersErr   error

	// The order book: outcomes by transaction hash, one order and its
	// fills.
	dex       map[string]*repository.TxDex
	dexErr    error
	order     *repository.Order
	fillCount int64
	fills     []repository.OrderFill
	gotOrder  string

	// Cross-chain transfers by transaction hash, and the channels.
	ibc      map[string][]repository.IBCTransfer
	channels []repository.IBCChannel
	ibcErr   error

	// Stored block events of every block, newest first.
	chainEvents   []repository.ChainEvent
	gotType       string
	gotChainEvent *repository.ChainEventKey
}

func (f *fakeReader) ChainEvents(_ context.Context, typ string, before *repository.ChainEventKey,
	limit int) ([]repository.ChainEvent, error) {
	f.gotType, f.gotChainEvent, f.gotLimit = typ, before, limit
	var out []repository.ChainEvent
	for _, e := range f.chainEvents {
		if typ != "" && e.Type != typ {
			continue
		}
		if before != nil && (e.Height > before.Height || e.Height == before.Height && e.Seq >= before.Seq) {
			continue
		}
		if len(out) < limit {
			out = append(out, e)
		}
	}
	return out, f.err
}

func (f *fakeReader) TxIBCTransfers(_ context.Context, hash string) ([]repository.IBCTransfer, error) {
	return f.ibc[hash], f.ibcErr
}

func (f *fakeReader) IBCChannels(context.Context) ([]repository.IBCChannel, error) {
	return f.channels, f.ibcErr
}

func (f *fakeReader) ModuleAccounts(context.Context) ([]repository.ModuleAccount, error) {
	return f.modules, f.err
}

func (f *fakeReader) TxDex(_ context.Context, _, _ int64, hash string) (*repository.TxDex, error) {
	if d, ok := f.dex[hash]; ok {
		return d, f.dexErr
	}
	return &repository.TxDex{}, f.dexErr
}

func (f *fakeReader) Order(_ context.Context, id string) (*repository.Order, error) {
	f.gotOrder = id
	if f.order == nil || f.order.OrderID != id {
		return nil, repository.ErrNotFound
	}
	return f.order, f.err
}

func (f *fakeReader) OrderFills(_ context.Context, _ string, limit int) (int64, []repository.OrderFill, error) {
	f.gotLimit = limit
	return f.fillCount, f.fills, f.err
}

func (f *fakeReader) Transfers(_ context.Context, height, txIndex int64) ([]repository.Transfer, error) {
	f.gotTransfers = append(f.gotTransfers, [2]int64{height, txIndex})
	return f.transfers[[2]int64{height, txIndex}], f.transfersErr
}

func (f *fakeReader) BlockTransfers(_ context.Context, _ int64, after *repository.TransferKey,
	limit int) ([]repository.BlockTransfer, error) {
	f.gotTransferKey, f.gotLimit = after, limit
	var out []repository.BlockTransfer
	for _, x := range f.blockTransfers {
		past := after == nil || x.TxIndex > after.TxIndex || (x.TxIndex == after.TxIndex && x.Seq > after.Seq)
		if past && len(out) < limit {
			out = append(out, x)
		}
	}
	return out, f.transfersErr
}

func (f *fakeReader) BlockEvents(_ context.Context, _, after int64, limit int) ([]repository.BlockEvent, error) {
	f.gotAfter, f.gotLimit = after, limit
	var out []repository.BlockEvent
	for _, e := range f.events {
		if e.Seq > after && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, f.err
}

// DaoByAddress answers from daosByAddress; any other address is not a DAO.
func (f *fakeReader) DaoByAddress(_ context.Context, address string) (*repository.Dao, error) {
	if d, ok := f.daosByAddress[address]; ok {
		return d, nil
	}
	return nil, repository.ErrNotFound
}

func (f *fakeReader) SearchLabels(_ context.Context, q string, limit int) ([]repository.Label, error) {
	f.gotSearch = append(f.gotSearch, fmt.Sprintf("labels %s %d", q, limit))
	var out []repository.Label
	for _, l := range f.labels {
		if strings.Contains(strings.ToLower(l.Name), strings.ToLower(q)) && len(out) < limit {
			out = append(out, l)
		}
	}
	return out, f.searchErrs["labels"]
}

func (f *fakeReader) SearchValidators(_ context.Context, q string, limit int) ([]repository.ValidatorMatch, error) {
	f.gotSearch = append(f.gotSearch, fmt.Sprintf("validators %s %d", q, limit))
	var out []repository.ValidatorMatch
	for op, m := range f.monikers {
		if strings.Contains(strings.ToLower(m), strings.ToLower(q)) && len(out) < limit {
			out = append(out, repository.ValidatorMatch{OperatorAddress: op, Moniker: m})
		}
	}
	return out, f.searchErrs["validators"]
}

func (f *fakeReader) Validators(_ context.Context, status *string, after int64, limit int) ([]repository.ValidatorSummary, error) {
	f.gotStatus, f.gotAfter, f.gotLimit = status, after, limit
	var out []repository.ValidatorSummary
	for _, v := range f.vals {
		if v.Position > after && len(out) < limit {
			out = append(out, v)
		}
	}
	return out, f.err
}

func (f *fakeReader) Blocks(_ context.Context, before *int64, limit int) ([]repository.BlockSummary, error) {
	f.gotBefore, f.gotLimit = before, limit
	return f.blocks[:min(limit, len(f.blocks))], f.err
}

func (f *fakeReader) Block(_ context.Context, height int64) (*repository.Block, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.block == nil || f.block.Height != height {
		return nil, repository.ErrNotFound
	}
	return f.block, nil
}

func (f *fakeReader) Txs(_ context.Context, before *repository.TxKey, success *bool, typeURL string, limit int) ([]repository.TxSummary, error) {
	f.gotTxKey, f.gotSuccess, f.gotTxType, f.gotLimit = before, success, typeURL, limit
	return f.txs[:min(limit, len(f.txs))], f.err
}

func (f *fakeReader) Tx(_ context.Context, hash string) (*repository.Tx, error) {
	f.gotHash = hash
	if f.err != nil {
		return nil, f.err
	}
	if f.tx == nil || f.tx.Hash != hash {
		return nil, repository.ErrNotFound
	}
	return f.tx, nil
}

func (f *fakeReader) TxPosition(_ context.Context, hash string) (int64, int64, error) {
	f.gotHash = hash
	if f.err != nil {
		return 0, 0, f.err
	}
	if f.tx == nil || f.tx.Hash != hash {
		return 0, 0, repository.ErrNotFound
	}
	return f.tx.Height, f.tx.TxIndex, nil
}

func (f *fakeReader) BlockExists(_ context.Context, height int64) (bool, error) {
	return f.block != nil && f.block.Height == height, f.err
}

func (f *fakeReader) TxExists(_ context.Context, hash string) (bool, error) {
	return f.tx != nil && f.tx.Hash == hash, f.err
}

func (f *fakeReader) AccountIndexed(_ context.Context, address string) (bool, error) {
	return f.accounts[address], f.err
}

func (f *fakeReader) ValidatorMoniker(_ context.Context, operator string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	m, ok := f.monikers[operator]
	if !ok {
		return "", repository.ErrNotFound
	}
	return m, nil
}

func newAPI(r controller.ExplorerReader) *echo.Echo { return newAPIWith(r, keepLogos{}) }

// newAPIWith is newAPI serving the logos logos serves.
func newAPIWith(r controller.ExplorerReader, logos logourl.Sanitizer) *echo.Echo {
	e := echo.New()
	e.HTTPErrorHandler = middleware.ErrorHandler
	h := controller.NewExplorerController(r, nil)
	h.Logos = logos
	e.GET("/blocks", h.Blocks)
	e.GET("/blocks/:height", h.Block)
	e.GET("/blocks/:height/events", h.BlockEvents)
	e.GET("/blocks/:height/transfers", h.BlockTransfers)
	e.GET("/block-events", h.ChainEvents)
	e.GET("/txs", h.Txs)
	e.GET("/txs/:hash", h.Tx)
	e.GET("/orders/:id", h.Order)
	e.GET("/ibc/channels", h.IBCChannels)
	e.GET("/modules", h.Modules)
	e.GET("/validators", h.Validators)
	e.GET("/validators/hall-of-fame", h.HallOfFame)
	e.GET("/validators/:operator", h.Validator)
	e.GET("/validators/:operator/blocks", h.ValidatorBlocks)
	e.GET("/search", h.Search)
	return e
}

func get(t *testing.T, e *echo.Echo, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v), rec.Body.String())
	return v
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	return decode[middleware.ErrorBody](t, rec).Error.Code
}

func blocksDown(from int64, n int) []repository.BlockSummary {
	var out []repository.BlockSummary
	for i := range n {
		out = append(out, repository.BlockSummary{Height: from - int64(i), Time: time.Unix(1700000000, 0), Hash: "H"})
	}
	return out
}

func TestBlocksPaginates(t *testing.T) {
	f := &fakeReader{blocks: blocksDown(100, 5)}
	e := newAPI(f)

	rec := get(t, e, "/blocks?limit=2")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, controller.CacheNoStore, rec.Header().Get(echo.HeaderCacheControl))
	assert.Equal(t, 3, f.gotLimit, "one extra row tells whether a next page exists")
	assert.Nil(t, f.gotBefore)
	page := decode[dto.List[dto.BlockSummary]](t, rec)
	require.Len(t, page.Items, 2)
	assert.Equal(t, []int64{100, 99}, []int64{page.Items[0].Height, page.Items[1].Height})
	require.NotNil(t, page.NextCursor)
	keys, err := dto.DecodeCursor(*page.NextCursor, 1)
	require.NoError(t, err)
	assert.Equal(t, []int64{99}, keys, "the cursor is the last item's key")

	get(t, e, "/blocks?limit=2&cursor="+*page.NextCursor)
	require.NotNil(t, f.gotBefore)
	assert.Equal(t, int64(99), *f.gotBefore)
}

func TestBlocksLastPageHasNullCursor(t *testing.T) {
	rec := get(t, newAPI(&fakeReader{blocks: blocksDown(10, 2)}), "/blocks")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `null`, string(decodeRaw(t, rec)["next_cursor"]))
	assert.Len(t, decode[dto.List[dto.BlockSummary]](t, rec).Items, 2)

	rec = get(t, newAPI(&fakeReader{}), "/blocks")
	assert.JSONEq(t, `{"items":[],"next_cursor":null}`, rec.Body.String(), "an empty list is [] not null")
}

func TestBlocksBeforeHeight(t *testing.T) {
	f := &fakeReader{blocks: blocksDown(100, 5)}
	e := newAPI(f)

	rec := get(t, e, "/blocks?before=101&limit=2")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, controller.CacheNoStore, rec.Header().Get(echo.HeaderCacheControl))
	require.NotNil(t, f.gotBefore)
	assert.Equal(t, int64(101), *f.gotBefore, "before is passed through as the exclusive bound")
	assert.Equal(t, 3, f.gotLimit)
	page := decode[dto.List[dto.BlockSummary]](t, rec)
	require.NotNil(t, page.NextCursor, "a numbered page still hands out the cursor to the next one")
	keys, err := dto.DecodeCursor(*page.NextCursor, 1)
	require.NoError(t, err)
	assert.Equal(t, []int64{99}, keys)

	for path, msg := range map[string]string{
		"/blocks?before=0":   "before must be a block height",
		"/blocks?before=-5":  "before must be a block height",
		"/blocks?before=+5":  "before must be a block height",
		"/blocks?before=1e3": "before must be a block height",
		"/blocks?before=10&cursor=" + dto.EncodeCursor(5): "use either before or cursor",
	} {
		rec := get(t, e, path)
		assert.Equal(t, http.StatusBadRequest, rec.Code, path)
		body := decode[middleware.ErrorBody](t, rec)
		assert.Equal(t, "bad_request", body.Error.Code, path)
		assert.Equal(t, msg, body.Error.Message, path)
	}
}

func decodeRaw(t *testing.T, rec *httptest.ResponseRecorder) map[string]json.RawMessage {
	return decode[map[string]json.RawMessage](t, rec)
}

func TestLimitBounds(t *testing.T) {
	f := &fakeReader{}
	e := newAPI(f)

	get(t, e, "/blocks")
	assert.Equal(t, controller.DefaultLimit+1, f.gotLimit)
	get(t, e, "/txs?limit=100")
	assert.Equal(t, controller.MaxLimit+1, f.gotLimit)
	get(t, e, "/txs?limit=1")
	assert.Equal(t, 2, f.gotLimit)

	for _, path := range []string{"/blocks?limit=101", "/blocks?limit=0", "/blocks?limit=-1", "/txs?limit=ten", "/txs?limit=2.5"} {
		rec := get(t, e, path)
		assert.Equal(t, http.StatusBadRequest, rec.Code, path)
		assert.Equal(t, "bad_request", errorCode(t, rec), path)
	}
}

func TestMalformedCursorIsBadRequest(t *testing.T) {
	e := newAPI(&fakeReader{})
	for _, path := range []string{
		"/blocks?cursor=!!!", "/blocks?cursor=" + dto.EncodeCursor(1, 2), "/txs?cursor=" + dto.EncodeCursor(5),
	} {
		rec := get(t, e, path)
		assert.Equal(t, http.StatusBadRequest, rec.Code, path)
		assert.Equal(t, "bad_request", errorCode(t, rec), path)
	}
}

func TestBlockByHeight(t *testing.T) {
	signer, pool, bank := account, "bze1pool", "bank"
	wanted, used := int64(200000), int64(81234)
	f := &fakeReader{block: &repository.Block{
		BlockSummary:   repository.BlockSummary{Height: 25000894, Time: time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC), Hash: "BH", TxCount: 1},
		TransfersCount: 3,
		Transactions: []repository.BlockTx{{TxIndex: 0, Hash: hashUpper, Success: true,
			MsgTypes: []string{"/cosmos.bank.v1beta1.MsgSend"}, Fee: json.RawMessage(`[{"denom":"ubze","amount":"2000"}]`), Signer: &signer,
			GasWanted: &wanted, GasUsed: &used, FirstMessage: &repository.FirstMessage{
				TypeURL: "/cosmos.bank.v1beta1.MsgSend", Module: &bank, Body: json.RawMessage(`{"amount":[]}`)}}},
	},
		transfers: map[[2]int64][]repository.Transfer{{25000894, repository.BlockTxIndex}: {
			{Seq: 0, Kind: "transfer", Sender: &pool, Recipient: &signer, Denom: "ubze", Amount: "9",
				SenderLabel: &repository.Label{Address: pool, Name: "DEX", Kind: "module"}},
		}},
		events: []repository.BlockEvent{{Seq: 7, Type: "bze.tradebin.OrderExecutedEvent", Attrs: json.RawMessage(`{"id":"1"}`)}},
	}
	rec := get(t, newAPI(f), "/blocks/25000894")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, controller.CacheIndexed, rec.Header().Get(echo.HeaderCacheControl))
	assert.JSONEq(t, `{
		"height": 25000894, "time": "2026-10-07T12:00:00Z", "hash": "BH", "tx_count": 1, "tx_failed_count": 0,
		"proposer_cons_address": null, "block_time_ms": null, "size_bytes": null, "proposer": null,
		"minted": null, "inflation": null, "fees_distributed": null, "signatures_count": null, "signatures_power_pct": null,
		"transactions": [{"height": 25000894, "tx_index": 0, "hash": "`+hashUpper+`", "success": true,
			"msg_types": ["/cosmos.bank.v1beta1.MsgSend"], "fee": [{"denom":"ubze","amount":"2000"}], "signer": "`+account+`",
			"gas_wanted": 200000, "gas_used": 81234,
			"first_message": {"type_url": "/cosmos.bank.v1beta1.MsgSend", "module": "bank", "body": {"amount": []}}}],
		"transfers": [{"seq": 0, "msg_index": null, "kind": "transfer", "sender": "bze1pool",
			"sender_label": {"name": "DEX", "kind": "module"}, "recipient": "`+account+`", "recipient_label": null,
			"denom": "ubze", "amount": "9", "symbol": null, "exponent": null}],
		"transfers_count": 3,
		"events": [{"seq": 7, "type": "bze.tradebin.OrderExecutedEvent", "attrs": {"id": "1"}}],
		"events_next_cursor": null, "upgrade": null
	}`, rec.Body.String())
	assert.Equal(t, [][2]int64{{25000894, -1}}, f.gotTransfers, "the block's own transfers")
	assert.Equal(t, int64(-1), f.gotAfter)
	assert.Equal(t, controller.BlockEventsInline+1, f.gotLimit)
}

// The block an emergency halt was planned at names it.
func TestBlockOfAnEmergencyHalt(t *testing.T) {
	reason, signer := "exploit", "bze1guardian"
	f := &fakeReader{block: &repository.Block{BlockSummary: repository.BlockSummary{Height: 50},
		Upgrade: &repository.BlockUpgrade{Kind: "emergency", Name: "emergency-halt-50", Reason: &reason, ScheduledBy: &signer}}}
	rec := get(t, newAPI(f), "/blocks/50")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body := decodeRaw(t, rec)
	assert.JSONEq(t, `{"kind": "emergency", "name": "emergency-halt-50", "proposal_id": null, "reason": "exploit",
		"scheduled_by": "bze1guardian", "scheduled_tx_hash": null}`, string(body["upgrade"]))
}

func TestBlockTransfersPageOwnRowsFirst(t *testing.T) {
	hash := hashUpper
	f := &fakeReader{block: &repository.Block{BlockSummary: repository.BlockSummary{Height: 50}},
		blockTransfers: []repository.BlockTransfer{
			{TxIndex: repository.BlockTxIndex, Transfer: repository.Transfer{Seq: 0, Kind: "transfer", Denom: "ubze", Amount: "1"}},
			{TxIndex: repository.BlockTxIndex, Transfer: repository.Transfer{Seq: 1, Kind: "burn", Denom: "ubze", Amount: "2"}},
			{TxIndex: 0, TxHash: &hash, Transfer: repository.Transfer{Seq: 0, Kind: "transfer", Denom: "ubze", Amount: "3"}},
		}}
	e := newAPI(f)

	rec := get(t, e, "/blocks/50/transfers?limit=2")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, controller.CacheIndexed, rec.Header().Get(echo.HeaderCacheControl))
	assert.Nil(t, f.gotTransferKey)
	assert.Equal(t, 3, f.gotLimit, "one more than the page, to know whether another follows")
	page := decode[dto.List[dto.BlockTransfer]](t, rec)
	require.Len(t, page.Items, 2)
	assert.Equal(t, int64(-1), page.Items[0].TxIndex)
	assert.Nil(t, page.Items[0].TxHash, "the block's own row has no transaction")
	require.NotNil(t, page.NextCursor)

	rec = get(t, e, "/blocks/50/transfers?limit=2&cursor="+*page.NextCursor)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, &repository.TransferKey{TxIndex: -1, Seq: 1}, f.gotTransferKey)
	page = decode[dto.List[dto.BlockTransfer]](t, rec)
	require.Len(t, page.Items, 1)
	assert.Equal(t, hashUpper, *page.Items[0].TxHash)
	assert.Equal(t, "3", page.Items[0].Amount)
	assert.Nil(t, page.NextCursor)

	rec = get(t, e, "/blocks/51/transfers")
	assert.Equal(t, http.StatusNotFound, rec.Code, "a block that is not indexed")
	assert.Equal(t, "no-store", rec.Header().Get(echo.HeaderCacheControl))
	for _, path := range []string{"/blocks/50/transfers?cursor=x", "/blocks/50/transfers?limit=101", "/blocks/0/transfers"} {
		assert.Equal(t, http.StatusBadRequest, get(t, e, path).Code, path)
	}
}

func blockWithEvents(n int) *fakeReader {
	f := &fakeReader{block: &repository.Block{BlockSummary: repository.BlockSummary{Height: 50}}}
	for i := range n {
		f.events = append(f.events, repository.BlockEvent{Seq: int64(2 * i), Type: "slash", Attrs: json.RawMessage(`{}`)})
	}
	return f
}

func TestBlockCarriesTheFirstEventsAndACursorToTheRest(t *testing.T) {
	f := blockWithEvents(controller.BlockEventsInline + 3)
	e := newAPI(f)
	b := decode[dto.Block](t, get(t, e, "/blocks/50"))
	require.Len(t, b.Events, controller.BlockEventsInline)
	require.NotNil(t, b.EventsNextCursor)

	rec := get(t, e, "/blocks/50/events?cursor="+*b.EventsNextCursor)
	require.Equal(t, http.StatusOK, rec.Code)
	page := decode[dto.List[dto.BlockEvent]](t, rec)
	require.Len(t, page.Items, 3)
	assert.Equal(t, int64(2*controller.BlockEventsInline), page.Items[0].Seq, "continues after the last inline event")
	assert.Nil(t, page.NextCursor)
}

func TestBlockEventsPaginates(t *testing.T) {
	f := blockWithEvents(5)
	e := newAPI(f)

	rec := get(t, e, "/blocks/50/events?limit=2")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, controller.CacheImmutable, rec.Header().Get(echo.HeaderCacheControl), "an indexed block's events never change")
	page := decode[dto.List[dto.BlockEvent]](t, rec)
	require.Len(t, page.Items, 2)
	assert.Equal(t, []int64{0, 2}, []int64{page.Items[0].Seq, page.Items[1].Seq})
	require.NotNil(t, page.NextCursor)

	page = decode[dto.List[dto.BlockEvent]](t, get(t, e, "/blocks/50/events?limit=2&cursor="+*page.NextCursor))
	assert.Equal(t, int64(2), f.gotAfter)
	assert.Equal(t, []int64{4, 6}, []int64{page.Items[0].Seq, page.Items[1].Seq})

	page = decode[dto.List[dto.BlockEvent]](t, get(t, e, "/blocks/50/events?limit=2&cursor="+*page.NextCursor))
	require.Len(t, page.Items, 1)
	assert.Nil(t, page.NextCursor)

	rec = get(t, e, "/blocks/51/events")
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "no-store", rec.Header().Get(echo.HeaderCacheControl))
	for _, q := range []string{"/blocks/0/events", "/blocks/50/events?limit=0", "/blocks/50/events?cursor=x"} {
		assert.Equal(t, http.StatusBadRequest, get(t, e, q).Code, q)
	}

	f.err = errors.New("boom")
	assert.Equal(t, http.StatusInternalServerError, get(t, e, "/blocks/50/events").Code)
}

func TestChainEventsFilterByTypeAndPaginate(t *testing.T) {
	at := time.Date(2026, 10, 9, 4, 27, 10, 0, time.UTC)
	burn := func(h, seq int64) repository.ChainEvent {
		return repository.ChainEvent{Height: h, Seq: seq, Time: at, Type: "bze.burner.CoinsBurnedEvent",
			Kind: "burned", Category: "burner", Attrs: json.RawMessage(`{"burned":"5ubze"}`)}
	}
	epoch := repository.ChainEvent{Height: 30, Seq: 1, Time: at, Type: "bze.epochs.EpochEndEvent",
		Kind: "epoch", Category: "other", Attrs: json.RawMessage(`{"identifier":"hour"}`)}
	f := &fakeReader{chainEvents: []repository.ChainEvent{burn(30, 7), burn(30, 3), epoch, burn(20, 9)}}
	e := newAPI(f)

	rec := get(t, e, "/block-events?type=bze.burner.CoinsBurnedEvent&limit=2")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, controller.CacheNoStore, rec.Header().Get(echo.HeaderCacheControl), "a new block adds events")
	assert.Equal(t, "bze.burner.CoinsBurnedEvent", f.gotType)
	assert.Equal(t, 3, f.gotLimit, "one more than the page to know whether another follows")
	page := decode[dto.List[dto.ChainEvent]](t, rec)
	require.Len(t, page.Items, 2)
	assert.Equal(t, dto.ChainEvent{Height: 30, Seq: 7, Time: at, Type: "bze.burner.CoinsBurnedEvent",
		Kind: "burned", Category: "burner", Attrs: json.RawMessage(`{"burned":"5ubze"}`)}, page.Items[0])
	assert.Equal(t, int64(3), page.Items[1].Seq)
	require.NotNil(t, page.NextCursor)

	page = decode[dto.List[dto.ChainEvent]](t,
		get(t, e, "/block-events?type=bze.burner.CoinsBurnedEvent&limit=2&cursor="+*page.NextCursor))
	assert.Equal(t, &repository.ChainEventKey{Height: 30, Seq: 3}, f.gotChainEvent)
	require.Len(t, page.Items, 1)
	assert.Equal(t, int64(20), page.Items[0].Height)
	assert.Nil(t, page.NextCursor)

	page = decode[dto.List[dto.ChainEvent]](t, get(t, e, "/block-events"))
	assert.Empty(t, f.gotType, "no type: every stored event")
	assert.Len(t, page.Items, 4)

	for _, q := range []string{
		"/block-events?type=transfer", "/block-events?type=bze.burner.FundBurnerEvent",
		"/block-events?limit=0", "/block-events?cursor=x", "/block-events?cursor=" + dto.EncodeCursor(5),
	} {
		rec := get(t, e, q)
		assert.Equal(t, http.StatusBadRequest, rec.Code, q)
		assert.Equal(t, "bad_request", errorCode(t, rec), q)
	}

	f.err = errors.New("boom")
	assert.Equal(t, http.StatusInternalServerError, get(t, e, "/block-events").Code)
}

func TestBlockValidation(t *testing.T) {
	e := newAPI(&fakeReader{})
	for _, h := range []string{"0", "-1", "abc", "1.5", "+5", "99999999999999999999"} {
		rec := get(t, e, "/blocks/"+h)
		assert.Equal(t, http.StatusBadRequest, rec.Code, h)
		assert.Equal(t, "bad_request", errorCode(t, rec), h)
	}

	rec := get(t, e, "/blocks/42")
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", errorCode(t, rec))
	assert.Equal(t, "no-store", rec.Header().Get(echo.HeaderCacheControl), "a missing block may be indexed soon")
}

func TestTxsFiltersByStatus(t *testing.T) {
	f := &fakeReader{txs: []repository.TxSummary{{Height: 5, TxIndex: 1, Hash: "A"}, {Height: 5, TxIndex: 0, Hash: "B"}}}
	e := newAPI(f)

	rec := get(t, e, "/txs?limit=1&status=failed")
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotNil(t, f.gotSuccess)
	assert.False(t, *f.gotSuccess)
	page := decode[dto.List[dto.TxSummary]](t, rec)
	require.Len(t, page.Items, 1)
	require.NotNil(t, page.NextCursor)

	get(t, e, "/txs?status=success&cursor="+*page.NextCursor)
	assert.True(t, *f.gotSuccess)
	assert.Equal(t, &repository.TxKey{Height: 5, TxIndex: 1}, f.gotTxKey)

	get(t, e, "/txs")
	assert.Nil(t, f.gotSuccess)
	assert.Nil(t, f.gotTxKey)

	rec = get(t, e, "/txs?status=pending")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestTxsFiltersByMessageType(t *testing.T) {
	f := &fakeReader{txs: []repository.TxSummary{{Height: 5, TxIndex: 1, Hash: "A"}, {Height: 5, TxIndex: 0, Hash: "B"}}}
	e := newAPI(f)

	rec := get(t, e, "/txs?limit=1&type=/bze.rewards.MsgExitStaking")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "/bze.rewards.MsgExitStaking", f.gotTxType)
	assert.Equal(t, 2, f.gotLimit)
	assert.Nil(t, f.gotSuccess)
	page := decode[dto.List[dto.TxSummary]](t, rec)
	require.Len(t, page.Items, 1)
	require.NotNil(t, page.NextCursor, "the same keyset cursor as without a type")
	assert.Equal(t, "no-store", rec.Header().Get(echo.HeaderCacheControl))

	// It composes with the cursor and the status filter.
	rec = get(t, e, "/txs?type=%2Fbze.rewards.MsgExitDenomReward&status=success&cursor="+*page.NextCursor)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "/bze.rewards.MsgExitDenomReward", f.gotTxType)
	require.NotNil(t, f.gotSuccess)
	assert.True(t, *f.gotSuccess)
	assert.Equal(t, &repository.TxKey{Height: 5, TxIndex: 1}, f.gotTxKey)

	// Absent or empty: no type filter, as for the other filters.
	for _, path := range []string{"/txs", "/txs?type="} {
		f.gotTxType = "unset"
		rec = get(t, e, path)
		require.Equal(t, http.StatusOK, rec.Code, path)
		assert.Empty(t, f.gotTxType, path)
	}

	// A pre-v8 BZE type URL reads as the canonical URL the explorer stores.
	get(t, e, "/txs?type=/bze.v1.rewards.MsgExitStaking")
	assert.Equal(t, "/bze.rewards.MsgExitStaking", f.gotTxType)

	// Well-formed but never seen: passed through, the reader finds nothing.
	get(t, e, "/txs?type=/no.such.MsgAtAll")
	assert.Equal(t, "/no.such.MsgAtAll", f.gotTxType)

	f.gotTxType = "unset"
	for _, typ := range []string{"bze.rewards.MsgExitStaking", "/", "/MsgSend", "/bze..MsgSend", "/bze.rewards.",
		"/bze.rewards.Msg%20Exit", "/1bze.MsgSend", "/bze.rewards.MsgExitStaking%2F", "%2Fcosmos.bank.v1beta1.MsgSend%3B",
		"/a." + strings.Repeat("b", 256)} {
		rec = get(t, e, "/txs?type="+typ)
		assert.Equal(t, http.StatusBadRequest, rec.Code, typ)
		assert.Equal(t, "bad_request", errorCode(t, rec), typ)
	}
	assert.Equal(t, "unset", f.gotTxType, "a rejected type never reaches the reader")
}

func TestTxByHash(t *testing.T) {
	f := &fakeReader{tx: &repository.Tx{
		TxSummary: repository.TxSummary{Height: 25000894, TxIndex: 3, Hash: hashUpper, Success: true, MsgCount: 1},
		Signers:   []string{account},
		Messages: []repository.Message{{TypeURL: "/cosmos.bank.v1beta1.MsgSend",
			Body: json.RawMessage(`{"amount":[]}`), Events: json.RawMessage(`[{"type":"message","attrs":{}}]`)}},
	}, transfers: map[[2]int64][]repository.Transfer{{25000894, 3}: {
		{Kind: "transfer", Denom: "ubze", Amount: "2000",
			RecipientLabel: &repository.Label{Name: "Fee collector", Kind: "module"}},
	}}}
	e := newAPI(f)

	rec := get(t, e, "/txs/"+strings.ToLower(hashUpper))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, hashUpper, f.gotHash, "hashes are normalised to upper case")
	assert.Equal(t, controller.CacheIndexed, rec.Header().Get(echo.HeaderCacheControl))
	tx := decode[dto.Tx](t, rec)
	assert.Equal(t, []string{account}, tx.Signers)
	require.Len(t, tx.Messages, 1)
	assert.JSONEq(t, `{"amount":[]}`, string(tx.Messages[0].Body))
	assert.Equal(t, [][2]int64{{25000894, 3}}, f.gotTransfers, "the transaction's own transfers")
	require.Len(t, tx.Transfers, 1)
	assert.Equal(t, "Fee collector", tx.Transfers[0].RecipientLabel.Name)

	for _, h := range []string{"abc", hashUpper + "0", strings.Replace(hashUpper, "E", "G", 1)} {
		rec := get(t, e, "/txs/"+h)
		assert.Equal(t, http.StatusBadRequest, rec.Code, h)
	}

	rec = get(t, e, "/txs/"+strings.Repeat("0", 64))
	assert.Equal(t, http.StatusNotFound, rec.Code, "well-formed but not indexed: the UI shows it as pending")
	assert.Equal(t, "not_found", errorCode(t, rec))
	assert.Equal(t, "no-store", rec.Header().Get(echo.HeaderCacheControl))
}

func TestRepositoryFailureIsInternal(t *testing.T) {
	e := newAPI(&fakeReader{err: errors.New("connection refused to 10.0.0.1")})
	for _, path := range []string{"/blocks", "/blocks/1", "/txs", "/txs/" + hashUpper, "/search?q=1", "/search?q=" + account} {
		rec := get(t, e, path)
		assert.Equal(t, http.StatusInternalServerError, rec.Code, path)
		assert.Equal(t, "internal", errorCode(t, rec), path)
		assert.NotContains(t, rec.Body.String(), "10.0.0.1", path)
	}
}

func TestTransfersFailureFailsTheDetailPages(t *testing.T) {
	f := &fakeReader{
		block:        &repository.Block{BlockSummary: repository.BlockSummary{Height: 9}},
		tx:           &repository.Tx{TxSummary: repository.TxSummary{Height: 9, Hash: hashUpper}},
		transfersErr: errors.New("boom"),
	}
	e := newAPI(f)
	for _, path := range []string{"/blocks/9", "/txs/" + hashUpper} {
		rec := get(t, e, path)
		assert.Equal(t, http.StatusInternalServerError, rec.Code, path)
		assert.Equal(t, "no-store", rec.Header().Get(echo.HeaderCacheControl), path)
	}
}

func TestSearch(t *testing.T) {
	f := &fakeReader{
		block:    &repository.Block{BlockSummary: repository.BlockSummary{Height: 25000894}},
		tx:       &repository.Tx{TxSummary: repository.TxSummary{Hash: hashUpper}},
		accounts: map[string]bool{account: true},
		monikers: map[string]string{valoper: "Vidulum"},
	}
	e := newAPI(f)
	search := func(q string) []dto.SearchResult {
		t.Helper()
		rec := get(t, e, "/search?q="+q)
		require.Equal(t, http.StatusOK, rec.Code, q)
		assert.Equal(t, controller.CacheNoStore, rec.Header().Get(echo.HeaderCacheControl))
		return decode[dto.SearchResponse](t, rec).Results
	}
	yes, no := true, false

	assert.Equal(t, []dto.SearchResult{{Type: "block", ID: "25000894", Label: "Block 25000894"}}, search("%2025000894%20"))
	assert.Equal(t, []dto.SearchResult{{Type: "transaction", ID: hashUpper, Label: "Transaction E580BFA5…D2F7B7B9"}},
		search(strings.ToLower(hashUpper)))
	assert.Equal(t, []dto.SearchResult{{Type: "account", ID: account, Label: account, Indexed: &yes}}, search(account))
	assert.Equal(t, []dto.SearchResult{{Type: "account", ID: account, Label: account, Indexed: &yes}},
		search(strings.ToUpper(account)), "bech32 is case-insensitive")
	other := zeroAddress("bze")
	assert.Equal(t, []dto.SearchResult{{Type: "account", ID: other, Label: other, Indexed: &no}}, search(other),
		"an account is always returned")
	assert.Equal(t, []dto.SearchResult{{Type: "validator", ID: valoper, Label: "Vidulum"}}, search(valoper))

	for _, q := range []string{"24", "0", strings.Repeat("A", 64), zeroAddress("bzevaloper"),
		bech32Of("cosmos", account), "bze1notanaddress", account[:len(account)-1] + "x", "hello", "-5"} {
		assert.Empty(t, search(q), q)
	}

	rec := get(t, e, "/search?q=%20%20")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, http.StatusBadRequest, get(t, e, "/search").Code)
	assert.JSONEq(t, `{"results":[]}`, get(t, e, "/search?q=hello").Body.String())
}

func TestSearchByName(t *testing.T) {
	f := &fakeReader{
		monikers: map[string]string{valoper: "Vidulum"},
		labels: []repository.Label{
			{Address: account, Name: "Vidulum (validator owner)", Kind: "validator_owner"},
			{Address: zeroAddress("bze"), Name: "DEX", Kind: "module"},
		},
	}
	e := newAPI(f)
	rec := get(t, e, "/search?q=%20vidu%20")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []dto.SearchResult{
		{Type: "validator", ID: valoper, Label: "Vidulum"},
		{Type: "account", ID: account, Label: "Vidulum (validator owner)"},
	}, decode[dto.SearchResponse](t, rec).Results, "validators first, then the labelled accounts")
	assert.Equal(t, []string{
		fmt.Sprintf("validators vidu %d", controller.SearchNameMatches),
		fmt.Sprintf("labels vidu %d", controller.SearchNameMatches),
	}, f.gotSearch)

	rec = get(t, e, "/search?q=dex")
	assert.Equal(t, []dto.SearchResult{{Type: "account", ID: zeroAddress("bze"), Label: "DEX"}},
		decode[dto.SearchResponse](t, rec).Results)

	f.gotSearch = nil
	assert.JSONEq(t, `{"results":[]}`, get(t, e, "/search?q=x").Body.String())
	assert.Empty(t, f.gotSearch, "one character searches no name")
	get(t, e, "/search?q=25000894")
	get(t, e, "/search?q="+account)
	assert.Empty(t, f.gotSearch, "a height or an address searches no name")

	for _, which := range []string{"labels", "validators"} {
		f.searchErrs = map[string]error{which: errors.New("db down")}
		assert.Equal(t, http.StatusInternalServerError, get(t, e, "/search?q=dex").Code, which)
	}
}

func validatorRows(n int) []repository.ValidatorSummary {
	out := make([]repository.ValidatorSummary, n)
	for i := range out {
		rank, missed, window := int64(i+1), int64(16), int64(10000)
		pct := "4.54545"
		out[i] = repository.ValidatorSummary{
			Position: int64(i + 1), Rank: &rank, Moniker: fmt.Sprintf("val %d", i+1),
			OperatorAddress: fmt.Sprintf("bzevaloper%d", i+1), Tokens: "1000", VotingPowerPct: &pct,
			CommissionRate: "0.050000000000000000", MissedBlocks: &missed, SignedBlocksWindow: &window, Status: "bonded",
			RecentVotes: int64(i), RecentProposals: 10,
		}
	}
	return out
}

func TestValidatorsPaginatesInRankOrder(t *testing.T) {
	f := &fakeReader{vals: validatorRows(3)}
	e := newAPI(f)

	rec := get(t, e, "/validators?limit=2")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, controller.CacheNoStore, rec.Header().Get(echo.HeaderCacheControl))
	page := decode[dto.List[dto.Validator]](t, rec)
	require.Len(t, page.Items, 2)
	assert.Equal(t, "val 1", page.Items[0].Moniker)
	assert.Equal(t, "99.84000", *page.Items[0].Uptime)
	assert.Nil(t, f.gotStatus, "all statuses by default")
	assert.Equal(t, 3, f.gotLimit, "one more row than the page, to know there is a next one")
	require.NotNil(t, page.NextCursor)

	page = decode[dto.List[dto.Validator]](t, get(t, e, "/validators?limit=2&cursor="+*page.NextCursor))
	assert.Equal(t, int64(2), f.gotAfter)
	require.Len(t, page.Items, 1)
	assert.Equal(t, "val 3", page.Items[0].Moniker)
	assert.Nil(t, page.NextCursor)

	body := decodeRaw(t, get(t, e, "/validators"))
	var items []map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body["items"], &items))
	for _, k := range []string{"rank", "moniker", "operator_address", "tokens", "voting_power_pct", "commission_rate", "uptime", "jailed", "status", "logo_url"} {
		assert.Contains(t, items[0], k)
	}
	assert.JSONEq(t, `null`, string(items[0]["logo_url"]), "no logo looked up")
	// What the Hall of Fame reads: the signing window and the recent votes.
	assert.JSONEq(t, `16`, string(items[0]["missed_blocks"]))
	assert.JSONEq(t, `10000`, string(items[0]["signed_blocks_window"]))
	assert.JSONEq(t, `{"voted":2,"of":10}`, string(items[2]["recent_votes"]))
}

func TestValidatorsStatusFilter(t *testing.T) {
	f := &fakeReader{}
	e := newAPI(f)
	for _, s := range []string{"bonded", "unbonding", "unbonded"} {
		require.Equal(t, http.StatusOK, get(t, e, "/validators?status="+s).Code)
		require.NotNil(t, f.gotStatus)
		assert.Equal(t, s, *f.gotStatus)
	}
	require.Equal(t, http.StatusOK, get(t, e, "/validators?status=all").Code)
	assert.Nil(t, f.gotStatus)

	rec := get(t, e, "/validators?status=jailed")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "bad_request", errorCode(t, rec))
	assert.Equal(t, http.StatusBadRequest, get(t, e, "/validators?cursor=nope").Code)

	page := decode[dto.List[dto.Validator]](t, get(t, e, "/validators"))
	assert.NotNil(t, page.Items, "an empty list is [], not null")
}
