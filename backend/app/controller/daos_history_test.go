package controller_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/dto"
	"github.com/bze-alphateam/bze-scan/backend/app/repository"
)

func historyRows() []repository.DaoHistoryRow {
	hash := "AB"
	one := int64(7)
	return []repository.DaoHistoryRow{
		{DaoEvent: repository.DaoEvent{Height: 90, TxIndex: 1, MsgIndex: 0, Seq: 0, Type: "ProposalSettled",
			Attrs: []byte(`{"proposal_id":7,"status":"executed","executed":true,"execution_error":null}`), TxHash: &hash,
			Time: time.Unix(9, 0)}, Settle: true, SettleProposalID: 7, Message: []byte(`{"proposal_id":"7"}`), ProposalID: &one},
		{DaoEvent: repository.DaoEvent{Height: 90, TxIndex: 1, MsgIndex: 0, Seq: 2, Type: "EventDaoConfigUpdated",
			Attrs: []byte(`{"id":"2"}`), TxHash: &hash, Time: time.Unix(9, 0)}, Message: []byte(`{"proposal_id":"7"}`),
			ProposalID: &one},
		{DaoEvent: repository.DaoEvent{Height: 80, TxIndex: -1, MsgIndex: -1, Seq: 3, Type: "EventAdminChanged",
			Attrs: []byte(`{"id":"2"}`), Time: time.Unix(8, 0)}},
	}
}

// Without include the history answers as before: the events only, no
// message or proposal_id keys, the plain cursor.
func TestDaoHistoryWithoutIncludeIsUnchanged(t *testing.T) {
	f := &fakeDaos{daos: []repository.Dao{indexedDao(2, "Stakers", "stake")}, history: historyRows(),
		events: []repository.DaoEvent{
			{Height: 90, TxIndex: 1, Seq: 2, Type: "EventDaoConfigUpdated", Attrs: []byte(`{}`), Time: time.Unix(9, 0)},
			{Height: 80, TxIndex: -1, MsgIndex: -1, Seq: 3, Type: "EventAdminChanged", Attrs: []byte(`{}`), Time: time.Unix(8, 0)},
		}}
	e := daoServer(f, nil, nil)
	for _, path := range []string{"/api/v1/daos/2/history?limit=1", "/api/v1/daos/2/history?limit=1&include="} {
		rec := get(t, e, path)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.NotContains(t, rec.Body.String(), `"message"`, path)
		assert.NotContains(t, rec.Body.String(), `"proposal_id"`, path)
		page := decode[dto.List[dto.DaoEvent]](t, rec)
		require.NotNil(t, page.NextCursor)
		assert.Equal(t, dto.EncodeDaoEventCursor(repository.DaoEventKey{Height: 90, TxIndex: 1, Seq: 2}), *page.NextCursor)
	}
	assert.Zero(t, f.historyCalls)
	assert.Zero(t, f.historyPageCalls)

	// A cursor of the history with proposals is not one of the plain history.
	cursor := dto.EncodeDaoHistoryCursor(repository.DaoHistoryKey{Height: 90, TxIndex: 1, Settle: true, ProposalID: 7})
	assert.Equal(t, http.StatusBadRequest, get(t, e, "/api/v1/daos/2/history?cursor="+cursor).Code)
}

func TestDaoHistoryIncludeProposalsMergesTheSettles(t *testing.T) {
	f := &fakeDaos{daos: []repository.Dao{indexedDao(2, "Stakers", "stake")}, history: historyRows()}
	e := daoServer(f, nil, nil)
	rec := get(t, e, "/api/v1/daos/2/history?include=proposals&limit=1")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 1, f.historyCalls)
	assert.Equal(t, 2, f.gotLimit, "one extra row tells whether a next page exists")
	assert.Nil(t, f.historyKey)
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.NotContains(t, rec.Body.String(), `"total"`)

	var raw struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
	require.Len(t, raw.Items, 1)
	assert.JSONEq(t, `"ProposalSettled"`, string(raw.Items[0]["type"]))
	assert.JSONEq(t, `{"proposal_id":7,"status":"executed","executed":true,"execution_error":null}`,
		string(raw.Items[0]["attrs"]))
	assert.JSONEq(t, `{"proposal_id":"7"}`, string(raw.Items[0]["message"]))
	assert.JSONEq(t, `7`, string(raw.Items[0]["proposal_id"]))

	page := decode[dto.List[dto.DaoHistoryItem]](t, rec)
	require.NotNil(t, page.NextCursor)
	rec = get(t, e, "/api/v1/daos/2/history?include=proposals&cursor="+*page.NextCursor)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, &repository.DaoHistoryKey{Height: 90, TxIndex: 1, MsgIndex: 0, Settle: true, ProposalID: 7, Seq: 0},
		f.historyKey, "the cursor carries the settle's kind and proposal")

	// The block-level row without a stored message or a settle answers both
	// fields as null, never missing.
	rec = get(t, e, "/api/v1/daos/2/history?include=proposals")
	require.Equal(t, http.StatusOK, rec.Code)
	var all struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &all))
	require.Len(t, all.Items, 3)
	assert.JSONEq(t, `null`, string(all.Items[2]["message"]))
	assert.JSONEq(t, `null`, string(all.Items[2]["proposal_id"]))
	assert.JSONEq(t, `null`, string(all.Items[2]["tx_hash"]))
}

// A cursor of the plain history still pages the history with proposals: it
// is the key of that change row.
func TestDaoHistoryIncludeProposalsTakesAnOldCursor(t *testing.T) {
	f := &fakeDaos{daos: []repository.Dao{indexedDao(2, "Stakers", "stake")}, history: historyRows()}
	e := daoServer(f, nil, nil)
	old := dto.EncodeDaoEventCursor(repository.DaoEventKey{Height: 80, TxIndex: -1, MsgIndex: -1, Seq: 3})
	rec := get(t, e, "/api/v1/daos/2/history?include=proposals&cursor="+old)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, &repository.DaoHistoryKey{Height: 80, TxIndex: -1, MsgIndex: -1, Seq: 3}, f.historyKey)
}

func TestDaoHistoryIncludeProposalsInNumberedPages(t *testing.T) {
	f := &fakeDaos{daos: []repository.Dao{indexedDao(2, "Stakers", "stake")}, history: historyRows(), historyTotal: 9,
		eventsTotal: 4}
	rec := get(t, daoServer(f, nil, nil), "/api/v1/daos/2/history?include=proposals&page=2&limit=2")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 1, f.historyPageCalls)
	assert.Zero(t, f.eventPageCalls)
	assert.Equal(t, int64(2), f.gotOffset)
	assert.Equal(t, 2, f.gotLimit)
	page := decode[dto.PagedList[dto.DaoHistoryItem]](t, rec)
	require.Len(t, page.Items, 2)
	require.NotNil(t, page.Total)
	assert.Equal(t, int64(9), *page.Total, "the events and the settles")
	assert.Nil(t, page.NextCursor)
}

func TestDaoHistoryIncludeBadRequestsAndUnknownDao(t *testing.T) {
	e := daoServer(&fakeDaos{daos: []repository.Dao{indexedDao(2, "Stakers", "stake")}}, nil, nil)
	for _, q := range []string{"include=votes", "include=Proposals", "include=proposals&cursor=!!",
		"include=proposals&page=0", "include=proposals&page=1&cursor=" + dto.EncodeDaoEventCursor(repository.DaoEventKey{Height: 8})} {
		assert.Equal(t, http.StatusBadRequest, get(t, e, "/api/v1/daos/2/history?"+q).Code, q)
	}
	assert.Equal(t, http.StatusNotFound, get(t, e, "/api/v1/daos/9/history?include=proposals").Code)
}

func TestDaoHistoryCursorRoundTripsAndRejectsBadKinds(t *testing.T) {
	for _, k := range []repository.DaoHistoryKey{
		{Height: 90, TxIndex: -1, MsgIndex: -1, Settle: true, ProposalID: 12, Seq: 1},
		{Height: 90, TxIndex: 3, MsgIndex: 2, Seq: 5},
	} {
		back, err := dto.DecodeDaoHistoryCursor(dto.EncodeDaoHistoryCursor(k))
		require.NoError(t, err)
		assert.Equal(t, &k, back)
	}
	old, err := dto.DecodeDaoHistoryCursor(dto.EncodeDaoEventCursor(repository.DaoEventKey{Height: 7, TxIndex: -1, MsgIndex: -1, Seq: 4}))
	require.NoError(t, err)
	assert.Equal(t, &repository.DaoHistoryKey{Height: 7, TxIndex: -1, MsgIndex: -1, Seq: 4}, old)

	for _, bad := range []string{
		dto.EncodeCursor(90, 1, 1, 2, 0, 0), // unknown kind
		dto.EncodeCursor(90, 1, 1, 0, 7, 0), // a change row has no proposal
		dto.EncodeCursor(90, 1, 1, 1, 7),    // five keys
		"!!",
	} {
		_, err := dto.DecodeDaoHistoryCursor(bad)
		assert.ErrorIs(t, err, dto.ErrInvalidCursor, bad)
	}
}
