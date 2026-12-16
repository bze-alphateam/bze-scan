//go:build e2e

package e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/dto"
)

const hHist = 25300000

// seedDaoHistoryWithProposals writes DAO 50's history straight into the
// tables:
//   - hHist+1 tx 0: the creation (message stored);
//   - hHist+2 tx 0: proposal 501 settled, its run failed (no change rows);
//   - hHist+3 tx 1: proposal 501 retried and executed, running two changes
//     (seq 4 and 5) in the same message;
//   - hHist+4 tx 0: one message (an authz exec) settling 502 (rejected), 503
//     (executed) and DAO 51's 511, with one change of DAO 50 (seq 7);
//   - hHist+5 block level: proposal 504 expired and an admin change, no
//     stored message.
func seedDaoHistoryWithProposals(t *testing.T, e *syncEnv) {
	t.Helper()
	_, err := e.db.Exec(`INSERT INTO explorer.daos (id, address, type, name, admin) VALUES
		(50, 'bze1hist50', 'static_list', 'History', $1), (51, 'bze1hist51', 'static_list', 'Other', $1)`, daoAdmin)
	require.NoError(t, err)
	_, err = e.db.Exec(`INSERT INTO explorer.dao_proposals (id, dao_id, title, status) VALUES
		(501, 50, 'Retried', 'executed'), (502, 50, 'Rejected', 'rejected'), (503, 50, 'Executed', 'executed'),
		(504, 50, 'Expired', 'expired'), (505, 50, 'Voting', 'voting'), (511, 51, 'Other DAO', 'executed')`)
	require.NoError(t, err)
	_, err = e.db.Exec(`INSERT INTO explorer.dao_proposal_settles (proposal_id, height, tx_index, msg_index, seq, tx_hash,
			time, status, executed, execution_error, expedited_early) VALUES
		(501, $1 + 2, 0, 0, 0, 'S2', '2026-12-01 10:02:00+00', 'execution_failed', false, 'boom', false),
		(501, $1 + 3, 1, 0, 0, 'S3', '2026-12-01 10:03:00+00', 'executed', true, NULL, false),
		(502, $1 + 4, 0, 0, 0, 'S4', '2026-12-01 10:04:00+00', 'rejected', NULL, NULL, false),
		(503, $1 + 4, 0, 0, 0, 'S4', '2026-12-01 10:04:00+00', 'executed', true, NULL, false),
		(511, $1 + 4, 0, 0, 0, 'S4', '2026-12-01 10:04:00+00', 'executed', true, NULL, false),
		(504, $1 + 5, -1, -1, 0, NULL, '2026-12-01 10:05:00+00', 'expired', NULL, NULL, false)`, hHist)
	require.NoError(t, err)
	_, err = e.db.Exec(`INSERT INTO explorer.dao_events (height, tx_index, msg_index, seq, dao_id, type, attrs, tx_hash, time) VALUES
		($1 + 1, 0, 0, 0, 50, 'EventDaoCreated', '{"id":"50"}', 'S1', '2026-12-01 10:01:00+00'),
		($1 + 3, 1, 0, 4, 50, 'EventDaoConfigUpdated', '{"id":"50"}', 'S3', '2026-12-01 10:03:00+00'),
		($1 + 3, 1, 0, 5, 50, 'EventDaoMetadataUpdated', '{"id":"50"}', 'S3', '2026-12-01 10:03:00+00'),
		($1 + 4, 0, 0, 7, 50, 'EventDaoMembersUpdated', '{"id":"50"}', 'S4', '2026-12-01 10:04:00+00'),
		($1 + 5, -1, -1, 2, 50, 'EventAdminChanged', '{"id":"50"}', NULL, '2026-12-01 10:05:00+00')`, hHist)
	require.NoError(t, err)
	_, err = e.db.Exec(`INSERT INTO explorer.messages (height, tx_index, msg_index, type_url, sender, body) VALUES
		($1 + 1, 0, 0, '/bze.dao.MsgCreateDao', 'bze1a', '{"name":"History"}'),
		($1 + 2, 0, 0, '/bze.dao.MsgSettleProposal', 'bze1a', '{"proposal_id":"501"}'),
		($1 + 3, 1, 0, '/bze.dao.MsgSettleProposal', 'bze1a', '{"proposal_id":"501","retry":true}'),
		($1 + 4, 0, 0, '/cosmos.authz.v1beta1.MsgExec', 'bze1a', '{"grantee":"bze1a","msgs":[]}')`, hHist)
	require.NoError(t, err)
}

// wantHistory is DAO 50's history with its proposals, newest first: at one
// key the settles (proposal id descending) come before the changes (seq
// descending).
var wantHistory = []string{
	"settle 504 expired", "EventAdminChanged",
	"settle 503 executed", "settle 502 rejected", "EventDaoMembersUpdated",
	"settle 501 executed", "EventDaoMetadataUpdated", "EventDaoConfigUpdated",
	"settle 501 execution_failed",
	"EventDaoCreated",
}

func historyLabel(t *testing.T, it dto.DaoHistoryItem) string {
	t.Helper()
	if it.Type != "ProposalSettled" {
		return it.Type
	}
	var a struct {
		ProposalID int64  `json:"proposal_id"`
		Status     string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(it.Attrs, &a))
	return fmt.Sprintf("settle %d %s", a.ProposalID, a.Status)
}

func walkHistory(t *testing.T, base, query string, limit int) ([]dto.DaoHistoryItem, []string) {
	t.Helper()
	return walkDaoHistory(t, base, 50, query, limit)
}

// walkDaoHistory reads dao's history page by page through the cursor, limit
// rows at a time.
func walkDaoHistory(t *testing.T, base string, dao int, query string, limit int) ([]dto.DaoHistoryItem, []string) {
	t.Helper()
	var items []dto.DaoHistoryItem
	var labels []string
	cursor := ""
	for range 20 {
		u := fmt.Sprintf("%s/daos/%d/history?%slimit=%d", base, dao, query, limit)
		if cursor != "" {
			u += "&cursor=" + cursor
		}
		l := getOK[dto.List[dto.DaoHistoryItem]](t, u)
		for _, it := range l.Items {
			items = append(items, it)
			labels = append(labels, historyLabel(t, it))
		}
		if l.NextCursor == nil {
			return items, labels
		}
		cursor = *l.NextCursor
	}
	t.Fatal("the walk did not end")
	return nil, nil
}

// Without include the history is the events only, with the event count as
// total and no message or proposal_id keys.
func TestDaoHistoryWithoutIncludeHoldsTheEventsOnly(t *testing.T) {
	e := newSyncEnv(t)
	seedDaoHistoryWithProposals(t, e)
	base := e.serveAPI(t)

	r := fetch(t, base+"/daos/50/history")
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	assert.NotContains(t, string(r.body), `"message"`)
	assert.NotContains(t, string(r.body), `"proposal_id"`)
	assert.NotContains(t, string(r.body), `ProposalSettled`)
	l := into[dto.List[dto.DaoEvent]](t, r)
	var types []string
	for _, ev := range l.Items {
		types = append(types, ev.Type)
	}
	assert.Equal(t, []string{"EventAdminChanged", "EventDaoMembersUpdated", "EventDaoMetadataUpdated",
		"EventDaoConfigUpdated", "EventDaoCreated"}, types)
	p := getOK[dto.PagedList[dto.DaoEvent]](t, base+"/daos/50/history?page=1")
	require.NotNil(t, p.Total)
	assert.Equal(t, int64(5), *p.Total)
}

// include=proposals merges the settles (the retry included) in the pinned
// order, whatever the page size: the cursor's kind and proposal tie-break
// splits the three settles of one message across page boundaries.
func TestDaoHistoryIncludeProposalsMergesTheSettles(t *testing.T) {
	e := newSyncEnv(t)
	seedDaoHistoryWithProposals(t, e)
	base := e.serveAPI(t)

	for _, limit := range []int{1, 2, 3, 100} {
		_, labels := walkHistory(t, base, "include=proposals&", limit)
		assert.Equal(t, wantHistory, labels, "limit %d", limit)
	}
	items, _ := walkHistory(t, base, "include=proposals&", 100)
	require.Len(t, items, len(wantHistory))

	pid := func(i int) any {
		if items[i].ProposalID == nil {
			return nil
		}
		return *items[i].ProposalID
	}
	// One settle at the key: the rows there name it.
	assert.Equal(t, int64(504), pid(0))
	assert.Equal(t, int64(504), pid(1), "the block-level change shares its key with one settle")
	assert.Equal(t, int64(501), pid(5))
	assert.Equal(t, int64(501), pid(6))
	assert.Equal(t, int64(501), pid(7))
	assert.Equal(t, int64(501), pid(8))
	// Two settles of the DAO in one message (another DAO's third not counted): none.
	assert.Nil(t, pid(2))
	assert.Nil(t, pid(3))
	assert.Nil(t, pid(4))
	// No settle: none.
	assert.Nil(t, pid(9))

	// The stored body at the row's own key; none at block level.
	assert.JSONEq(t, `null`, string(items[0].Message))
	assert.JSONEq(t, `null`, string(items[1].Message))
	assert.JSONEq(t, `{"grantee":"bze1a","msgs":[]}`, string(items[4].Message))
	assert.JSONEq(t, `{"proposal_id":"501","retry":true}`, string(items[5].Message))
	assert.JSONEq(t, `{"proposal_id":"501","retry":true}`, string(items[7].Message))
	assert.JSONEq(t, `{"name":"History"}`, string(items[9].Message))

	// The settle attrs carry the run's outcome.
	assert.JSONEq(t, `{"proposal_id":501,"status":"execution_failed","executed":false,"execution_error":"boom"}`,
		string(items[8].Attrs))
	assert.JSONEq(t, `{"proposal_id":502,"status":"rejected","executed":null,"execution_error":null}`,
		string(items[3].Attrs))
	assert.Nil(t, items[0].TxHash)
	assert.Equal(t, "S4", *items[2].TxHash)

	// Null fields are present, never missing.
	r := fetch(t, base+"/daos/50/history?include=proposals&limit=1")
	require.Equal(t, http.StatusOK, r.status)
	assert.Contains(t, string(r.body), `"message":null`)
	assert.Contains(t, string(r.body), `"proposal_id":504`)
}

// Numbered pages with include=proposals: the walk's rows in its order, the
// offset applied after the merge, total = events + settles.
func TestDaoHistoryIncludeProposalsInNumberedPages(t *testing.T) {
	e := newSyncEnv(t)
	seedDaoHistoryWithProposals(t, e)
	base := e.serveAPI(t)

	var labels []string
	for n := 1; n <= 4; n++ {
		l := getOK[dto.PagedList[dto.DaoHistoryItem]](t,
			fmt.Sprintf("%s/daos/50/history?include=proposals&page=%d&limit=3", base, n))
		require.NotNil(t, l.Total)
		assert.Equal(t, int64(10), *l.Total, "5 events + 5 settles")
		assert.Nil(t, l.NextCursor)
		for _, it := range l.Items {
			labels = append(labels, historyLabel(t, it))
		}
	}
	assert.Equal(t, wantHistory, labels)
	past := getOK[dto.PagedList[dto.DaoHistoryItem]](t, base+"/daos/50/history?include=proposals&page=5&limit=3")
	assert.Empty(t, past.Items)
	require.NotNil(t, past.Total)
	assert.Equal(t, int64(10), *past.Total)
}

// A cursor of the plain history keeps working with include=proposals: it is
// the position of that change row, so the settles above it stay behind.
func TestDaoHistoryIncludeProposalsTakesAPlainCursor(t *testing.T) {
	e := newSyncEnv(t)
	seedDaoHistoryWithProposals(t, e)
	base := e.serveAPI(t)

	plain := getOK[dto.List[dto.DaoEvent]](t, base+"/daos/50/history?limit=1")
	require.NotNil(t, plain.NextCursor)
	require.Equal(t, "EventAdminChanged", plain.Items[0].Type)
	l := getOK[dto.List[dto.DaoHistoryItem]](t, base+"/daos/50/history?include=proposals&limit=2&cursor="+*plain.NextCursor)
	var labels []string
	for _, it := range l.Items {
		labels = append(labels, historyLabel(t, it))
	}
	assert.Equal(t, wantHistory[2:4], labels)

	assert.Equal(t, http.StatusBadRequest, fetch(t, base+"/daos/50/history?include=all").status)
	assert.Equal(t, http.StatusNotFound, fetch(t, base+"/daos/99/history?include=proposals").status)
}

const hScope = hHist + 10

// seedCrossDaoSettles writes settles and changes of DAOs 60 and 61 that share
// keys:
//   - hScope block level: DAO 60's 601 and DAO 61's 611 settle, with one
//     block-level change of each DAO;
//   - hScope+1 block level: DAO 60's 602 and 603 settle, with one change of
//     DAO 60;
//   - hScope+2 tx 0: DAO 61's 612 settles, and DAO 60 changes in the same
//     message.
func seedCrossDaoSettles(t *testing.T, e *syncEnv) {
	t.Helper()
	_, err := e.db.Exec(`INSERT INTO explorer.daos (id, address, type, name, admin) VALUES
		(60, 'bze1scope60', 'static_list', 'Sixty', $1), (61, 'bze1scope61', 'static_list', 'Sixty-one', $1)`, daoAdmin)
	require.NoError(t, err)
	_, err = e.db.Exec(`INSERT INTO explorer.dao_proposals (id, dao_id, title, status) VALUES
		(601, 60, 'A', 'executed'), (602, 60, 'B', 'executed'), (603, 60, 'C', 'executed'),
		(611, 61, 'D', 'executed'), (612, 61, 'E', 'executed')`)
	require.NoError(t, err)
	_, err = e.db.Exec(`INSERT INTO explorer.dao_proposal_settles (proposal_id, height, tx_index, msg_index, seq, tx_hash,
			time, status, executed, execution_error, expedited_early) VALUES
		(601, $1, -1, -1, 0, NULL, '2026-12-02 10:00:00+00', 'executed', true, NULL, false),
		(611, $1, -1, -1, 0, NULL, '2026-12-02 10:00:00+00', 'executed', true, NULL, false),
		(602, $1 + 1, -1, -1, 0, NULL, '2026-12-02 10:01:00+00', 'executed', true, NULL, false),
		(603, $1 + 1, -1, -1, 0, NULL, '2026-12-02 10:01:00+00', 'executed', true, NULL, false),
		(612, $1 + 2, 0, 0, 0, 'X2', '2026-12-02 10:02:00+00', 'executed', true, NULL, false)`, hScope)
	require.NoError(t, err)
	_, err = e.db.Exec(`INSERT INTO explorer.dao_events (height, tx_index, msg_index, seq, dao_id, type, attrs, tx_hash, time) VALUES
		($1, -1, -1, 3, 60, 'EventDaoConfigUpdated', '{"id":"60"}', NULL, '2026-12-02 10:00:00+00'),
		($1, -1, -1, 6, 61, 'EventDaoConfigUpdated', '{"id":"61"}', NULL, '2026-12-02 10:00:00+00'),
		($1 + 1, -1, -1, 2, 60, 'EventDaoMetadataUpdated', '{"id":"60"}', NULL, '2026-12-02 10:01:00+00'),
		($1 + 2, 0, 0, 4, 60, 'EventDaoMembersUpdated', '{"id":"60"}', 'X2', '2026-12-02 10:02:00+00')`, hScope)
	require.NoError(t, err)
}

// historyProposalIDs maps each row's label to its top-level proposal_id (0 for null).
func historyProposalIDs(t *testing.T, base string, dao int) map[string]int64 {
	t.Helper()
	l := getOK[dto.List[dto.DaoHistoryItem]](t, fmt.Sprintf("%s/daos/%d/history?include=proposals&limit=100", base, dao))
	out := map[string]int64{}
	for _, it := range l.Items {
		key := fmt.Sprintf("%d %s", it.Height-hScope, historyLabel(t, it))
		require.NotContains(t, out, key)
		out[key] = 0
		if it.ProposalID != nil {
			out[key] = *it.ProposalID
		}
	}
	return out
}

// proposal_id counts only the settles of the DAO's own proposals: another
// DAO's settle at the same key, block level or in one message, never names
// a proposal on this DAO's rows, and two own settles at a key name none.
func TestDaoHistoryProposalIDCountsOnlyTheDaosOwnSettles(t *testing.T) {
	e := newSyncEnv(t)
	seedCrossDaoSettles(t, e)
	base := e.serveAPI(t)

	assert.Equal(t, map[string]int64{
		"2 EventDaoMembersUpdated":  0, // DAO 61's lone settle in the message is not DAO 60's
		"1 settle 603 executed":     0, // two own settles in the block
		"1 settle 602 executed":     0,
		"1 EventDaoMetadataUpdated": 0,
		"0 settle 601 executed":     601, // DAO 61's 611 in the same block is not counted
		"0 EventDaoConfigUpdated":   601,
	}, historyProposalIDs(t, base, 60))
	assert.Equal(t, map[string]int64{
		"2 settle 612 executed":   612,
		"0 settle 611 executed":   611,
		"0 EventDaoConfigUpdated": 611,
	}, historyProposalIDs(t, base, 61))
}

const hEdge = hHist + 20

// seedSettleEdges writes DAO 70's history around two settles the other
// seeds leave out:
//   - hEdge tx 0: the creation;
//   - hEdge tx 1: one message settling proposal 703 of DAO 70 and 797, a
//     proposal indexed without its DAO (dao_id NULL);
//   - hEdge+1 tx 0: one message (an authz exec) settling proposal 701 twice:
//     the run failed (seq 0), then the retry executed (seq 1) and ran one
//     change (seq 6). The same message settles 799, a proposal indexed
//     without its DAO (dao_id NULL);
//   - hEdge+2 block level: proposal 702 expires, alone for DAO 70, and 798,
//     another proposal without a DAO, settles in the same block.
func seedSettleEdges(t *testing.T, e *syncEnv) {
	t.Helper()
	_, err := e.db.Exec(`INSERT INTO explorer.daos (id, address, type, name, admin) VALUES
		(70, 'bze1edge70', 'static_list', 'Edges', $1)`, daoAdmin)
	require.NoError(t, err)
	_, err = e.db.Exec(`INSERT INTO explorer.dao_proposals (id, dao_id, title, status) VALUES
		(701, 70, 'Twice', 'executed'), (702, 70, 'Expired', 'expired'), (703, 70, 'Alone', 'executed'),
		(797, NULL, 'No DAO, with 703', 'executed'), (798, NULL, 'No DAO, block', 'executed'), (799, NULL, 'No DAO, message', 'executed')`)
	require.NoError(t, err)
	_, err = e.db.Exec(`INSERT INTO explorer.dao_proposal_settles (proposal_id, height, tx_index, msg_index, seq, tx_hash,
			time, status, executed, execution_error, expedited_early) VALUES
		(703, $1, 1, 0, 0, 'E0b', '2026-12-03 10:00:00+00', 'executed', true, NULL, false),
		(797, $1, 1, 0, 0, 'E0b', '2026-12-03 10:00:00+00', 'executed', true, NULL, false),
		(701, $1 + 1, 0, 0, 0, 'E1', '2026-12-03 10:01:00+00', 'execution_failed', false, 'boom', false),
		(701, $1 + 1, 0, 0, 1, 'E1', '2026-12-03 10:01:00+00', 'executed', true, NULL, false),
		(799, $1 + 1, 0, 0, 0, 'E1', '2026-12-03 10:01:00+00', 'executed', true, NULL, false),
		(702, $1 + 2, -1, -1, 0, NULL, '2026-12-03 10:02:00+00', 'expired', NULL, NULL, false),
		(798, $1 + 2, -1, -1, 0, NULL, '2026-12-03 10:02:00+00', 'executed', true, NULL, false)`, hEdge)
	require.NoError(t, err)
	_, err = e.db.Exec(`INSERT INTO explorer.dao_events (height, tx_index, msg_index, seq, dao_id, type, attrs, tx_hash, time) VALUES
		($1, 0, 0, 0, 70, 'EventDaoCreated', '{"id":"70"}', 'E0', '2026-12-03 10:00:00+00'),
		($1 + 1, 0, 0, 6, 70, 'EventDaoConfigUpdated', '{"id":"70"}', 'E1', '2026-12-03 10:01:00+00')`, hEdge)
	require.NoError(t, err)
	_, err = e.db.Exec(`INSERT INTO explorer.messages (height, tx_index, msg_index, type_url, sender, body) VALUES
		($1, 0, 0, '/bze.dao.MsgCreateDao', 'bze1a', '{"name":"Edges"}'),
		($1, 1, 0, '/cosmos.authz.v1beta1.MsgExec', 'bze1a', '{"grantee":"bze1b","msgs":[]}'),
		($1 + 1, 0, 0, '/cosmos.authz.v1beta1.MsgExec', 'bze1a', '{"grantee":"bze1a","msgs":[]}')`, hEdge)
	require.NoError(t, err)
}

// wantEdges is DAO 70's history with its proposals, newest first. The two
// settles of 701 in one message keep their order by seq (the later one
// first); the settles of the proposals without a DAO are not in it.
var wantEdges = []string{
	"settle 702 expired",
	"settle 701 executed", "settle 701 execution_failed", "EventDaoConfigUpdated",
	"settle 703 executed", "EventDaoCreated",
}

// One proposal settled twice in one message: both settles are rows, the
// later one (seq 1) above the earlier (seq 0), whatever the page size. A page
// boundary between them does not lose or repeat one: the cursor carries the
// settle's seq.
func TestDaoHistoryKeepsTwoSettlesOfOneProposalInOneMessage(t *testing.T) {
	e := newSyncEnv(t)
	seedSettleEdges(t, e)
	base := e.serveAPI(t)

	for _, limit := range []int{1, 2, 3, 100} {
		_, labels := walkDaoHistory(t, base, 70, "include=proposals&", limit)
		assert.Equal(t, wantEdges, labels, "limit %d", limit)
	}

	// The boundary right between the two settles: the first page ends on
	// seq 1, the next one starts on seq 0.
	first := getOK[dto.List[dto.DaoHistoryItem]](t, base+"/daos/70/history?include=proposals&limit=2")
	require.Len(t, first.Items, 2)
	require.NotNil(t, first.NextCursor)
	assert.JSONEq(t, `{"proposal_id":701,"status":"executed","executed":true,"execution_error":null}`,
		string(first.Items[1].Attrs))
	next := getOK[dto.List[dto.DaoHistoryItem]](t, base+"/daos/70/history?include=proposals&limit=2&cursor="+*first.NextCursor)
	require.Len(t, next.Items, 2)
	assert.JSONEq(t, `{"proposal_id":701,"status":"execution_failed","executed":false,"execution_error":"boom"}`,
		string(next.Items[0].Attrs))
	assert.Equal(t, "EventDaoConfigUpdated", next.Items[1].Type)

	// Numbered pages give the same rows in the same order; total counts both settles.
	var labels []string
	for n := 1; n <= 3; n++ {
		l := getOK[dto.PagedList[dto.DaoHistoryItem]](t,
			fmt.Sprintf("%s/daos/70/history?include=proposals&page=%d&limit=2", base, n))
		require.NotNil(t, l.Total)
		assert.Equal(t, int64(6), *l.Total, "2 events + 4 settles of the DAO's own proposals")
		for _, it := range l.Items {
			labels = append(labels, historyLabel(t, it))
		}
	}
	assert.Equal(t, wantEdges, labels)

	// The rows of that message share its stored body. Two settle rows sit
	// at the key, so the top-level proposal_id names none (it is set only
	// for exactly one settle row there).
	items, _ := walkDaoHistory(t, base, 70, "include=proposals&", 100)
	require.Len(t, items, len(wantEdges))
	for i := 1; i <= 3; i++ {
		assert.JSONEq(t, `{"grantee":"bze1a","msgs":[]}`, string(items[i].Message), "row %d", i)
		assert.Nil(t, items[i].ProposalID, "row %d", i)
		assert.Equal(t, "E1", *items[i].TxHash, "row %d", i)
	}
}

// A settle of a proposal indexed without its DAO (dao_id NULL) belongs to no
// DAO's history: it is not a row, not in the total, and it does not count
// when the rows at its key look for their one settle.
func TestDaoHistoryLeavesOutSettlesOfProposalsWithoutADao(t *testing.T) {
	e := newSyncEnv(t)
	seedSettleEdges(t, e)
	base := e.serveAPI(t)

	items, labels := walkDaoHistory(t, base, 70, "include=proposals&", 100)
	assert.Equal(t, wantEdges, labels)
	require.Len(t, items, len(wantEdges))
	// 702 expired in the block where 798 (no DAO) settled: still the one
	// settle of DAO 70 at that key, so the row names it.
	require.NotNil(t, items[0].ProposalID)
	assert.Equal(t, int64(702), *items[0].ProposalID)
	// 703 settled in the message that also settled 797 (no DAO): 703 is the
	// one settle of DAO 70 in it, so the row names it and carries that
	// message's body.
	require.NotNil(t, items[4].ProposalID)
	assert.Equal(t, int64(703), *items[4].ProposalID)
	assert.JSONEq(t, `{"grantee":"bze1b","msgs":[]}`, string(items[4].Message))
	// The creation, in the other transaction of that block, is no settle's row.
	assert.Nil(t, items[5].ProposalID)

	p := getOK[dto.PagedList[dto.DaoHistoryItem]](t, base+"/daos/70/history?include=proposals&page=1")
	require.NotNil(t, p.Total)
	assert.Equal(t, int64(6), *p.Total, "2 events + 4 own settles; 797, 798 and 799 are not counted")
}
