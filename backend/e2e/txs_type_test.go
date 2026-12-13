//go:build e2e

package e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/dto"
	"github.com/bze-alphateam/bze-scan/backend/app/repository"
	"github.com/bze-alphateam/bze-scan/backend/migrations"
)

const (
	msgCreateOrder = "/bze.tradebin.MsgCreateOrder"
	msgAuthzExec   = "/cosmos.authz.v1beta1.MsgExec"
	msgDelegate    = "/cosmos.staking.v1beta1.MsgDelegate"
	msgAck         = "/ibc.core.channel.v1.MsgAcknowledgement"
	msgUpdClient   = "/ibc.core.client.v1.MsgUpdateClient"
)

// typedTxs follows next_cursor through GET /txs?type=typ (plus extra query)
// at limit per page and returns every item as height/tx_index, and the
// number of pages.
func typedTxs(t *testing.T, base, typ, extra string, limit int) ([]string, []dto.TxSummary, int) {
	t.Helper()
	first := fmt.Sprintf("%s/txs?limit=%d&type=%s%s", base, limit, url.QueryEscape(typ), extra)
	var keys []string
	var items []dto.TxSummary
	pages := 0
	for next := first; ; {
		r := fetch(t, next)
		require.Equal(t, http.StatusOK, r.status, string(r.body))
		assert.Equal(t, "no-store", r.header.Get("Cache-Control"))
		page := into[dto.List[dto.TxSummary]](t, r)
		require.NotNil(t, page.Items)
		require.LessOrEqual(t, len(page.Items), limit)
		pages++
		for _, tx := range page.Items {
			keys = append(keys, fmt.Sprintf("%d/%d", tx.Height, tx.TxIndex))
			items = append(items, tx)
		}
		if page.NextCursor == nil {
			return keys, items, pages
		}
		next = first + "&cursor=" + *page.NextCursor
	}
}

func testTxListFiltersByMessageType(t *testing.T, base string, ix *indexer) {
	// MsgCreateOrder: three transactions at h316 and at hOrders (most with
	// several order messages), a failed one at hFailed. Two per page walks
	// the ties within one height across the cursor.
	want := queryStrings(t, ix.db, `SELECT DISTINCT height || '/' || tx_index FROM explorer.messages
		WHERE type_url = $1`, msgCreateOrder)
	slices.Reverse(want)
	require.Len(t, want, 7)
	require.Equal(t, "true", ix.one(t, `SELECT (max(c) > 1)::text FROM (SELECT count(*) c FROM explorer.messages
		WHERE type_url = $1 GROUP BY height, tx_index) x`, msgCreateOrder),
		"the fixture has a transaction with several messages of the type")
	got, items, pages := typedTxs(t, base, msgCreateOrder, "", 2)
	assert.Equal(t, want, got, "each matching transaction once, height and index descending")
	assert.Equal(t, 4, pages)
	for _, tx := range items {
		assert.Contains(t, tx.MsgTypes, msgCreateOrder)
	}
	// One page: the same rows.
	one, _, _ := typedTxs(t, base, msgCreateOrder, "", 100)
	assert.Equal(t, want, one)

	// It composes with the status filter: the out-of-gas order is failed.
	failed, items, _ := typedTxs(t, base, msgCreateOrder, "&status=failed", 1)
	assert.Equal(t, []string{fmt.Sprintf("%d/2", hFailed)}, failed)
	assert.False(t, items[0].Success)
	wantSucceeded := queryStrings(t, ix.db, `SELECT DISTINCT m.height || '/' || m.tx_index FROM explorer.messages m
		JOIN explorer.transactions t ON t.height = m.height AND t.tx_index = m.tx_index
		WHERE m.type_url = $1 AND t.success`, msgCreateOrder)
	slices.Reverse(wantSucceeded)
	assert.NotContains(t, wantSucceeded, failed[0])
	succeeded, _, _ := typedTxs(t, base, msgCreateOrder, "&status=success", 3)
	assert.Equal(t, wantSucceeded, succeeded)

	// first_message stays the transaction's message at index 0, not the
	// matching one: the relayer's acknowledgements follow a client update.
	acks, items, _ := typedTxs(t, base, msgAck, "", 25)
	assert.Equal(t, []string{fmt.Sprintf("%d/2", hRelay), fmt.Sprintf("%d/1", hRelay)}, acks)
	for _, tx := range items {
		require.NotNil(t, tx.FirstMessage)
		assert.Equal(t, msgUpdClient, tx.FirstMessage.TypeURL)
	}

	// Only top-level messages have rows: the delegations an authz MsgExec
	// runs are in the wrapper's body, so the inner type does not find the
	// transaction and the wrapper's type does.
	assert.Equal(t, "1", ix.one(t, `SELECT count(*)::text FROM explorer.messages WHERE height = $1`, hExec))
	assert.Equal(t, msgAuthzExec, ix.one(t, `SELECT type_url FROM explorer.messages WHERE height = $1`, hExec))
	assert.Equal(t, msgDelegate, ix.one(t, `SELECT body->'msgs'->0->>'@type' FROM explorer.messages WHERE height = $1`, hExec))
	inner, _, _ := typedTxs(t, base, msgDelegate, "", 25)
	assert.Empty(t, inner)
	wrapper, _, _ := typedTxs(t, base, msgAuthzExec, "", 25)
	assert.Equal(t, []string{fmt.Sprintf("%d/0", hExec)}, wrapper)

	// A well-formed type nothing has: an empty list, no cursor.
	r := fetch(t, base+"/txs?type=/bze.rewards.MsgExitStaking")
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	assert.JSONEq(t, `{"items":[],"next_cursor":null}`, string(r.body))

	// No type (absent or empty) is the unfiltered list, byte for byte.
	all := fetch(t, base+"/txs?limit=100")
	empty := fetch(t, base+"/txs?limit=100&type=")
	require.Equal(t, http.StatusOK, all.status)
	assert.Equal(t, string(all.body), string(empty.body))

	r = fetch(t, base+"/txs?type=MsgSend")
	assert.Equal(t, http.StatusBadRequest, r.status)
	assert.Equal(t, "bad_request", into[struct {
		Error struct{ Code string } `json:"error"`
	}](t, r).Error.Code)
}

// The type filter walks idx_messages_type, a rare type as an unstake is, and
// its cursor prunes the partitions above it in both tables. Sequential scans
// are off: on the small fixture they would win either way.
func testTxTypeFilterUsesTheTypeIndex(t *testing.T, _ string, ix *indexer) {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, ix.url)
	require.NoError(t, err)
	defer pool.Close()
	rec := &recordingDB{Pool: pool}
	repo := repository.NewExplorer(rec)

	typeIndexes := queryStrings(t, ix.db, `SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
		WHERE i.inhparent = 'explorer.idx_messages_type'::regclass`)
	require.NotEmpty(t, typeIndexes, "an index on every messages partition")

	_, err = repo.Txs(ctx, nil, nil, msgAuthzExec, 26)
	require.NoError(t, err)
	conn, err := pool.Acquire(ctx)
	require.NoError(t, err)
	defer conn.Release()
	_, err = conn.Exec(ctx, `SET enable_seqscan = off`)
	require.NoError(t, err)
	var plan []struct {
		Plan planNode `json:"Plan"`
	}
	require.NoError(t, conn.QueryRow(ctx, "EXPLAIN (FORMAT JSON) "+rec.sql, rec.args...).Scan(&plan))
	usesTypeIndex := false
	var walk func(n planNode)
	walk = func(n planNode) {
		if strings.HasPrefix(n.Relation, "messages") {
			assert.NotEqual(t, "Seq Scan", n.NodeType, n.Relation)
		}
		for _, idx := range typeIndexes {
			if n.Index == idx {
				usesTypeIndex = true
			}
		}
		for _, c := range n.Plans {
			walk(c)
		}
	}
	walk(plan[0].Plan)
	assert.True(t, usesTypeIndex, "the matching messages are read from idx_messages_type")

	cursor := hTransfer
	_, err = repo.Txs(ctx, &repository.TxKey{Height: cursor, TxIndex: 0}, nil, msgCreateOrder, 2)
	require.NoError(t, err)
	allowed := append(migrations.PartitionNames("transactions", 0, cursor), migrations.PartitionNames("messages", 0, cursor)...)
	rels := scannedRelations(t, pool, rec.sql, rec.args)
	assert.Contains(t, rels, migrations.PartitionName("messages", cursor))
	for _, r := range rels {
		assert.Contains(t, allowed, r, "partitions above the cursor are pruned")
	}
}
