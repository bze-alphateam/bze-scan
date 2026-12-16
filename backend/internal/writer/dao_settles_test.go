package writer_test

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/internal/transform"
	"github.com/bze-alphateam/bze-scan/backend/internal/writer"
)

const settlesInsert = "INSERT INTO explorer.dao_proposal_settles"

// settleRows writes batches, one flush each, and returns the settle rows of
// every flush, each as "id height tx msg seq status executed error early
// hash".
func settleRows(t *testing.T, mode writer.Mode, batches ...[]*transform.Entities) []string {
	t.Helper()
	db := newMockDB(49)
	for _, b := range batches {
		require.NoError(t, writer.NewBatchWriter(db).Write(context.Background(), b, mode))
	}
	var out []string
	for _, tx := range db.txs {
		for _, st := range tx.stmts {
			if !strings.Contains(st.sql, settlesInsert) {
				continue
			}
			for _, r := range payload(t, st) {
				out = append(out, fmt.Sprintf("%v %v %v %v %v %v %v %v %v %v", r["proposal_id"], r["height"], r["tx_index"],
					r["msg_index"], r["seq"], r["status"], r["executed"], r["execution_error"], r["expedited_early"],
					r["tx_hash"]))
			}
		}
	}
	return out
}

// settleBlocks: at 100 proposal 1 executes, 2 fails, 3 fails, and one
// transaction's message (an authz MsgExec) settles 4 (rejected) and 5
// (executed, early); proposal 6 is cancelled. At 101 proposal 2's retry
// executes and proposal 3 expires.
func settleBlocks() (*transform.Entities, *transform.Entities) {
	a, b := block(100), block(101)
	a.DaoProposalOutcomes = []transform.DaoProposalOutcome{
		{ID: 1, Status: "executed", Height: 100, TxIndex: 0, MsgIndex: 0, Seq: 3, TxHash: "A0", Yes: "9", No: "0",
			Abstain: "0", Denominator: "10", Executed: boolp(true)},
		{ID: 2, Status: "execution_failed", Height: 100, TxIndex: 1, MsgIndex: 0, Seq: 2, TxHash: "A1", Yes: "9", No: "0",
			Abstain: "0", Denominator: "10", Executed: boolp(false), ExecutionError: "insufficient funds"},
		{ID: 3, Status: "execution_failed", Height: 100, TxIndex: 2, MsgIndex: 0, Seq: 2, TxHash: "A2", Yes: "9", No: "0",
			Abstain: "0", Denominator: "10", Executed: boolp(false), ExecutionError: "out of gas"},
		{ID: 4, Status: "rejected", Height: 100, TxIndex: 3, MsgIndex: 0, Seq: 1, TxHash: "A3", Yes: "1", No: "9",
			Abstain: "0", Denominator: "10"},
		{ID: 5, Status: "executed", Height: 100, TxIndex: 3, MsgIndex: 0, Seq: 4, TxHash: "A3", Yes: "9", No: "0",
			Abstain: "0", Denominator: "10", ExpeditedEarly: true, Executed: boolp(true)},
		{ID: 6, Status: "cancelled", Height: 100, TxIndex: 4, MsgIndex: 0, TxHash: "A4", Cancelled: true},
	}
	b.DaoProposalOutcomes = []transform.DaoProposalOutcome{
		{ID: 2, Status: "executed", Height: 101, TxIndex: 0, MsgIndex: 0, Seq: 2, TxHash: "B0", Yes: "9", No: "0",
			Abstain: "0", Denominator: "10", Executed: boolp(true)},
		{ID: 3, Status: "expired", Height: 101, TxIndex: 1, MsgIndex: 0, Seq: 0, TxHash: "B1", Yes: "9", No: "0",
			Abstain: "0", Denominator: "10"},
	}
	return a, b
}

var wantSettles = []string{
	"1 100 0 0 0 executed true <nil> false A0",
	"2 100 1 0 0 execution_failed false insufficient funds false A1",
	"2 101 0 0 0 executed true <nil> false B0",
	"3 100 2 0 0 execution_failed false out of gas false A2",
	"3 101 1 0 0 expired <nil> <nil> false B1",
	"4 100 3 0 0 rejected <nil> <nil> false A3",
	"5 100 3 0 0 executed true <nil> true A3",
}

// Every settle is its own row with its own facts: a retry does not replace
// the failed settle, an expiry keeps no earlier run's outcome, two
// proposals settled by one message stay apart, a cancel is no settle.
func TestEverySettleIsARow(t *testing.T) {
	a, b := settleBlocks()
	assert.Equal(t, wantSettles, settleRows(t, writer.ModeInsert, []*transform.Entities{a, b}))
}

// One settle that executes: one row.
func TestASettleThatExecutes(t *testing.T) {
	a := block(100)
	a.DaoProposalOutcomes = []transform.DaoProposalOutcome{{ID: 1, Status: "executed", Height: 100, TxIndex: 0,
		MsgIndex: 0, TxHash: "A0", Yes: "9", No: "0", Abstain: "0", Denominator: "10", Executed: boolp(true)}}
	assert.Equal(t, []string{"1 100 0 0 0 executed true <nil> false A0"},
		settleRows(t, writer.ModeInsert, []*transform.Entities{a}))
}

// The blocks give the same rows whatever the order they arrive in, in one
// flush or one flush each; reindexing them (ModeUpdate, twice) gives the
// same rows again, and the upsert rewrites a row only when it differs.
func TestSettleRowsAreTheSameInAnyOrderAndOnReindex(t *testing.T) {
	a, b := settleBlocks()
	sorted := func(rows []string) []string {
		out := append([]string(nil), rows...)
		sort.Strings(out)
		return out
	}
	assert.Equal(t, wantSettles, settleRows(t, writer.ModeInsert, []*transform.Entities{b, a}), "one flush, newest first")
	assert.Equal(t, wantSettles, sorted(settleRows(t, writer.ModeInsert, []*transform.Entities{b}, []*transform.Entities{a})),
		"one flush each, newest first")
	assert.Equal(t, wantSettles, sorted(settleRows(t, writer.ModeInsert, []*transform.Entities{a}, []*transform.Entities{b})),
		"one flush each, oldest first")
	twice := settleRows(t, writer.ModeUpdate, []*transform.Entities{a, b}, []*transform.Entities{a, b})
	assert.Equal(t, append(append([]string(nil), wantSettles...), wantSettles...), twice,
		"a reindex writes the same keys again, not new ones")

	db := newMockDB(49)
	require.NoError(t, writer.NewBatchWriter(db).Write(context.Background(), []*transform.Entities{a}, writer.ModeUpdate))
	st := daoStatement(t, db.txs[0], settlesInsert)
	assert.Contains(t, st.sql, "ON CONFLICT (proposal_id, height, tx_index, msg_index, seq) DO UPDATE",
		"a reindex upserts the same key")
	assert.Contains(t, st.sql, "IS DISTINCT FROM", "an unchanged row is not rewritten")
}

// A message that settles the same proposal twice (an authz MsgExec: a
// failed settle, then its retry) gives two rows, ranked by seq; the same
// event given twice in one flush is one row.
func TestTwoSettlesOfOneProposalInOneMessage(t *testing.T) {
	a := block(100)
	failed := transform.DaoProposalOutcome{ID: 7, Status: "execution_failed", Height: 100, TxIndex: 0, MsgIndex: 1, Seq: 5,
		TxHash: "A0", Yes: "9", No: "0", Abstain: "0", Denominator: "10", Executed: boolp(false), ExecutionError: "boom"}
	retry := transform.DaoProposalOutcome{ID: 7, Status: "executed", Height: 100, TxIndex: 0, MsgIndex: 1, Seq: 9,
		TxHash: "A0", Yes: "9", No: "0", Abstain: "0", Denominator: "10", Executed: boolp(true)}
	a.DaoProposalOutcomes = []transform.DaoProposalOutcome{retry, failed, failed}
	assert.Equal(t, []string{
		"7 100 0 1 0 execution_failed false boom false A0",
		"7 100 0 1 1 executed true <nil> false A0",
	}, settleRows(t, writer.ModeInsert, []*transform.Entities{a}))
}

// A settle governance ran in its EndBlocker (tx_index and msg_index -1)
// has no transaction hash.
func TestBlockLevelSettle(t *testing.T) {
	a := block(100)
	a.DaoProposalOutcomes = []transform.DaoProposalOutcome{{ID: 8, Status: "rejected", Height: 100, TxIndex: -1,
		MsgIndex: -1, Seq: 12, Yes: "0", No: "1", Abstain: "0", Denominator: "1"}}
	assert.Equal(t, []string{"8 100 -1 -1 0 rejected <nil> <nil> false <nil>"},
		settleRows(t, writer.ModeInsert, []*transform.Entities{a}))
}

// Cancels alone write no settle.
func TestCancelsWriteNoSettle(t *testing.T) {
	a := block(100)
	a.DaoProposalOutcomes = []transform.DaoProposalOutcome{{ID: 6, Status: "cancelled", Height: 100, TxHash: "C", Cancelled: true}}
	assert.Empty(t, settleRows(t, writer.ModeInsert, []*transform.Entities{a}))
}
