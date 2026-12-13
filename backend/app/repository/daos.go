package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Dao is an explorer.daos row with the labels of its admin and creator.
type Dao struct {
	ID            int64
	Address       string
	Type          string
	Name          string
	Admin         string
	AdminLabel    *Label
	SelfGoverned  bool
	CreatedHeight *int64
	CreatedTime   *time.Time
	CreatedTxHash *string
	Creator       *string
	CreatorLabel  *Label
	UpdatedHeight *int64
	// PendingAdmin is the address nominated as the next admin, nil when no
	// nomination is pending.
	PendingAdmin *string
	// ProposalsOpen is the number of the DAO's proposals in voting.
	ProposalsOpen int64
}

// DaoFilter narrows the DAOs list.
type DaoFilter struct {
	// Type is static_list or stake; nil lists both.
	Type *string
	// Admin lists the DAOs the address administers, the self-governed ones
	// left out; nil lists all.
	Admin *string
	// Member lists the DAOs whose current member list holds the address.
	Member *string
	// Sources lists the DAOs whose current electorate uses one of the
	// sources (sr/{id} or dr/{denom}); empty for no filter.
	Sources []string
	// PendingAdmin lists the DAOs with a nomination pending for the address.
	PendingAdmin *string
	// Name lists the DAOs whose name contains the text, ignoring case. The
	// text is literal: LIKE wildcards in it are escaped here.
	Name *string
}

// likeEscaper escapes the LIKE wildcards and the escape character.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

const daoCols = `d.id, d.address, d.type, d.name, d.admin, la.name, la.kind, d.self_governed, d.created_height,
	d.created_time, d.created_tx_hash, d.creator, lc.name, lc.kind, d.updated_height, d.pending_admin,
	(SELECT count(*) FROM explorer.dao_proposals p WHERE p.dao_id = d.id AND p.status = 'voting' AND p.cleaned_height IS NULL)`

const daoFrom = ` FROM explorer.daos d
	LEFT JOIN explorer.labels la ON la.address = d.admin
	LEFT JOIN explorer.labels lc ON lc.address = d.creator`

func scanDao(row pgx.Row) (Dao, error) {
	var d Dao
	var adminName, adminKind, creatorName, creatorKind *string
	err := row.Scan(&d.ID, &d.Address, &d.Type, &d.Name, &d.Admin, &adminName, &adminKind, &d.SelfGoverned,
		&d.CreatedHeight, &d.CreatedTime, &d.CreatedTxHash, &d.Creator, &creatorName, &creatorKind, &d.UpdatedHeight, &d.PendingAdmin, &d.ProposalsOpen)
	if err != nil {
		return Dao{}, err
	}
	d.AdminLabel = label(&d.Admin, adminName, adminKind)
	d.CreatorLabel = label(d.Creator, creatorName, creatorKind)
	return d, nil
}

// daoWhere is the one filter every DAO read shares, so the count and the rows
// of a page can never disagree. Its arguments come from DaoFilter.args.
const daoWhere = ` WHERE ($1::text IS NULL OR d.type = $1)
		  AND ($2::text IS NULL OR (d.admin = $2 AND NOT d.self_governed))
		  AND ($3::text IS NULL OR EXISTS (SELECT 1 FROM explorer.dao_members m WHERE m.dao_id = d.id AND m.address = $3))
		  AND (cardinality($4::text[]) = 0 OR EXISTS (SELECT 1 FROM explorer.dao_sources s WHERE s.dao_id = d.id AND s.source = ANY($4)))
		  AND ($5::text IS NULL OR d.pending_admin = $5)
		  AND ($6::text IS NULL OR d.name ILIKE $6 ESCAPE '\')
		  AND ($7::bigint IS NULL OR d.id < $7)`

// args returns the arguments of daoWhere; before is the keyset position, nil
// for none.
func (f DaoFilter) args(before *int64) []any {
	var pattern *string
	if f.Name != nil {
		p := "%" + likeEscaper.Replace(*f.Name) + "%"
		pattern = &p
	}
	sources := f.Sources
	if sources == nil {
		sources = []string{}
	}
	return []any{f.Type, f.Admin, f.Member, sources, f.PendingAdmin, pattern, before}
}

// Daos returns up to limit DAOs, newest (highest id) first, below before when
// not nil.
func (r *Explorer) Daos(ctx context.Context, f DaoFilter, before *int64, limit int) ([]Dao, error) {
	return r.daoRows(ctx, f, before, 0, limit)
}

// DaosPage returns up to limit DAOs, newest first, after skipping offset of
// them.
func (r *Explorer) DaosPage(ctx context.Context, f DaoFilter, offset int64, limit int) ([]Dao, error) {
	return r.daoRows(ctx, f, nil, offset, limit)
}

func (r *Explorer) daoRows(ctx context.Context, f DaoFilter, before *int64, offset int64, limit int) ([]Dao, error) {
	rows, err := r.db.Query(ctx, `SELECT `+daoCols+daoFrom+daoWhere+`
		ORDER BY d.id DESC LIMIT $8 OFFSET $9`, append(f.args(before), limit, offset)...)
	if err != nil {
		return nil, fmt.Errorf("daos: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Dao, error) { return scanDao(row) })
}

// DaosTotal returns the number of DAOs the filter matches, whatever the page.
func (r *Explorer) DaosTotal(ctx context.Context, f DaoFilter) (int64, error) {
	var n int64
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM explorer.daos d`+daoWhere, f.args(nil)...).Scan(&n); err != nil {
		return 0, fmt.Errorf("daos total: %w", err)
	}
	return n, nil
}

// Dao returns DAO id; ErrNotFound when the index has none.
func (r *Explorer) Dao(ctx context.Context, id int64) (*Dao, error) {
	d, err := scanDao(r.db.QueryRow(ctx, `SELECT `+daoCols+daoFrom+` WHERE d.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("dao %d: %w", id, err)
	}
	return &d, nil
}

// DaoByAddress returns the DAO whose treasury account is address;
// ErrNotFound when none.
func (r *Explorer) DaoByAddress(ctx context.Context, address string) (*Dao, error) {
	d, err := scanDao(r.db.QueryRow(ctx, `SELECT `+daoCols+daoFrom+` WHERE d.address = $1`, address))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("dao %s: %w", address, err)
	}
	return &d, nil
}

// Labels returns the labels of the addresses that have one, by address.
func (r *Explorer) Labels(ctx context.Context, addresses []string) (map[string]Label, error) {
	out := map[string]Label{}
	if len(addresses) == 0 {
		return out, nil
	}
	rows, err := r.db.Query(ctx, `SELECT address, name, kind FROM explorer.labels WHERE address = ANY($1::text[])`, addresses)
	if err != nil {
		return nil, fmt.Errorf("labels: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var l Label
		if err := rows.Scan(&l.Address, &l.Name, &l.Kind); err != nil {
			return nil, fmt.Errorf("labels: %w", err)
		}
		out[l.Address] = l
	}
	return out, rows.Err()
}

// DaoEvent is an explorer.dao_events row.
type DaoEvent struct {
	Height   int64
	TxIndex  int64
	MsgIndex int64
	Seq      int64
	Type     string
	Attrs    json.RawMessage
	TxHash   *string
	Time     time.Time
}

// DaoEventKey is the keyset position of a DAO's history, newest first.
type DaoEventKey struct {
	Height, TxIndex, MsgIndex, Seq int64
}

// daoEventWhere is the one filter a DAO's history reads share, so the count
// and the rows of a page can never disagree. Its arguments are the DAO id and
// the keyset position ($2 to $5, nil for none).
const daoEventWhere = ` WHERE dao_id = $1 AND ($2::bigint IS NULL OR (height, tx_index, msg_index, seq) < ($2, $3, $4, $5))`

// DaoEvents returns up to limit events of DAO id, newest first, below before
// when not nil.
func (r *Explorer) DaoEvents(ctx context.Context, id int64, before *DaoEventKey, limit int) ([]DaoEvent, error) {
	return r.daoEventRows(ctx, id, before, 0, limit)
}

// DaoEventsPage returns up to limit events of DAO id, newest first, after
// skipping offset of them.
func (r *Explorer) DaoEventsPage(ctx context.Context, id int64, offset int64, limit int) ([]DaoEvent, error) {
	return r.daoEventRows(ctx, id, nil, offset, limit)
}

func (r *Explorer) daoEventRows(ctx context.Context, id int64, before *DaoEventKey, offset int64, limit int) ([]DaoEvent, error) {
	rows, err := r.db.Query(ctx, `SELECT height, tx_index, msg_index, seq, type, attrs, tx_hash, time
		FROM explorer.dao_events`+daoEventWhere+`
		ORDER BY height DESC, tx_index DESC, msg_index DESC, seq DESC LIMIT $6 OFFSET $7`,
		append(daoEventArgs(id, before), limit, offset)...)
	if err != nil {
		return nil, fmt.Errorf("dao %d events: %w", id, err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DaoEvent, error) {
		var e DaoEvent
		err := row.Scan(&e.Height, &e.TxIndex, &e.MsgIndex, &e.Seq, &e.Type, &e.Attrs, &e.TxHash, &e.Time)
		return e, err
	})
}

// DaoEventsTotal returns the number of events of DAO id, whatever the page.
func (r *Explorer) DaoEventsTotal(ctx context.Context, id int64) (int64, error) {
	var n int64
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM explorer.dao_events`+daoEventWhere,
		daoEventArgs(id, nil)...).Scan(&n); err != nil {
		return 0, fmt.Errorf("dao %d events total: %w", id, err)
	}
	return n, nil
}

// daoEventArgs returns the arguments of daoEventWhere.
func daoEventArgs(id int64, before *DaoEventKey) []any {
	var h, t, m, s *int64
	if before != nil {
		h, t, m, s = &before.Height, &before.TxIndex, &before.MsgIndex, &before.Seq
	}
	return []any{id, h, t, m, s}
}

// DaoHistoryRow is a row of a DAO's history with its proposals
// (?include=proposals): an explorer.dao_events row, or a settle of one of the
// DAO's proposals (explorer.dao_proposal_settles, Settle true) with Type
// ProposalSettled and Attrs {proposal_id, status, executed, execution_error}.
type DaoHistoryRow struct {
	DaoEvent
	Settle bool
	// SettleProposalID is the settled proposal of a settle row, 0 otherwise.
	SettleProposalID int64
	// Message is the stored body of the message at the row's key, nil at
	// block level or when none is stored.
	Message json.RawMessage
	// ProposalID is set when exactly one settle row of this DAO's proposals
	// sits at the row's (height, tx_index, msg_index).
	ProposalID *int64
}

// Key is the keyset position of the row.
func (r DaoHistoryRow) Key() DaoHistoryKey {
	return DaoHistoryKey{Height: r.Height, TxIndex: r.TxIndex, MsgIndex: r.MsgIndex, Settle: r.Settle,
		ProposalID: r.SettleProposalID, Seq: r.Seq}
}

// DaoHistoryKey is the keyset position of a DAO's history with its
// proposals, newest first. The order is (height, tx_index, msg_index, kind,
// proposal_id, seq) descending, a settle (kind 1) above the change rows
// (kind 0, proposal_id 0) of the same message: the settle, then the changes it
// ran. Seq is the event's position in the message for a change row and the
// settle's rank among its proposal's settles in the message for a settle.
type DaoHistoryKey struct {
	Height, TxIndex, MsgIndex int64
	Settle                    bool
	ProposalID, Seq           int64
}

// daoHistoryBranches are the two keyset reads the history with proposals
// merges, each limited to $8 rows (the page's offset + limit): the DAO's
// events, and the settles of its proposals (through the (dao_id, id) index,
// then the settles' primary key). $1 is the DAO id; $2 to $4 the cursor's
// height, tx_index and msg_index (nil for none); $5 the events' seq bound;
// $6, $7 the settles' (proposal_id, seq) bound.
const daoHistoryBranches = `(SELECT height, tx_index, msg_index, 0 AS kind, 0::bigint AS proposal_id, seq, type, attrs,
			tx_hash, time
		FROM explorer.dao_events
		WHERE dao_id = $1 AND ($2::bigint IS NULL OR (height <= $2 AND (height, tx_index, msg_index, seq) < ($2, $3, $4, $5)))
		ORDER BY height DESC, tx_index DESC, msg_index DESC, seq DESC LIMIT $8)
	UNION ALL
	(SELECT s.height, s.tx_index, s.msg_index, 1, s.proposal_id, s.seq, 'ProposalSettled',
			jsonb_build_object('proposal_id', s.proposal_id, 'status', s.status, 'executed', s.executed,
				'execution_error', s.execution_error),
			s.tx_hash, s.time
		FROM explorer.dao_proposals p
		JOIN explorer.dao_proposal_settles s ON s.proposal_id = p.id
		WHERE p.dao_id = $1
		  AND ($2::bigint IS NULL OR (s.height, s.tx_index, s.msg_index, s.proposal_id, s.seq) < ($2, $3, $4, $6, $7))
		ORDER BY s.height DESC, s.tx_index DESC, s.msg_index DESC, s.proposal_id DESC, s.seq DESC LIMIT $8)`

const daoHistoryOrder = ` ORDER BY height DESC, tx_index DESC, msg_index DESC, kind DESC, proposal_id DESC, seq DESC`

// DaoHistory returns up to limit rows of DAO id's history with the settles of
// its proposals merged in, newest first, below before when not nil.
func (r *Explorer) DaoHistory(ctx context.Context, id int64, before *DaoHistoryKey, limit int) ([]DaoHistoryRow, error) {
	return r.daoHistoryRows(ctx, id, before, 0, limit)
}

// DaoHistoryPage returns up to limit rows of DAO id's history with the
// settles of its proposals, newest first, after skipping offset of them.
func (r *Explorer) DaoHistoryPage(ctx context.Context, id int64, offset int64, limit int) ([]DaoHistoryRow, error) {
	return r.daoHistoryRows(ctx, id, nil, offset, limit)
}

func (r *Explorer) daoHistoryRows(ctx context.Context, id int64, before *DaoHistoryKey, offset int64,
	limit int) ([]DaoHistoryRow, error) {
	// The page is cut first; the message bodies (one primary-key read each,
	// a block-level row has none) and the settle matches are read for its
	// rows only. A match counts the settles of this DAO's proposals only
	// (the (dao_id, id) index, then the settles' primary key, within the
	// page's heights): another DAO's settle at the same key never names a
	// proposal on this DAO's rows. A block-level change governance made
	// directly cannot be told apart from one a block-level settle ran with
	// what is stored, so a lone settle of the DAO in that block names it.
	rows, err := r.db.Query(ctx, `WITH page AS (
			SELECT * FROM (`+daoHistoryBranches+`) u`+daoHistoryOrder+` LIMIT $9 OFFSET $10
		), matches AS (
			SELECT x.height, x.tx_index, x.msg_index, min(x.proposal_id) AS proposal_id
			FROM explorer.dao_proposals p
			JOIN explorer.dao_proposal_settles x ON x.proposal_id = p.id
			WHERE p.dao_id = $1
			  AND x.height BETWEEN (SELECT min(height) FROM page) AND (SELECT max(height) FROM page)
			  AND (x.height, x.tx_index, x.msg_index) IN (SELECT height, tx_index, msg_index FROM page)
			GROUP BY x.height, x.tx_index, x.msg_index
			HAVING count(*) = 1
		)
		SELECT page.height, page.tx_index, page.msg_index, page.kind, page.proposal_id, page.seq, page.type,
			page.attrs, page.tx_hash, page.time,
			(SELECT m.body FROM explorer.messages m
			  WHERE page.tx_index >= 0 AND m.height = page.height AND m.tx_index = page.tx_index
			    AND m.msg_index = page.msg_index),
			mt.proposal_id
		FROM page
		LEFT JOIN matches mt ON mt.height = page.height AND mt.tx_index = page.tx_index AND mt.msg_index = page.msg_index
		ORDER BY page.height DESC, page.tx_index DESC, page.msg_index DESC, page.kind DESC, page.proposal_id DESC,
			page.seq DESC`,
		append(daoHistoryArgs(id, before), offset+int64(limit), limit, offset)...)
	if err != nil {
		return nil, fmt.Errorf("dao %d history: %w", id, err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DaoHistoryRow, error) {
		var e DaoHistoryRow
		var kind int64
		err := row.Scan(&e.Height, &e.TxIndex, &e.MsgIndex, &kind, &e.SettleProposalID, &e.Seq, &e.Type, &e.Attrs,
			&e.TxHash, &e.Time, &e.Message, &e.ProposalID)
		e.Settle = kind == 1
		return e, err
	})
}

// DaoHistoryTotal returns the number of rows of DAO id's history with its
// proposals: its events plus the settles of its proposals.
func (r *Explorer) DaoHistoryTotal(ctx context.Context, id int64) (int64, error) {
	var n int64
	if err := r.db.QueryRow(ctx, `SELECT (SELECT count(*) FROM explorer.dao_events WHERE dao_id = $1)
		+ (SELECT count(*) FROM explorer.dao_proposals p JOIN explorer.dao_proposal_settles s ON s.proposal_id = p.id
		   WHERE p.dao_id = $1)`, id).Scan(&n); err != nil {
		return 0, fmt.Errorf("dao %d history total: %w", id, err)
	}
	return n, nil
}

// daoHistoryArgs returns $1 to $7 of daoHistoryBranches. Below a settle, the
// change rows of its message all follow it (seq bound above any position);
// below a change row, the settles of its message are all above it ((-1, -1)
// is above no settle's (proposal_id, seq)).
func daoHistoryArgs(id int64, before *DaoHistoryKey) []any {
	if before == nil {
		return []any{id, nil, nil, nil, nil, nil, nil}
	}
	evSeq, pid, stSeq := before.Seq, int64(-1), int64(-1)
	if before.Settle {
		evSeq, pid, stSeq = math.MaxInt32, before.ProposalID, before.Seq
	}
	return []any{id, before.Height, before.TxIndex, before.MsgIndex, evSeq, pid, stSeq}
}
