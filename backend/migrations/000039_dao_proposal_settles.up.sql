-- Every settle of a DAO proposal. A proposal can be settled more than once:
-- the first settle counts the votes and runs the messages; after a failed run
-- (execution_failed) a settle before the retry deadline runs them again; one
-- after it marks the proposal expired. explorer.dao_proposals keeps only the
-- latest settle (settled_height, settled_tx_hash, executed…); this table
-- keeps one row per settle. Cancels are not settles: they stay in
-- dao_proposals.cancelled_height only.
--
-- The writer fills it from the same events as the dao_proposals outcomes. The
-- key is the settle's place: its height, transaction and message (both -1 at
-- block level: governance running the settle in its EndBlocker), the
-- proposal (one message can settle several: an authz MsgExec, a proposal
-- whose messages settle others) and seq, the settle's rank among that
-- proposal's settles in that message (0 for the first). Rows never change
-- once written, so a reindex rewrites the same rows and the order the blocks
-- arrive in does not matter. Few rows, so not partitioned.

-- 23. DAO proposal settles.
CREATE TABLE explorer.dao_proposal_settles (
  proposal_id     BIGINT      NOT NULL,
  height          BIGINT      NOT NULL,
  tx_index        INTEGER     NOT NULL,          -- -1 at block level
  msg_index       INTEGER     NOT NULL,          -- -1 at block level; the outer message of a nested settle
  seq             INTEGER     NOT NULL,          -- rank among the proposal's settles in the message, from 0
  tx_hash         TEXT,                          -- NULL at block level
  time            TIMESTAMPTZ NOT NULL,          -- the block's time
  status          TEXT        NOT NULL,          -- the status the settle produced: rejected | executed | execution_failed | expired
  executed        BOOLEAN,                       -- the outcome of the messages' run in this settle; NULL when it ran nothing (rejected, expired)
  execution_error TEXT,                          -- the run's error; NULL when it succeeded or ran nothing
  expedited_early BOOLEAN     NOT NULL,          -- settled before the voting end on the expedite bars
  PRIMARY KEY (proposal_id, height, tx_index, msg_index, seq)
);

-- Backfill: the settles indexed before this table existed, rebuilt from the
-- stored events the transformer reads (explorer.messages.events for a
-- transaction's, explorer.block_events at block level) with its rules: the
-- status is the event's ProposalStatus by name or number; the run is the
-- last EventProposalExecuted of the proposal in the same message since its
-- previous settle there; expedited_early only when true. Only the heights
-- from the lowest indexed DAO record on are read (none before chain v8.3.0):
-- a DAO event, a proposal's known heights, a DAO creation, submission or
-- settle message, a block-level proposal event. Each is an index read. A
-- proposal's row alone is not enough: it holds the latest settle, and an
-- earlier one can sit below it when the submission is not indexed.
WITH bound AS (
  SELECT LEAST((SELECT min(height) FROM explorer.dao_events),
               (SELECT min(LEAST(submit_height, status_height, settled_height, cancelled_height, cleaned_height))
                  FROM explorer.dao_proposals),
               (SELECT min(height) FROM explorer.messages
                 WHERE type_url IN ('/bze.dao.MsgCreateDao', '/bze.dao.MsgSubmitProposal', '/bze.dao.MsgSettleProposal')),
               (SELECT min(height) FROM explorer.block_events
                 WHERE type IN ('bze.dao.EventProposalSubmitted', 'bze.dao.EventProposalSettled',
                                'bze.dao.EventProposalExecuted'))) AS lo
),
ev AS (
  SELECT m.height, m.tx_index, m.msg_index, x.i AS pos, x.e->>'type' AS type, x.e->'attrs' AS attrs,
         t.hash AS tx_hash, t.time
    FROM explorer.messages m
    JOIN explorer.transactions t ON t.height = m.height AND t.tx_index = m.tx_index AND t.success
    CROSS JOIN LATERAL jsonb_array_elements(m.events) WITH ORDINALITY AS x(e, i)
   WHERE m.height >= (SELECT lo FROM bound)
     AND m.events @? '$[*] ? (@.type == "bze.dao.EventProposalSettled")'
     AND x.e->>'type' IN ('bze.dao.EventProposalSettled', 'bze.dao.EventProposalExecuted')
  UNION ALL
  SELECT be.height, -1, -1, be.seq, be.type, be.attrs, NULL, b.time
    FROM explorer.block_events be
    JOIN explorer.blocks b ON b.height = be.height
   WHERE be.height >= (SELECT lo FROM bound)
     AND be.type IN ('bze.dao.EventProposalSettled', 'bze.dao.EventProposalExecuted')
),
ided AS (
  SELECT ev.*, (ev.attrs->>'id')::bigint AS id
    FROM ev
   WHERE CASE WHEN ev.attrs->>'id' ~ '^[0-9]{1,18}$' THEN (ev.attrs->>'id')::bigint > 0 ELSE false END
),
settles AS (
  SELECT ided.*,
         lag(pos) OVER w AS prev_pos,
         (row_number() OVER w - 1)::int AS seq
    FROM ided
   WHERE type = 'bze.dao.EventProposalSettled'
  WINDOW w AS (PARTITION BY height, tx_index, msg_index, id ORDER BY pos)
)
INSERT INTO explorer.dao_proposal_settles (proposal_id, height, tx_index, msg_index, seq, tx_hash, time, status,
       executed, execution_error, expedited_early)
SELECT s.id, s.height, s.tx_index, s.msg_index, s.seq, s.tx_hash, s.time,
       CASE
         WHEN s.attrs->'status' IS NULL OR jsonb_typeof(s.attrs->'status') = 'null' THEN 'voting'
         WHEN jsonb_typeof(s.attrs->'status') = 'number' OR s.attrs->>'status' ~ '^[+-]?[0-9]+$' THEN
           CASE WHEN s.attrs->>'status' ~ '^[+-]?[0-9]{1,9}$'
                THEN COALESCE((ARRAY['voting', 'rejected', 'executed', 'execution_failed', 'expired', 'cancelled'])
                              [(s.attrs->>'status')::int + 1], '')
                ELSE '' END
         WHEN jsonb_typeof(s.attrs->'status') = 'string'
              AND lower(s.attrs->>'status') IN ('voting', 'rejected', 'executed', 'execution_failed', 'expired', 'cancelled')
           THEN lower(s.attrs->>'status')
         ELSE ''
       END,
       run.executed, run.error, COALESCE(s.attrs->'expedited_early' = 'true'::jsonb, false)
  FROM settles s
  LEFT JOIN LATERAL (
    SELECT COALESCE(r.attrs->'success' = 'true'::jsonb, false) AS executed,
           CASE WHEN jsonb_typeof(r.attrs->'error') = 'string' THEN NULLIF(r.attrs->>'error', '') END AS error
      FROM ided r
     WHERE r.type = 'bze.dao.EventProposalExecuted' AND r.id = s.id
       AND r.height = s.height AND r.tx_index = s.tx_index AND r.msg_index = s.msg_index
       AND r.pos < s.pos AND (s.prev_pos IS NULL OR r.pos > s.prev_pos)
     ORDER BY r.pos DESC
     LIMIT 1
  ) run ON true
ON CONFLICT DO NOTHING;
