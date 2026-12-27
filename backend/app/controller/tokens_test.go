package controller_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/controller"
	"github.com/bze-alphateam/bze-scan/backend/app/dto"
	"github.com/bze-alphateam/bze-scan/backend/app/middleware"
	"github.com/bze-alphateam/bze-scan/backend/app/repository"
	"github.com/bze-alphateam/bze-scan/backend/internal/logourl"
)

const honeyDenom = "factory/bze13gzq40che93tgfm9kzmkpjamah5nj0j73pyhqk/uhoney"

func intp(i int) *int { return &i }

func strp(s string) *string { return &s }

// fakeTokens answers the token reads from fixed rows and records the
// arguments it got.
type fakeTokens struct {
	tokens    []repository.TokenSummary
	token     *repository.Token
	events    []repository.TokenEvent
	transfers []repository.DenomTransfer
	holders   []repository.TokenHolder
	volume    repository.TransferVolume
	settings  *repository.TokenSettings
	err       error
	gotWindow time.Duration

	gotKind   *string
	gotAfter  *repository.TokenKey
	gotBefore *repository.EventKey
	gotHolder *repository.HolderKey
	gotDenom  string
	gotLimit  int
}

func (f *fakeTokens) Tokens(_ context.Context, kind *string, after *repository.TokenKey, limit int) ([]repository.TokenSummary, error) {
	f.gotKind, f.gotAfter, f.gotLimit = kind, after, limit
	return f.tokens[:min(limit, len(f.tokens))], f.err
}

func (f *fakeTokens) Token(_ context.Context, denom string) (*repository.Token, error) {
	f.gotDenom = denom
	if f.err != nil {
		return nil, f.err
	}
	if f.token == nil || f.token.Denom != denom {
		return nil, repository.ErrNotFound
	}
	return f.token, nil
}

func (f *fakeTokens) TokenEvents(_ context.Context, _ string, before *repository.EventKey, limit int) ([]repository.TokenEvent, error) {
	f.gotBefore, f.gotLimit = before, limit
	return f.events[:min(limit, len(f.events))], nil
}

func (f *fakeTokens) DenomTransfers(_ context.Context, _ string, before *repository.EventKey, limit int) ([]repository.DenomTransfer, error) {
	f.gotBefore, f.gotLimit = before, limit
	return f.transfers[:min(limit, len(f.transfers))], nil
}

func (f *fakeTokens) TokenHolders(_ context.Context, _ string, after *repository.HolderKey, limit int) ([]repository.TokenHolder, error) {
	f.gotHolder, f.gotLimit = after, limit
	return f.holders[:min(limit, len(f.holders))], nil
}

func (f *fakeTokens) DenomVolume(_ context.Context, _ string, window time.Duration) (*repository.TransferVolume, error) {
	f.gotWindow = window
	return &f.volume, nil
}

func tokenServer(f *fakeTokens) *echo.Echo { return tokenServerWith(f, keepLogos{}) }

// tokenServerWith is tokenServer serving the logos logos serves.
func tokenServerWith(f *fakeTokens, logos logourl.Sanitizer) *echo.Echo {
	e := echo.New()
	e.HTTPErrorHandler = middleware.ErrorHandler
	h := controller.NewTokenController(f)
	h.Logos = logos
	e.GET("/api/v1/tokens", h.Tokens)
	e.GET("/api/v1/tokens/:denom", h.Token)
	e.GET("/api/v1/tokens/:denom/events", h.TokenEvents)
	e.GET("/api/v1/tokens/:denom/transfers", h.TokenTransfers)
	e.GET("/api/v1/token", h.Token)
	e.GET("/api/v1/token/events", h.TokenEvents)
	e.GET("/api/v1/token/transfers", h.TokenTransfers)
	e.GET("/api/v1/tokens/:denom/holders", h.TokenHolders)
	e.GET("/api/v1/token/holders", h.TokenHolders)
	return e
}

func honeyToken() *repository.Token {
	return &repository.Token{
		TokenSummary: repository.TokenSummary{Denom: honeyDenom, Symbol: strp("HONEY"), Kind: "factory", Exponent: 6,
			Supply: strp("1000"), KindRank: 1, SortKey: "honey"},
		Creator:   strp("bze13gzq40che93tgfm9kzmkpjamah5nj0j73pyhqk"),
		Markets:   []string{honeyDenom + "/ubze"},
		UpdatedAt: time.Unix(10, 0),
		Metadata:  []byte(`{"display":"HONEY"}`),
	}
}

func tokenEvents(n int) []repository.TokenEvent {
	out := make([]repository.TokenEvent, n)
	for i := range out {
		out[i] = repository.TokenEvent{Height: int64(100 - i), TxIndex: -1, Seq: 0, Kind: "halted", Time: time.Unix(5, 0)}
	}
	return out
}

func TestTokensListsByKindAndPages(t *testing.T) {
	f := &fakeTokens{tokens: []repository.TokenSummary{
		{Denom: "ubze", Symbol: strp("BZE"), Kind: "native", Exponent: 6, KindRank: 0, SortKey: "bze"},
		{Denom: honeyDenom, Symbol: strp("HONEY"), Kind: "factory", Exponent: 6, KindRank: 1, SortKey: "honey"},
		{Denom: "factory/x/uzz", Kind: "factory", KindRank: 1, SortKey: "factory/x/uzz"},
	}}
	e := tokenServer(f)

	rec := get(t, e, "/api/v1/tokens?limit=2")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, controller.CacheNoStore, rec.Header().Get(echo.HeaderCacheControl))
	page := decode[dto.List[dto.TokenSummary]](t, rec)
	require.Len(t, page.Items, 2)
	assert.Equal(t, "BZE", *page.Items[0].Symbol)
	assert.Nil(t, page.Items[0].HoldersCount, "the holders story fills it")
	assert.Nil(t, page.Items[0].PriceUSD)
	require.NotNil(t, page.NextCursor)
	assert.Equal(t, 3, f.gotLimit, "one more row tells whether a next page exists")

	rec = get(t, e, "/api/v1/tokens?kind=factory&cursor="+*page.NextCursor)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "factory", *f.gotKind)
	assert.Equal(t, &repository.TokenKey{KindRank: 1, SortKey: "honey", Denom: honeyDenom}, f.gotAfter, "the cursor holds the text keyset")

	for _, path := range []string{"/api/v1/tokens?kind=meme", "/api/v1/tokens?cursor=!!", "/api/v1/tokens?cursor=" + dto.EncodeCursor(1), "/api/v1/tokens?limit=0"} {
		rec := get(t, e, path)
		assert.Equal(t, http.StatusBadRequest, rec.Code, path)
		assert.Equal(t, "bad_request", errorCode(t, rec), path)
	}
}

func TestTokenResolvesAnEncodedOrAQueryDenom(t *testing.T) {
	f := &fakeTokens{token: honeyToken(), events: tokenEvents(3), volume: repository.TransferVolume{Count: 3, Amount: "1200"}}
	e := tokenServer(f)
	for _, path := range []string{
		"/api/v1/tokens/" + url.PathEscape(honeyDenom),
		"/api/v1/token?denom=" + url.QueryEscape(honeyDenom),
	} {
		rec := get(t, e, path)
		require.Equal(t, http.StatusOK, rec.Code, path+": "+rec.Body.String())
		assert.Equal(t, honeyDenom, f.gotDenom, path)
		assert.Equal(t, controller.CacheNoStore, rec.Header().Get(echo.HeaderCacheControl))
		tok := decode[dto.Token](t, rec)
		assert.Equal(t, "HONEY", *tok.Symbol)
		assert.Equal(t, []string{honeyDenom + "/ubze"}, tok.Markets)
		assert.JSONEq(t, `{"display":"HONEY"}`, string(tok.Metadata))
		assert.Len(t, tok.Events, 3)
		assert.Nil(t, tok.EventsNextCursor)
		assert.Nil(t, tok.Events[0].TxHash, "a block-level event")
		assert.JSONEq(t, `null`, string(tok.Events[0].Details))
		assert.Equal(t, dto.TransferVolume{Count: 3, Amount: "1200"}, tok.Transfers24h)
		assert.Equal(t, 24*time.Hour, f.gotWindow, "the last 24 hours")
	}

	rec := get(t, e, "/api/v1/tokens/"+url.PathEscape("factory/nobody/uzz"))
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "not_found", errorCode(t, rec))
	for _, path := range []string{"/api/v1/token", "/api/v1/token?denom=" + strings.Repeat("u", 129)} {
		rec := get(t, e, path)
		assert.Equal(t, http.StatusBadRequest, rec.Code, path)
	}
}

func TestTokenCarriesTheNewestEventsAndACursor(t *testing.T) {
	f := &fakeTokens{token: honeyToken(), events: tokenEvents(controller.TokenEventsInline + 5)}
	e := tokenServer(f)
	tok := decode[dto.Token](t, get(t, e, "/api/v1/tokens/"+url.PathEscape(honeyDenom)))
	require.Len(t, tok.Events, controller.TokenEventsInline)
	require.NotNil(t, tok.EventsNextCursor)
	key, err := dto.DecodeEventCursor(*tok.EventsNextCursor)
	require.NoError(t, err)
	assert.Equal(t, &repository.EventKey{Height: 100 - controller.TokenEventsInline + 1, TxIndex: -1, Seq: 0}, key,
		"the block-level tx_index -1 survives the cursor")

	rec := get(t, e, "/api/v1/tokens/"+url.PathEscape(honeyDenom)+"/events?limit=2&cursor="+*tok.EventsNextCursor)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, key, f.gotBefore)
	page := decode[dto.List[dto.TokenEvent]](t, rec)
	assert.Len(t, page.Items, 2)
	assert.NotNil(t, page.NextCursor)
}

func TestTokenTransfersPageNewestFirst(t *testing.T) {
	f := &fakeTokens{token: honeyToken(), transfers: []repository.DenomTransfer{
		{Height: 9, TxIndex: 0, TxHash: strp("AB"), Time: time.Unix(9, 0), MsgType: strp("/bze.tradebin.MsgMultiSwap"),
			Transfer: repository.Transfer{Seq: 1, Kind: "transfer", Sender: strp("bze1a"), Recipient: strp("bze1b"), Denom: honeyDenom, Amount: "5"}},
		{Height: 8, TxIndex: -1, Time: time.Unix(8, 0),
			Transfer: repository.Transfer{Seq: 0, Kind: "mint", Recipient: strp("bze1b"), Denom: honeyDenom, Amount: "7"}},
	}}
	e := tokenServer(f)
	rec := get(t, e, "/api/v1/token/transfers?limit=1&denom="+url.QueryEscape(honeyDenom))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	page := decode[dto.List[dto.TokenTransfer]](t, rec)
	require.Len(t, page.Items, 1)
	assert.Equal(t, "AB", *page.Items[0].TxHash)
	assert.Equal(t, "5", page.Items[0].Amount)
	assert.Equal(t, "/bze.tradebin.MsgMultiSwap", *page.Items[0].MsgType)
	require.NotNil(t, page.NextCursor)

	rec = get(t, e, "/api/v1/tokens/"+url.PathEscape(honeyDenom)+"/transfers?cursor="+*page.NextCursor)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, &repository.EventKey{Height: 9, TxIndex: 0, Seq: 1}, f.gotBefore)
	page = decode[dto.List[dto.TokenTransfer]](t, rec)
	assert.Nil(t, page.Items[1].TxHash, "a block-level mint")
	assert.Nil(t, page.Items[1].MsgType, "a block-level row has no message")

	assert.Equal(t, http.StatusNotFound, get(t, e, "/api/v1/tokens/ufoo/transfers").Code, "an unknown denom")
	assert.Equal(t, http.StatusBadRequest, get(t, e, "/api/v1/tokens/ubze/transfers?cursor=x").Code)
}

func TestTokenReadFailuresAreInternal(t *testing.T) {
	e := tokenServer(&fakeTokens{err: errors.New("db down")})
	for _, path := range []string{"/api/v1/tokens", "/api/v1/tokens/ubze", "/api/v1/tokens/ubze/events"} {
		rec := get(t, e, path)
		assert.Equal(t, http.StatusInternalServerError, rec.Code, path)
	}
}

func TestTokenHoldersRankAndShareAndPage(t *testing.T) {
	label := &repository.Label{Address: "bze1a", Name: "Burner", Kind: "module"}
	f := &fakeTokens{token: honeyToken(), holders: []repository.TokenHolder{
		{Rank: 1, Address: "bze1a", Balance: "600", Label: label},
		{Rank: 2, Address: "bze1b", Balance: "333"},
		{Rank: 3, Address: "bze1c", Balance: "67"},
	}}
	e := tokenServer(f)

	rec := get(t, e, "/api/v1/tokens/"+url.PathEscape(honeyDenom)+"/holders?limit=2")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, controller.CacheNoStore, rec.Header().Get(echo.HeaderCacheControl))
	assert.Equal(t, 3, f.gotLimit)
	assert.Nil(t, f.gotHolder)
	page := decode[dto.List[dto.TokenHolder]](t, rec)
	require.Len(t, page.Items, 2)
	assert.Equal(t, int64(1), page.Items[0].Rank)
	assert.Equal(t, "60.00000", *page.Items[0].SharePct, "600 of a supply of 1000")
	assert.Equal(t, "Burner", page.Items[0].Label.Name)
	assert.Equal(t, "33.30000", *page.Items[1].SharePct)
	assert.Nil(t, page.Items[1].Label)
	require.NotNil(t, page.NextCursor)

	rec = get(t, e, "/api/v1/token/holders?denom="+url.QueryEscape(honeyDenom)+"&cursor="+*page.NextCursor)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, &repository.HolderKey{Balance: "333", Address: "bze1b", Rank: 2}, f.gotHolder, "the next page goes on counting")

	for _, bad := range []string{"x", dto.EncodeCursor(1), dto.EncodeHolderCursor(repository.TokenHolder{Address: "a", Balance: "-1", Rank: 1}),
		dto.EncodeHolderCursor(repository.TokenHolder{Address: "a", Balance: "1"})} {
		rec := get(t, e, "/api/v1/tokens/"+url.PathEscape(honeyDenom)+"/holders?cursor="+bad)
		assert.Equal(t, http.StatusBadRequest, rec.Code, bad)
	}
	assert.Equal(t, http.StatusNotFound, get(t, e, "/api/v1/tokens/uother/holders").Code)
	assert.Equal(t, http.StatusBadRequest, get(t, e, "/api/v1/tokens/"+url.PathEscape(honeyDenom)+"/holders?limit=0").Code)
}

func TestTokenHoldersWithoutASupplyHaveNoShare(t *testing.T) {
	tok := honeyToken()
	tok.Supply = strp("0")
	f := &fakeTokens{token: tok, holders: []repository.TokenHolder{{Rank: 1, Address: "bze1a", Balance: "5"}}}
	rec := get(t, tokenServer(f), "/api/v1/tokens/"+url.PathEscape(honeyDenom)+"/holders")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Nil(t, decode[dto.List[dto.TokenHolder]](t, rec).Items[0].SharePct)
}

func TestIBCTokensCarryTheirOriginChain(t *testing.T) {
	f := &fakeTokens{tokens: []repository.TokenSummary{
		{Denom: "ibc/AB", Kind: "ibc", OriginChainID: strp("noble-1"), OriginChainName: strp("Noble"), OriginChainLogo: strp("https://x/noble.png")},
		{Denom: "ibc/CD", Kind: "ibc", OriginChainID: strp("unknown-1")},
		{Denom: "ibc/EF", Kind: "ibc"},
	}}
	rec := get(t, tokenServer(f), "/api/v1/tokens?kind=ibc")
	require.Equal(t, http.StatusOK, rec.Code)
	items := decode[dto.List[dto.TokenSummary]](t, rec).Items
	assert.Equal(t, &dto.OriginChain{ChainID: "noble-1", Name: strp("Noble"), LogoURL: strp("https://x/noble.png")}, items[0].OriginChain)
	assert.Equal(t, &dto.OriginChain{ChainID: "unknown-1"}, items[1].OriginChain, "a chain the registry does not know")
	assert.Nil(t, items[2].OriginChain, "the channel's chain is not known yet")
}
