package dto_test

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/dto"
	"github.com/bze-alphateam/bze-scan/backend/app/repository"
)

func TestCursorRoundTrip(t *testing.T) {
	for _, keys := range [][]int64{{0}, {25000894}, {math.MaxInt64}, {24999134, 0}, {24999134, 17}} {
		c := dto.EncodeCursor(keys...)
		assert.NotContains(t, c, "=", "no padding")
		got, err := dto.DecodeCursor(c, len(keys))
		require.NoError(t, err, keys)
		assert.Equal(t, keys, got)
	}
}

func TestDecodeCursorRejectsForeignInput(t *testing.T) {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	cases := map[string]int{
		"not base64!":               1,
		enc("25000894"):             2, // wrong arity
		enc("1:2"):                  1,
		enc("-5"):                   1,
		enc("abc"):                  1,
		enc("+5"):                   1,
		enc("05"):                   1, // not canonical
		enc(""):                     1,
		enc("1:"):                   2,
		enc("99999999999999999999"): 1,
	}
	for c, n := range cases {
		_, err := dto.DecodeCursor(c, n)
		assert.ErrorIs(t, err, dto.ErrInvalidCursor, c)
	}
}

func TestNullColumnsBecomeEmptyOrNull(t *testing.T) {
	tx := dto.NewTx(&repository.Tx{
		TxSummary: repository.TxSummary{Height: 7, Hash: "AB", Time: time.Unix(0, 0).In(time.FixedZone("x", 3600))},
		Messages:  []repository.Message{{TypeURL: "/x.MsgY"}},
	}, nil, &repository.TxDex{}, nil, keepLogos{})
	b, err := json.Marshal(tx)
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.Unmarshal(b, &got))
	assert.Equal(t, "1970-01-01T00:00:00Z", got["time"], "times are UTC")
	assert.Equal(t, []any{}, got["msg_types"])
	assert.Equal(t, []any{}, got["fee"])
	assert.Equal(t, []any{}, got["signers"])
	assert.Nil(t, got["memo"])
	assert.Contains(t, got, "memo", "absent values are null, not missing")
	msg := got["messages"].([]any)[0].(map[string]any)
	assert.Nil(t, msg["body"])
	assert.Contains(t, msg, "body")
	assert.Equal(t, []any{}, msg["events"])
	assert.Equal(t, []any{}, got["transfers"])
	assert.Nil(t, got["dex"], "no order outcome and nothing pending")
	assert.Contains(t, got, "dex")
	assert.Equal(t, map[string]any{"type_url": "/x.MsgY", "module": nil, "body": nil}, got["first_message"],
		"the detail's first message is its message at index 0")

	block := dto.NewBlock(&repository.Block{BlockSummary: repository.BlockSummary{Height: 9},
		Transactions: []repository.BlockTx{{TxIndex: 2, Hash: "CD"}}}, nil,
		[]repository.BlockEvent{{Seq: 4, Type: "slash"}}, nil)
	assert.Equal(t, int64(9), block.Transactions[0].Height, "every transaction carries its height")
	b, err = json.Marshal(block)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"fees_distributed":null`)
	assert.Contains(t, string(b), `"transfers":[]`)
	assert.Contains(t, string(b), `"events":[{"seq":4,"type":"slash","attrs":{}}]`)
	assert.Contains(t, string(b), `"events_next_cursor":null`)
}

func TestNewTransfersCarriesTheLabelsAndTheDenom(t *testing.T) {
	sender, recipient, symbol, exponent, msg := "bze1a", "bze1b", "BZE", 6, int64(0)
	got := dto.NewTransfers([]repository.Transfer{
		{Seq: 0, Kind: "transfer", Sender: &sender, Recipient: &recipient, Denom: "ubze", Amount: "5",
			RecipientLabel: &repository.Label{Address: recipient, Name: "Fee collector", Kind: "module"}},
		{Seq: 1, MsgIndex: &msg, Kind: "burn", Sender: &sender, Denom: "ubze", Amount: "7", Symbol: &symbol, Exponent: &exponent},
	})
	b, err := json.Marshal(got)
	require.NoError(t, err)
	assert.JSONEq(t, `[
		{"seq":0,"msg_index":null,"kind":"transfer","sender":"bze1a","sender_label":null,
		 "recipient":"bze1b","recipient_label":{"name":"Fee collector","kind":"module"},
		 "denom":"ubze","amount":"5","symbol":null,"exponent":null},
		{"seq":1,"msg_index":0,"kind":"burn","sender":"bze1a","sender_label":null,
		 "recipient":null,"recipient_label":null,"denom":"ubze","amount":"7","symbol":"BZE","exponent":6}
	]`, string(b))
}

func TestNewValidatorUptime(t *testing.T) {
	ptr := func(n int64) *int64 { return &n }
	cases := []struct {
		missed, window *int64
		want           *string
	}{
		{ptr(0), ptr(10000), strPtr("100.00000")},
		{ptr(160), ptr(10000), strPtr("98.40000")},
		{ptr(1), ptr(3), strPtr("66.66667")},
		{ptr(10000), ptr(10000), strPtr("0.00000")},
		{ptr(20000), ptr(10000), strPtr("0.00000")},
		{nil, ptr(10000), nil},
		{ptr(0), nil, nil},
		{ptr(0), ptr(0), nil},
	}
	for _, c := range cases {
		got := dto.NewValidator(repository.ValidatorSummary{Status: "bonded", MissedBlocks: c.missed, SignedBlocksWindow: c.window}, keepLogos{}).Uptime
		assert.Equal(t, c.want, got)
	}
}

func TestUptimeIsNullWhileAJailIsWithinTheWindow(t *testing.T) {
	missed, window := int64(0), int64(10000)
	v := dto.NewValidator(repository.ValidatorSummary{
		Status: "bonded", JailedInWindow: true, MissedBlocks: &missed, SignedBlocksWindow: &window,
	}, keepLogos{})
	assert.Nil(t, v.Uptime, "the jail reset the count")
	assert.True(t, v.JailedInWindow)
	assert.Equal(t, &missed, v.MissedBlocks, "the raw signing info stays")
}

func TestUptimeIsNullOutsideTheActiveSet(t *testing.T) {
	missed, window := int64(16), int64(10000)
	cases := []struct {
		name   string
		status string
		jailed bool
		want   *string
	}{
		{"bonded", "bonded", false, strPtr("99.84000")},
		{"unbonding", "unbonding", false, nil},
		{"unbonded", "unbonded", false, nil},
		{"bonded but jailed", "bonded", true, nil},
		{"unbonding and jailed", "unbonding", true, nil},
	}
	for _, c := range cases {
		v := dto.NewValidator(repository.ValidatorSummary{
			Status: c.status, Jailed: c.jailed, MissedBlocks: &missed, SignedBlocksWindow: &window,
		}, keepLogos{})
		assert.Equal(t, c.want, v.Uptime, c.name)
		assert.Equal(t, &missed, v.MissedBlocks, "the raw signing info stays")
	}
}

func TestJailIsSetOnlyForAJailedValidator(t *testing.T) {
	h := int64(900)
	at := time.Unix(1_800_000_000, 0)
	signed := time.Unix(1_700_000_000, 0)
	reason := func(s string) *string { return &s }

	notJailed := dto.NewValidator(repository.ValidatorSummary{JailHeight: &h, JailTime: &at, LastSignedTime: &signed}, keepLogos{})
	assert.Nil(t, notJailed.Jail)
	require.NotNil(t, notJailed.LastSignedTime)
	assert.True(t, notJailed.LastSignedTime.Equal(signed))

	cases := []struct {
		reason *string
		want   *string
	}{
		{reason("missing_signature"), reason("downtime")},
		{reason("double_sign"), reason("double_sign")},
		{reason("other"), nil},
		{nil, nil},
	}
	for _, c := range cases {
		v := dto.NewValidator(repository.ValidatorSummary{Jailed: true, JailHeight: &h, JailTime: &at, JailReason: c.reason}, keepLogos{})
		require.NotNil(t, v.Jail)
		assert.Equal(t, &h, v.Jail.Height)
		assert.True(t, v.Jail.Time.Equal(at))
		assert.Equal(t, c.want, v.Jail.Reason)
	}

	unknown := dto.NewValidator(repository.ValidatorSummary{Jailed: true}, keepLogos{})
	require.NotNil(t, unknown.Jail, "jailed below the indexed range")
	assert.Nil(t, unknown.Jail.Height)
	assert.Nil(t, unknown.Jail.Time)
	assert.Nil(t, unknown.Jail.Reason)
	assert.Nil(t, unknown.LastSignedTime)
}

func TestValidatorIsOfflineFromTenBlocksMissedInARow(t *testing.T) {
	ptr := func(n int64) *int64 { return &n }
	boolPtr := func(b bool) *bool { return &b }
	cases := []struct {
		missed *int64
		want   *bool
	}{
		{nil, nil},
		{ptr(0), boolPtr(false)},
		{ptr(9), boolPtr(false)},
		{ptr(repository.OfflineMissedInARow), boolPtr(true)},
		{ptr(6554), boolPtr(true)},
	}
	for _, c := range cases {
		v := dto.NewValidator(repository.ValidatorSummary{MissedInARow: c.missed, LastSignedHeight: ptr(25)}, keepLogos{})
		assert.Equal(t, c.want, v.Offline)
		assert.Equal(t, c.missed, v.MissedInARow)
		assert.Equal(t, ptr(25), v.LastSignedHeight)
	}
}

func strPtr(s string) *string { return &s }

func TestFirstMessageIsNullWithoutMessages(t *testing.T) {
	module := "bank"
	tx := dto.NewTxSummary(repository.TxSummary{Height: 7, Hash: "AB", FirstMessage: &repository.FirstMessage{
		TypeURL: "/cosmos.bank.v1beta1.MsgSend", Module: &module, Body: json.RawMessage(`{"amount":[]}`)}})
	b, err := json.Marshal(tx)
	require.NoError(t, err)
	assert.Contains(t, string(b),
		`"first_message":{"type_url":"/cosmos.bank.v1beta1.MsgSend","module":"bank","body":{"amount":[]}}`)

	b, err = json.Marshal(dto.NewTxSummary(repository.TxSummary{Height: 7, Hash: "CD"}))
	require.NoError(t, err)
	assert.Contains(t, string(b), `"first_message":null`, "a transaction without messages")

	b, err = json.Marshal(dto.NewTx(&repository.Tx{TxSummary: repository.TxSummary{Hash: "EF"}}, nil, nil, nil, keepLogos{}))
	require.NoError(t, err)
	assert.Contains(t, string(b), `"first_message":null`)

	// An undecodable first message keeps its type with a null body.
	b, err = json.Marshal(dto.NewTxSummary(repository.TxSummary{Hash: "AB",
		FirstMessage: &repository.FirstMessage{TypeURL: "/x.MsgY"}}))
	require.NoError(t, err)
	assert.Contains(t, string(b), `"first_message":{"type_url":"/x.MsgY","module":null,"body":null}`)
}

func TestBlockTxCarriesGasAndTheFirstMessage(t *testing.T) {
	wanted, used := int64(200000), int64(81234)
	block := dto.NewBlock(&repository.Block{BlockSummary: repository.BlockSummary{Height: 9}, TransfersCount: 4,
		Transactions: []repository.BlockTx{{TxIndex: 0, Hash: "CD", GasWanted: &wanted, GasUsed: &used,
			FirstMessage: &repository.FirstMessage{TypeURL: "/x.MsgY", Body: json.RawMessage(`{}`)}}}}, nil, nil, nil)
	b, err := json.Marshal(block)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"transfers_count":4`)
	assert.Contains(t, string(b), `"gas_wanted":200000,"gas_used":81234,`+
		`"first_message":{"type_url":"/x.MsgY","module":null,"body":{}}`)
}

func TestBlockTransferShapeAndCursor(t *testing.T) {
	hash := "AB"
	b, err := json.Marshal(dto.NewBlockTransfer(repository.BlockTransfer{TxIndex: 2, TxHash: &hash,
		Transfer: repository.Transfer{Seq: 3, Kind: "transfer", Denom: "ubze", Amount: "5"}}))
	require.NoError(t, err)
	assert.JSONEq(t, `{"tx_index":2,"tx_hash":"AB","seq":3,"msg_index":null,"kind":"transfer",
		"sender":null,"sender_label":null,"recipient":null,"recipient_label":null,
		"denom":"ubze","amount":"5","symbol":null,"exponent":null}`, string(b))

	k := repository.TransferKey{TxIndex: repository.BlockTxIndex, Seq: 4}
	got, err := dto.DecodeTransferCursor(dto.EncodeTransferCursor(k))
	require.NoError(t, err)
	assert.Equal(t, &k, got, "the block-level tx_index -1 survives the cursor")
	_, err = dto.DecodeTransferCursor(dto.EncodeCursor(7))
	assert.ErrorIs(t, err, dto.ErrInvalidCursor)
}
