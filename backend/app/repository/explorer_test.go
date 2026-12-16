package repository_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/repository"
)

var errDB = errors.New("db down")

// fakeDB records the statements it is given. Query fails with queryErr;
// every QueryRow scan fails with rowErr.
type fakeDB struct {
	queryErr error
	rowErr   error
	sql      []string
	args     [][]any
}

func (f *fakeDB) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	f.sql, f.args = append(f.sql, sql), append(f.args, args)
	return nil, f.queryErr
}

func (f *fakeDB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	f.sql, f.args = append(f.sql, sql), append(f.args, args)
	return row{f.rowErr}
}

type row struct{ err error }

func (r row) Scan(...any) error { return r.err }

// scriptedDB answers its QueryRow calls in order with rows' scan funcs.
type scriptedDB struct {
	rows []func(dest ...any) error
	sql  []string
	args [][]any
}

func (s *scriptedDB) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	s.sql, s.args = append(s.sql, sql), append(s.args, args)
	return nil, errDB
}

func (s *scriptedDB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	s.sql, s.args = append(s.sql, sql), append(s.args, args)
	scan := s.rows[len(s.sql)-1]
	return scriptedRow(scan)
}

type scriptedRow func(dest ...any) error

func (r scriptedRow) Scan(dest ...any) error { return r(dest...) }

func TestBlocksCursorAddsTheHeightPredicate(t *testing.T) {
	db := &fakeDB{queryErr: errDB}
	r := repository.NewExplorer(db)
	ctx := context.Background()

	_, err := r.Blocks(ctx, nil, 26)
	assert.ErrorIs(t, err, errDB)
	assert.NotContains(t, db.sql[0], "b.height <")
	assert.Equal(t, []any{26}, db.args[0])

	before := int64(25000439)
	_, err = r.Blocks(ctx, &before, 3)
	assert.ErrorIs(t, err, errDB)
	assert.Contains(t, db.sql[1], "WHERE b.height < $1 ORDER BY b.height DESC LIMIT $2")
	assert.Equal(t, []any{before, 3}, db.args[1])
}

func TestTxsBindsCursorAndStatus(t *testing.T) {
	db := &fakeDB{queryErr: errDB}
	r := repository.NewExplorer(db)
	failed := false

	_, err := r.Txs(context.Background(), &repository.TxKey{Height: 24999004, TxIndex: 2}, &failed, "", 11)
	assert.ErrorIs(t, err, errDB)
	assert.Contains(t, db.sql[0], "t.height <= $1 AND (t.height, t.tx_index) < ($1, $2) AND NOT t.success")
	assert.Contains(t, db.sql[0], "ORDER BY t.height DESC, t.tx_index DESC LIMIT $3")
	assert.Equal(t, []any{int64(24999004), int64(2), 11}, db.args[0])

	_, err = r.Txs(context.Background(), nil, nil, "", 5)
	assert.ErrorIs(t, err, errDB)
	assert.NotContains(t, db.sql[1], "$2")
	assert.Contains(t, db.sql[1], "WHERE true ORDER BY")
	assert.Equal(t, []any{5}, db.args[1])

	succeeded := true
	_, err = r.Txs(context.Background(), nil, &succeeded, "", 5)
	assert.ErrorIs(t, err, errDB)
	assert.Contains(t, db.sql[2], "WHERE true AND t.success ORDER BY")
	assert.Equal(t, []any{5}, db.args[2])
}

func TestTxsWithoutATypeKeepTheTransactionsScan(t *testing.T) {
	db := &fakeDB{queryErr: errDB}
	_, err := repository.NewExplorer(db).Txs(context.Background(), nil, nil, "", 5)
	assert.ErrorIs(t, err, errDB)
	assert.Contains(t, db.sql[0], "FROM explorer.transactions t LEFT JOIN LATERAL")
	assert.NotContains(t, db.sql[0], "mt.")
	assert.NotContains(t, db.sql[0], "type_url =")
}

func TestTxsOfATypeWalkTheMessagesTypeIndex(t *testing.T) {
	db := &fakeDB{queryErr: errDB}
	r := repository.NewExplorer(db)
	ctx := context.Background()
	failed := false
	const typ = "/bze.rewards.MsgExitStaking"

	_, err := r.Txs(ctx, &repository.TxKey{Height: 24999004, TxIndex: 2}, &failed, typ, 11)
	assert.ErrorIs(t, err, errDB)
	q := db.sql[0]
	assert.Equal(t, []any{int64(24999004), int64(2), typ, 11}, db.args[0])
	// Driven by the type's messages, joined to their transactions.
	assert.Contains(t, q, "FROM explorer.messages mt")
	assert.Contains(t, q, "JOIN explorer.transactions t ON t.height = mt.height AND t.tx_index = mt.tx_index")
	assert.Contains(t, q, "mt.type_url = $3 AND mt.height <= $1 AND (mt.height, mt.tx_index) < ($1, $2)")
	// Once per transaction: only its first message of the type is kept.
	assert.Contains(t, q, "d.msg_index < mt.msg_index")
	assert.Contains(t, q, "d.type_url = $3 AND d.height <= $1")
	// The existing bounds, filter, order and first message stay.
	assert.Contains(t, q, "t.height <= $1 AND (t.height, t.tx_index) < ($1, $2) AND NOT t.success")
	assert.Contains(t, q, "m.msg_index = 0 AND m.height <= $1) fm ON true")
	assert.Contains(t, q, "ORDER BY t.height DESC, t.tx_index DESC LIMIT $4")

	_, err = r.Txs(ctx, nil, nil, typ, 5)
	assert.ErrorIs(t, err, errDB)
	q = db.sql[1]
	assert.Equal(t, []any{typ, 5}, db.args[1])
	assert.Contains(t, q, "mt.type_url = $1\n")
	assert.Contains(t, q, "d.type_url = $1)")
	assert.NotContains(t, q, "mt.height <=")
	assert.Contains(t, q, "WHERE true ORDER BY t.height DESC, t.tx_index DESC LIMIT $2")
}

func TestTxListsJoinTheFirstMessageWithinTheHeightBound(t *testing.T) {
	db := &fakeDB{queryErr: errDB}
	r := repository.NewExplorer(db)
	ctx := context.Background()

	_, err := r.Txs(ctx, &repository.TxKey{Height: 24999004, TxIndex: 2}, nil, "", 11)
	assert.ErrorIs(t, err, errDB)
	assert.Contains(t, db.sql[0], "m.height = t.height AND m.tx_index = t.tx_index AND m.msg_index = 0 AND m.height <= $1")

	_, err = r.Txs(ctx, nil, nil, "", 5)
	assert.ErrorIs(t, err, errDB)
	assert.Contains(t, db.sql[1], "m.msg_index = 0) fm ON true", "no bound without a cursor")

	// The block page's transactions: the block's QueryRow succeeds, the
	// transactions query fails.
	db = &fakeDB{queryErr: errDB}
	_, err = repository.NewExplorer(db).Block(ctx, 7)
	assert.ErrorIs(t, err, errDB)
	require.Len(t, db.sql, 2)
	assert.Contains(t, db.sql[0], "(SELECT count(*) FROM explorer.transfers x WHERE x.height = $1)")
	assert.Contains(t, db.sql[1], "t.gas_wanted, t.gas_used, fm.type_url")
	assert.Contains(t, db.sql[1], "m.msg_index = 0 AND m.height = $1) fm ON true")
}

func TestMissingRowsAreNotFound(t *testing.T) {
	r := repository.NewExplorer(&fakeDB{rowErr: pgx.ErrNoRows})
	ctx := context.Background()

	_, err := r.Block(ctx, 1)
	assert.ErrorIs(t, err, repository.ErrNotFound)
	_, err = r.Tx(ctx, "AB")
	assert.ErrorIs(t, err, repository.ErrNotFound)
	_, err = r.ValidatorMoniker(ctx, "bzevaloper1x")
	assert.ErrorIs(t, err, repository.ErrNotFound)
	_, _, err = r.TxPosition(ctx, "AB")
	assert.ErrorIs(t, err, repository.ErrNotFound)
}

func TestDatabaseErrorsAreWrapped(t *testing.T) {
	r := repository.NewExplorer(&fakeDB{rowErr: errDB, queryErr: errDB})
	ctx := context.Background()

	calls := map[string]func() error{
		"block":     func() error { _, err := r.Block(ctx, 1); return err },
		"tx":        func() error { _, err := r.Tx(ctx, "AB"); return err },
		"tx at":     func() error { _, _, err := r.TxPosition(ctx, "AB"); return err },
		"validator": func() error { _, err := r.ValidatorMoniker(ctx, "v"); return err },
		"block?":    func() error { _, err := r.BlockExists(ctx, 1); return err },
		"tx?":       func() error { _, err := r.TxExists(ctx, "AB"); return err },
		"account?":  func() error { _, err := r.AccountIndexed(ctx, "a"); return err },
	}
	for name, call := range calls {
		err := call()
		require.Error(t, err, name)
		assert.ErrorIs(t, err, errDB, name)
		assert.NotErrorIs(t, err, repository.ErrNotFound, name)
	}
}

func TestValidatorBlocksCursorAddsTheHeightPredicate(t *testing.T) {
	db := &fakeDB{queryErr: errDB}
	r := repository.NewExplorer(db)
	ctx := context.Background()

	_, err := r.ValidatorBlocks(ctx, "ABCD", nil, 11)
	assert.ErrorIs(t, err, errDB)
	assert.Contains(t, db.sql[0], "WHERE b.proposer_cons_address = $1 ORDER BY b.height DESC LIMIT $2")
	assert.Equal(t, []any{"ABCD", 11}, db.args[0])

	before := int64(25000439)
	_, err = r.ValidatorBlocks(ctx, "ABCD", &before, 3)
	assert.ErrorIs(t, err, errDB)
	assert.Contains(t, db.sql[1], "AND b.height < $3 ORDER BY b.height DESC LIMIT $2")
	assert.Equal(t, []any{"ABCD", 3, before}, db.args[1])
}

func TestValidatorMissIsNotFound(t *testing.T) {
	r := repository.NewExplorer(&fakeDB{rowErr: pgx.ErrNoRows})
	_, err := r.Validator(context.Background(), "bzevaloper1x")
	assert.ErrorIs(t, err, repository.ErrNotFound)
}
