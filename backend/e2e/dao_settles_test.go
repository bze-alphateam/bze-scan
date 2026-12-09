//go:build e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	daotypes "github.com/bze-alphateam/bze/x/dao/types"

	"github.com/bze-alphateam/bze-scan/backend/internal/node"
	"github.com/bze-alphateam/bze-scan/backend/internal/transform"
	"github.com/bze-alphateam/bze-scan/backend/internal/writer"
)

const settlesH = int64(25_800_000) // 09:00:00 in daoTxBlock's clock

// settleScenario: proposal 60 fails (early) then its retry executes;
// proposal 61 fails then expires; one message settles 62 (rejected) and 63
// (executed); governance settles 64 at block level; 65 is cancelled.
func settleScenario(t *testing.T) []*transform.Entities {
	t.Helper()
	settle := func(id uint64) []sdk.Msg {
		return []sdk.Msg{&daotypes.MsgSettleProposal{Sender: daoAdmin, ProposalId: id}}
	}
	h := settlesH
	return []*transform.Entities{
		daoTxBlock(t, h, settle(60), [][]node.Event{daoSettledEvents("60", "EXECUTION_FAILED", "9", "10", boolPtr(false), true)}),
		daoTxBlock(t, h+1, settle(60), [][]node.Event{daoSettledEvents("60", "EXECUTED", "9", "10", boolPtr(true), false)}),
		daoTxBlock(t, h+2, settle(61), [][]node.Event{daoSettledEvents("61", "EXECUTION_FAILED", "9", "10", boolPtr(false), false)}),
		daoTxBlock(t, h+3, settle(61), [][]node.Event{daoSettledEvents("61", "EXPIRED", "9", "10", nil, false)}),
		daoTxBlock(t, h+4, settle(62), [][]node.Event{append(daoSettledEvents("62", "REJECTED", "1", "10", nil, false),
			daoSettledEvents("63", "EXECUTED", "9", "10", boolPtr(true), false)...)}),
		daoTxBlock(t, h+5, nil, nil, daoSettledEvents("64", "REJECTED", "0", "1", nil, false)...),
		daoTxBlock(t, h+6, []sdk.Msg{&daotypes.MsgCancelProposal{Proposer: daoAdmin, ProposalId: 65}},
			[][]node.Event{{daoEvent("bze.dao.EventProposalCancelled", "0", "id", "65")}}),
	}
}

// wantSettleRows are the stored rows of settleScenario, sorted as
// queryStrings sorts them.
func wantSettleRows() []string {
	h := settlesH
	out := []string{
		fmt.Sprintf("60 %d 0 0 0 execution_failed 0 insufficient funds 1 0", h),
		fmt.Sprintf("60 %d 0 0 0 executed 1 - 0 0", h+1),
		fmt.Sprintf("61 %d 0 0 0 execution_failed 0 insufficient funds 0 0", h+2),
		fmt.Sprintf("61 %d 0 0 0 expired - - 0 0", h+3),
		fmt.Sprintf("62 %d 0 0 0 rejected - - 0 0", h+4),
		fmt.Sprintf("63 %d 0 0 0 executed 1 - 0 0", h+4),
		fmt.Sprintf("64 %d -1 -1 0 rejected - - 0 1", h+5),
	}
	sort.Strings(out)
	return out
}

func (e *syncEnv) settleRows(t *testing.T) []string {
	t.Helper()
	return queryStrings(t, e.db, `SELECT concat_ws(' ', proposal_id, height, tx_index, msg_index, seq, status,
		COALESCE(executed::int::text, '-'), COALESCE(execution_error, '-'), expedited_early::int, (tx_hash IS NULL)::int)
		FROM explorer.dao_proposal_settles`)
}

// Every settle is stored, whatever the order the blocks arrive in, once
// however often they are reindexed; dao_proposals keeps its latest-settle
// columns; GET /api/v1/dao-proposals/{id} lists the settles oldest first.
func TestDaoProposalSettlesAreStoredAndServed(t *testing.T) {
	e := newSyncEnv(t)
	pool := daoPool(t, e)
	blocks := settleScenario(t)
	for i := len(blocks) - 1; i >= 0; i-- { // the backfill walks down
		writeDaoBlocks(t, pool, blocks[i])
	}
	assert.Equal(t, wantSettleRows(), e.settleRows(t), "newest first, one flush each")

	require.NoError(t, writer.NewBatchWriter(pool).Write(context.Background(), blocks, writer.ModeUpdate))
	require.NoError(t, writer.NewBatchWriter(pool).Write(context.Background(), blocks[1:3], writer.ModeUpdate))
	assert.Equal(t, wantSettleRows(), e.settleRows(t), "a reindex adds no row")

	assert.Equal(t, []string{
		fmt.Sprintf("60 executed %d 1", settlesH+1),
		fmt.Sprintf("61 expired %d 0 insufficient funds", settlesH+3),
		fmt.Sprintf("65 cancelled %d", settlesH+6),
	}, queryStrings(t, e.db, `SELECT concat_ws(' ', id, status, COALESCE(settled_height, cancelled_height), executed::int,
		execution_error) FROM explorer.dao_proposals WHERE id IN (60, 61, 65)`), "the latest-settle columns are unchanged")

	hash := func(h int64) string {
		rows := queryStrings(t, e.db, `SELECT hash FROM explorer.transactions WHERE height = $1`, h)
		require.Len(t, rows, 1)
		return rows[0]
	}
	base := e.serveAPI(t)
	settles := func(id int) string {
		r := fetch(t, fmt.Sprintf("%s/dao-proposals/%d", base, id))
		require.Equal(t, http.StatusOK, r.status, string(r.body))
		var body struct {
			Settles json.RawMessage `json:"settles"`
		}
		require.NoError(t, json.Unmarshal(r.body, &body))
		return string(body.Settles)
	}
	assert.JSONEq(t, fmt.Sprintf(`[
		{"height":%d,"tx_hash":%q,"time":"2026-12-01T09:00:00Z","status":"execution_failed","executed":false,
		 "execution_error":"insufficient funds","expedited_early":true},
		{"height":%d,"tx_hash":%q,"time":"2026-12-01T09:00:01Z","status":"executed","executed":true,
		 "execution_error":null,"expedited_early":false}
	]`, settlesH, hash(settlesH), settlesH+1, hash(settlesH+1)), settles(60), "a failed settle, then the retry")
	assert.JSONEq(t, fmt.Sprintf(`[
		{"height":%d,"tx_hash":%q,"time":"2026-12-01T09:00:02Z","status":"execution_failed","executed":false,
		 "execution_error":"insufficient funds","expedited_early":false},
		{"height":%d,"tx_hash":%q,"time":"2026-12-01T09:00:03Z","status":"expired","executed":null,
		 "execution_error":null,"expedited_early":false}
	]`, settlesH+2, hash(settlesH+2), settlesH+3, hash(settlesH+3)), settles(61), "a failed settle, then the expiry")
	assert.JSONEq(t, fmt.Sprintf(`[{"height":%d,"tx_hash":null,"time":"2026-12-01T09:00:05Z","status":"rejected",
		"executed":null,"execution_error":null,"expedited_early":false}]`, settlesH+5), settles(64), "block level")
	assert.JSONEq(t, `[]`, settles(65), "a cancel is no settle")

	list := fetch(t, base+"/dao-proposals")
	require.Equal(t, http.StatusOK, list.status, string(list.body))
	assert.NotContains(t, string(list.body), `"settles"`, "the lists do not change")
}

// Migration 000039 rebuilds the settles indexed before it from the stored
// events, to the rows the writer writes; its down migration drops the table
// and leaves dao_proposals alone.
func TestMigrationDaoProposalSettlesBackfill(t *testing.T) {
	e := newSyncEnv(t)
	pool := daoPool(t, e)
	writeDaoBlocks(t, pool, settleScenario(t)...)
	written := e.settleRows(t)
	require.Equal(t, wantSettleRows(), written)
	full := func() []string {
		return queryStrings(t, e.db, `SELECT concat_ws(' ', proposal_id, height, tx_index, msg_index, seq,
			COALESCE(tx_hash, '-'), to_char(time AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS')) FROM explorer.dao_proposal_settles`)
	}
	writtenFull := full()
	proposals := e.daoProposalRows(t)

	_, err := openMigrator(t, e.url).Down(stepsBefore(t, 39))
	require.NoError(t, err)
	assert.NotContains(t, tablesIn(t, e.db, "explorer"), "dao_proposal_settles")
	assert.Equal(t, proposals, e.daoProposalRows(t), "dao_proposals untouched")

	migrateUp(t, e.url)
	assert.Equal(t, written, e.settleRows(t), "the backfill gives the writer's rows")
	assert.Equal(t, writtenFull, full(), "with the same hashes and times")

	// The writer then upserts over the backfilled rows: no new row.
	require.NoError(t, writer.NewBatchWriter(pool).Write(context.Background(), settleScenario(t), writer.ModeUpdate))
	assert.Equal(t, written, e.settleRows(t))
}

// rebackfill writes blocks through the writer, then takes migration 000039
// down and up again and requires the backfill to rebuild the same rows,
// hashes and times included. It returns the rows.
func rebackfill(t *testing.T, blocks []*transform.Entities) []string {
	t.Helper()
	e := newSyncEnv(t)
	writeDaoBlocks(t, daoPool(t, e), blocks...)
	full := func() []string {
		return queryStrings(t, e.db, `SELECT concat_ws(' ', proposal_id, height, tx_index, msg_index, seq, status,
			COALESCE(executed::int::text, '-'), COALESCE(execution_error, '-'), expedited_early::int, COALESCE(tx_hash, '-'),
			to_char(time AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS')) FROM explorer.dao_proposal_settles`)
	}
	written := full()
	_, err := openMigrator(t, e.url).Down(stepsBefore(t, 39))
	require.NoError(t, err)
	migrateUp(t, e.url)
	assert.Equal(t, written, full(), "the backfill gives the writer's rows")
	return e.settleRows(t)
}

// A status the event gives by number, as a JSON number or a numeric string,
// maps to the same lower-case name in the writer and in the backfill.
func TestSettlesBackfillReadsANumericStatus(t *testing.T) {
	const h = int64(25_810_000)
	settled := func(id, status string) node.Event {
		return rawDaoEvent("bze.dao.EventProposalSettled", "0", "id", q(id), "status", status, "yes", q("9"),
			"no", q("0"), "abstain", q("0"), "denominator", q("10"), "expedited_early", "false")
	}
	ran := func(id string, ok bool, reason string) node.Event {
		return rawDaoEvent("bze.dao.EventProposalExecuted", "0", "id", q(id), "success", fmt.Sprint(ok), "error", q(reason))
	}
	settle := func(id uint64) []sdk.Msg {
		return []sdk.Msg{&daotypes.MsgSettleProposal{Sender: daoAdmin, ProposalId: id}}
	}
	rows := rebackfill(t, []*transform.Entities{
		daoTxBlock(t, h, settle(80), [][]node.Event{{ran("80", false, "boom"), settled("80", "3")}}), // a JSON number
		daoTxBlock(t, h+1, settle(81), [][]node.Event{{ran("81", true, ""), settled("81", q("2"))}}), // a numeric string
		daoTxBlock(t, h+2, settle(82), [][]node.Event{{settled("82", "1")}}),
	})
	assert.Equal(t, []string{
		fmt.Sprintf("80 %d 0 0 0 execution_failed 0 boom 0 0", h),
		fmt.Sprintf("81 %d 0 0 0 executed 1 - 0 0", h+1),
		fmt.Sprintf("82 %d 0 0 0 rejected - - 0 0", h+2),
	}, rows)
}

// The lowest DAO record of the index is a block-level settle: no DAO
// message, DAO event or proposal height lies below it, so only the
// block_events part of the backfill's bound reaches it.
func TestSettlesBackfillReachesALowestBlockLevelSettle(t *testing.T) {
	const h = int64(25_820_000)
	rows := rebackfill(t, []*transform.Entities{
		daoTxBlock(t, h, nil, nil, daoSettledEvents("70", "EXECUTION_FAILED", "9", "10", boolPtr(false), false)...),
		daoTxBlock(t, h+5, []sdk.Msg{&daotypes.MsgSettleProposal{Sender: daoAdmin, ProposalId: 70}},
			[][]node.Event{daoSettledEvents("70", "EXECUTED", "9", "10", boolPtr(true), false)}),
	})
	assert.Equal(t, []string{
		fmt.Sprintf("70 %d -1 -1 0 execution_failed 0 insufficient funds 0 1", h),
		fmt.Sprintf("70 %d 0 0 0 executed 1 - 0 0", h+5),
	}, rows)
}
