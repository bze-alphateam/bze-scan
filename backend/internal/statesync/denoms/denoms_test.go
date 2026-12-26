package denoms_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	ibctransfertypes "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	tokenfactorytypes "github.com/bze-alphateam/bze/x/tokenfactory/types"
	tradebintypes "github.com/bze-alphateam/bze/x/tradebin/types"

	"github.com/bze-alphateam/bze-scan/backend/internal/legacytransfer"
	"github.com/bze-alphateam/bze-scan/backend/internal/statesync"
	"github.com/bze-alphateam/bze-scan/backend/internal/statesync/denoms"
	"github.com/bze-alphateam/bze-scan/backend/internal/testutil/fakenode"
)

// Recorded mainnet denoms (chain v8.1.1, no halt and no branding queries).
const (
	vdl         = "factory/bze13gzq40che93tgfm9kzmkpjamah5nj0j73pyhqk/uvdl"
	vdlCreator  = "bze13gzq40che93tgfm9kzmkpjamah5nj0j73pyhqk"
	mars        = "factory/bze15pqjgk4la0mfphwddce00d05n3th3u66n3ptcv/2MARS"
	marsAdmin   = "bze15pqjgk4la0mfphwddce00d05n3th3u66n3ptcv"
	usdc        = "ibc/6490A7EAB61059BFC1CDDEB05917DD70BDF3A611654162A1A47DB930D40D8AF4"
	ctlNoSupply = "factory/bze1972aqfzdg29ugjln74edx0xvcg4ehvysjptk77/1000000000"
	vdlLP       = "ulp_factory/bze13gzq40che93tgfm9kzmkpjamah5nj0j73pyhqk/uvdl_ubze"
	usdcLP      = "ulp_" + usdc + "_ubze"
	photon      = "ibc/82931180F0962712BFABB189083A94C77EA90E269ABFC6D310AF922B2B14E011"
	photonLP    = "ulp_" + photon + "_ubze" // absent from the hand-written pool list
	corey       = "factory/bze1f0qgels0eu96ev6a67znu70q7rquy9eragn8nw/ucorey"
	recorded    = 29 // 28 with supply, plus one with metadata only
)

func TestKind(t *testing.T) {
	for denom, want := range map[string]string{
		"ubze":                 denoms.KindNative,
		vdl:                    denoms.KindFactory,
		usdc:                   denoms.KindIBC,
		vdlLP:                  denoms.KindLP,
		"ulp/0A1B2C":           denoms.KindLP,
		"uatom":                denoms.KindUnknown,
		"factory":              denoms.KindUnknown,
		"lp_factory/x/uvdl_ub": denoms.KindUnknown, // the display unit, never a balance
	} {
		assert.Equal(t, want, denoms.Kind(denom), denom)
	}
}

// fakeNode answers the bank, tokenfactory and tradebin queries from the
// recorded fixtures, counting the calls.
type fakeNode struct {
	t *testing.T

	mu    sync.Mutex
	calls map[string]int
	err   error
	// halted answers HaltedDenoms (chain v8.2.0) instead of Unimplemented.
	halted []string
	// pages splits TotalSupply in two pages.
	pages bool
	// pools answers AllLiquidityPools instead of the hand-written fixture;
	// noPools answers Unimplemented.
	pools   []tradebintypes.LiquidityPool
	noPools bool
	// configs answers DenomConfig per denom (the defaults for the others);
	// mintable lists the denoms whose authority says mintable; noConfig
	// answers DenomConfig Unimplemented (chain v8.2.x).
	configs  map[string]tokenfactorytypes.DenomConfig
	mintable map[string]bool
	noConfig bool
	// noAuthority answers DenomAuthority NotFound.
	noAuthority bool
}

func newFakeNode(t *testing.T) *fakeNode { return &fakeNode{t: t, calls: map[string]int{}} }

func (n *fakeNode) count(m string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls[m]++
	return n.err
}

func (n *fakeNode) callsOf(m string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.calls[m]
}

func (n *fakeNode) TotalSupply(_ context.Context, in *banktypes.QueryTotalSupplyRequest, _ ...grpc.CallOption) (*banktypes.QueryTotalSupplyResponse, error) {
	if err := n.count("TotalSupply"); err != nil {
		return nil, err
	}
	var resp banktypes.QueryTotalSupplyResponse
	fakenode.LoadGRPCFixture(n.t, "bank", "TotalSupply", "", &resp)
	resp.Pagination.NextKey = nil
	if n.pages {
		half := len(resp.Supply) / 2
		if string(in.Pagination.Key) == "page2" {
			resp.Supply = resp.Supply[half:]
		} else {
			resp.Supply = resp.Supply[:half]
			resp.Pagination.NextKey = []byte("page2")
		}
	}
	return &resp, nil
}

func (n *fakeNode) SupplyOf(_ context.Context, in *banktypes.QuerySupplyOfRequest, _ ...grpc.CallOption) (*banktypes.QuerySupplyOfResponse, error) {
	if err := n.count("SupplyOf"); err != nil {
		return nil, err
	}
	var resp banktypes.QuerySupplyOfResponse
	fakenode.LoadGRPCFixture(n.t, "bank", "SupplyOf", url.PathEscape(in.Denom), &resp)
	return &resp, nil
}

func (n *fakeNode) DenomsMetadata(context.Context, *banktypes.QueryDenomsMetadataRequest, ...grpc.CallOption) (*banktypes.QueryDenomsMetadataResponse, error) {
	if err := n.count("DenomsMetadata"); err != nil {
		return nil, err
	}
	var resp banktypes.QueryDenomsMetadataResponse
	fakenode.LoadGRPCFixture(n.t, "bank", "DenomsMetadata", "", &resp)
	return &resp, nil
}

func (n *fakeNode) DenomMetadataByQueryString(_ context.Context, in *banktypes.QueryDenomMetadataByQueryStringRequest, _ ...grpc.CallOption) (*banktypes.QueryDenomMetadataByQueryStringResponse, error) {
	if err := n.count("DenomMetadata"); err != nil {
		return nil, err
	}
	key := url.PathEscape(in.Denom)
	if strings.Contains(string(fakenode.ReadGRPCFixture(n.t, "bank", "DenomMetadataByQueryString", key)), `"code": 5`) {
		return nil, status.Error(codes.NotFound, "client metadata for denom "+in.Denom)
	}
	var resp banktypes.QueryDenomMetadataByQueryStringResponse
	fakenode.LoadGRPCFixture(n.t, "bank", "DenomMetadataByQueryString", key, &resp)
	return &resp, nil
}

func (n *fakeNode) DenomAuthority(_ context.Context, in *tokenfactorytypes.QueryDenomAuthorityRequest, _ ...grpc.CallOption) (*tokenfactorytypes.QueryDenomAuthorityResponse, error) {
	if err := n.count("DenomAuthority"); err != nil {
		return nil, err
	}
	if n.noAuthority {
		return nil, status.Error(codes.NotFound, "not a factory denom")
	}
	var resp tokenfactorytypes.QueryDenomAuthorityResponse
	fakenode.LoadGRPCFixture(n.t, "tokenfactory", "DenomAuthority", url.PathEscape(in.Denom), &resp)
	if resp.DenomAuthority != nil {
		resp.DenomAuthority.Mintable = n.mintable[in.Denom]
	}
	return &resp, nil
}

func (n *fakeNode) DenomConfig(_ context.Context, in *tokenfactorytypes.QueryDenomConfigRequest, _ ...grpc.CallOption) (*tokenfactorytypes.QueryDenomConfigResponse, error) {
	if err := n.count("DenomConfig"); err != nil {
		return nil, err
	}
	if n.noConfig {
		return nil, status.Error(codes.Unimplemented, "unknown method DenomConfig")
	}
	cfg, ok := n.configs[in.Denom]
	if !ok {
		cfg = tokenfactorytypes.DenomConfig{TransferFee: sdkmath.LegacyZeroDec(), GasSurcharge: sdkmath.LegacyZeroDec()}
	}
	return &tokenfactorytypes.QueryDenomConfigResponse{Config: cfg}, nil
}

func (n *fakeNode) AllMarkets(context.Context, *tradebintypes.QueryAllMarketsRequest, ...grpc.CallOption) (*tradebintypes.QueryAllMarketsResponse, error) {
	if err := n.count("AllMarkets"); err != nil {
		return nil, err
	}
	var resp tradebintypes.QueryAllMarketsResponse
	fakenode.LoadGRPCFixture(n.t, "tradebin", "AllMarkets", "", &resp)
	return &resp, nil
}

func (n *fakeNode) HaltedDenoms(context.Context, *tradebintypes.QueryHaltedDenomsRequest, ...grpc.CallOption) (*tradebintypes.QueryHaltedDenomsResponse, error) {
	if err := n.count("HaltedDenoms"); err != nil {
		return nil, err
	}
	if n.halted == nil {
		return nil, status.Error(codes.Unimplemented, "unknown method HaltedDenoms")
	}
	return &tradebintypes.QueryHaltedDenomsResponse{Denoms: n.halted}, nil
}

func (n *fakeNode) AllLiquidityPools(context.Context, *tradebintypes.QueryAllLiquidityPoolsRequest, ...grpc.CallOption) (*tradebintypes.QueryAllLiquidityPoolsResponse, error) {
	if err := n.count("AllLiquidityPools"); err != nil {
		return nil, err
	}
	if n.noPools {
		return nil, status.Error(codes.Unimplemented, "unknown method AllLiquidityPools")
	}
	if n.pools != nil {
		return &tradebintypes.QueryAllLiquidityPoolsResponse{List: n.pools}, nil
	}
	var resp tradebintypes.QueryAllLiquidityPoolsResponse
	fakenode.LoadGRPCFixture(n.t, "tradebin", "AllLiquidityPools", "", &resp)
	return &resp, nil
}

// fakeStore keeps the snapshots.
type fakeStore struct {
	mu    sync.Mutex
	snaps []denoms.Snapshot
	err   error
}

func (s *fakeStore) Save(_ context.Context, snap denoms.Snapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.snaps = append(s.snaps, snap)
	return nil
}

func (s *fakeStore) last(t *testing.T) denoms.Snapshot {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	require.NotEmpty(t, s.snaps)
	return s.snaps[len(s.snaps)-1]
}

func newSet(t *testing.T) (*denoms.Set, *fakeNode, *fakeStore) {
	n, st := newFakeNode(t), &fakeStore{}
	return denoms.New(denoms.Deps{Bank: n, TokenFactory: n, Tradebin: n, Store: st}, 0), n, st
}

func byDenom(snap denoms.Snapshot) map[string]denoms.Denom {
	out := map[string]denoms.Denom{}
	for _, d := range snap.Denoms {
		out[d.Denom] = d
	}
	return out
}

func TestFullResyncMapsTheRecordedDenoms(t *testing.T) {
	set, n, st := newSet(t)
	n.pages = true
	assert.Equal(t, statesync.Denoms, set.Name())
	assert.Equal(t, denoms.DefaultInterval, set.Interval())

	require.NoError(t, set.FullResync(context.Background()))
	snap := st.last(t)
	assert.True(t, snap.Full)
	require.Len(t, snap.Denoms, recorded, "every denom with a supply or metadata, both pages")
	rows := byDenom(snap)

	bze := rows["ubze"]
	assert.Equal(t, denoms.KindNative, bze.Kind)
	assert.Equal(t, "BZE", bze.Symbol, "the native denom has no bank metadata: the chain's constants")
	assert.Equal(t, 6, bze.Exponent)
	assert.Nil(t, bze.Metadata)
	assert.NotEqual(t, "0", bze.Supply)

	v := rows[vdl]
	assert.Equal(t, denoms.KindFactory, v.Kind)
	assert.Equal(t, "VDL", v.Symbol)
	assert.Equal(t, 6, v.Exponent, "the display unit's exponent")
	assert.Equal(t, vdlCreator, v.Creator)
	assert.Empty(t, v.Admin, "renounced")
	assert.Equal(t, "20983185271838", v.Supply)
	assert.Contains(t, v.Markets, vdl+"/ubze")
	assert.False(t, v.Halted)
	assert.Equal(t, "VDL", metadataField(t, v.Metadata, "display"), "the raw metadata is kept")

	assert.Equal(t, marsAdmin, rows[mars].Admin)

	u := rows[usdc]
	assert.Equal(t, denoms.KindIBC, u.Kind)
	assert.Equal(t, 0, u.Exponent, "ibc-go's placeholder lists no display unit and no registry asset: the chain's 0, as the apps read it")
	assert.Equal(t, 0, rows[photon].Exponent)
	assert.Empty(t, u.Creator)

	lp := rows[vdlLP]
	assert.Equal(t, denoms.KindLP, lp.Kind)
	assert.Equal(t, vdl, lp.LPBase, "the pool's assets")
	assert.Equal(t, "ubze", lp.LPQuote)
	assert.Equal(t, "VDL/BZE LP", lp.Symbol, "named after the assets' symbols, as the dapps do")
	assert.Equal(t, "VDL/BZE LP Shares", lp.Name)
	assert.Equal(t, denoms.LPExponent, lp.Exponent, "12 as the BZE apps show it, not the metadata's 6")
	assert.Equal(t, "UUSDC/BZE LP", rows[usdcLP].Symbol, "the IBC asset's placeholder symbol without a lookup")
	assert.Equal(t, photon, rows[photonLP].LPBase, "not in the pool list: the legacy denom is split")
	assert.Equal(t, "ubze", rows[photonLP].LPQuote)
	assert.Equal(t, "UPHOTON/BZE LP", rows[photonLP].Symbol)
	assert.Empty(t, u.LPBase, "only LP denoms have a pair")

	assert.Equal(t, "0", rows[ctlNoSupply].Supply, "metadata without supply")
	for _, d := range snap.Denoms {
		assert.NotNil(t, d.Markets, d.Denom)
	}

	assert.Equal(t, 2, n.callsOf("TotalSupply"))
	assert.Equal(t, 6, n.callsOf("DenomAuthority"), "one per factory denom")
	assert.Equal(t, 1, n.callsOf("HaltedDenoms"), "Unimplemented on v8.1.1: nothing halted")
}

// metadataField reads one field of the stored metadata JSON.
func metadataField(t *testing.T, raw []byte, key string) any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	return m[key]
}

func TestHaltedDenomsOnAV820Node(t *testing.T) {
	set, n, st := newSet(t)
	n.halted = []string{usdc}
	require.NoError(t, set.FullResync(context.Background()))
	rows := byDenom(st.last(t))
	assert.True(t, rows[usdc].Halted)
	assert.False(t, rows[vdl].Halted)
}

func TestResyncOne(t *testing.T) {
	set, n, st := newSet(t)
	require.NoError(t, set.ResyncOne(context.Background(), vdl))
	snap := st.last(t)
	assert.False(t, snap.Full)
	require.Len(t, snap.Denoms, 1)
	d := snap.Denoms[0]
	assert.Equal(t, "VDL", d.Symbol)
	assert.Equal(t, 6, d.Exponent)
	assert.Equal(t, "20983185271838", d.Supply)
	assert.Equal(t, 1, n.callsOf("DenomAuthority"))
	assert.Zero(t, n.callsOf("TotalSupply"))

	require.NoError(t, set.ResyncOne(context.Background(), "ubze"))
	d = st.last(t).Denoms[0]
	assert.Equal(t, "BZE", d.Symbol, "metadata NotFound: the native constants")
	assert.Nil(t, d.Metadata)
	assert.Equal(t, 1, n.callsOf("DenomAuthority"), "not a factory denom")

	require.NoError(t, set.ResyncOne(context.Background(), statesync.All))
	assert.True(t, st.last(t).Full)
}

func TestSeenDenomsAreResyncedOnlyWhenUnknown(t *testing.T) {
	set, _, _ := newSet(t)
	assert.Equal(t, denoms.SeenKey(usdc), set.Canonical(denoms.SeenKey(usdc)), "nothing known before the first full resync")
	assert.Equal(t, vdl, set.Canonical(vdl), "a dirty denom is always resynced")
	assert.Empty(t, denoms.SeenKey(""))

	require.NoError(t, set.ResyncOne(context.Background(), denoms.SeenKey(usdc)))
	assert.Equal(t, denoms.SeenKey(usdc), set.Canonical(denoms.SeenKey(usdc)), "a single resync teaches nothing yet")

	require.NoError(t, set.FullResync(context.Background()))
	assert.Empty(t, set.Canonical(denoms.SeenKey(usdc)), "known: no resync")
	assert.Equal(t, "ibc/NEW", set.Canonical(denoms.SeenKey("ibc/NEW")), "unknown: resynced")
	assert.Equal(t, vdl, set.Canonical(vdl))
}

func TestANewDenomBecomesKnownAfterItsResync(t *testing.T) {
	// The bank lists one denom at the full resync; a new one appears later.
	n := newFakeNode(t)
	set := denoms.New(denoms.Deps{Bank: supplyOnly{n, sdk.NewCoin(vdl, sdkmath.NewInt(5))}, TokenFactory: n, Tradebin: n, Store: &fakeStore{}}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	assert.Equal(t, usdc, set.Canonical(denoms.SeenKey(usdc)))

	require.NoError(t, set.ResyncOne(context.Background(), usdc))
	assert.Empty(t, set.Canonical(denoms.SeenKey(usdc)))
}

// supplyOnly answers TotalSupply with one coin and lists no metadata.
type supplyOnly struct {
	*fakeNode
	coin sdk.Coin
}

func (s supplyOnly) TotalSupply(context.Context, *banktypes.QueryTotalSupplyRequest, ...grpc.CallOption) (*banktypes.QueryTotalSupplyResponse, error) {
	return &banktypes.QueryTotalSupplyResponse{Supply: sdk.NewCoins(s.coin)}, nil
}

func (s supplyOnly) DenomsMetadata(context.Context, *banktypes.QueryDenomsMetadataRequest, ...grpc.CallOption) (*banktypes.QueryDenomsMetadataResponse, error) {
	return &banktypes.QueryDenomsMetadataResponse{}, nil
}

func TestFailuresKeepTheRows(t *testing.T) {
	set, n, st := newSet(t)
	n.err = errors.New("node down")
	require.ErrorContains(t, set.FullResync(context.Background()), "node down")
	require.ErrorContains(t, set.ResyncOne(context.Background(), vdl), "node down")
	assert.Empty(t, st.snaps)

	n.err = nil
	st.err = errors.New("db down")
	require.ErrorContains(t, set.FullResync(context.Background()), "db down")
	assert.Equal(t, denoms.SeenKey(usdc), set.Canonical(denoms.SeenKey(usdc)), "a failed save teaches nothing")
}

// Denom answers the recorded traces of the IBC denoms (chain v8.3.0).
func (n *fakeNode) Denom(_ context.Context, in *ibctransfertypes.QueryDenomRequest, _ ...grpc.CallOption) (*ibctransfertypes.QueryDenomResponse, error) {
	if err := n.count("Denom"); err != nil {
		return nil, err
	}
	var resp ibctransfertypes.QueryDenomResponse
	fakenode.LoadGRPCFixture(n.t, "transfer", "Denom", in.Hash, &resp)
	return &resp, nil
}

// DenomTrace is the old query: a v8.3.0 node does not answer it, and the
// set only asks it after Denom was Unimplemented.
func (n *fakeNode) DenomTrace(context.Context, *legacytransfer.QueryDenomTraceRequest, ...grpc.CallOption) (*legacytransfer.QueryDenomTraceResponse, error) {
	n.t.Error("DenomTrace asked although Denom answered")
	return nil, status.Error(codes.Unimplemented, "unknown method DenomTrace")
}

// fakeLookup answers the channels and the registry cache from maps.
type fakeLookup struct {
	channels map[string]string
	assets   map[string]*denoms.RegistryAsset // "chain|base"
	names    map[string]string                // registry name → chain id
}

func (l *fakeLookup) ChannelChains(context.Context) (map[string]string, error) {
	return l.channels, nil
}

func (l *fakeLookup) Asset(_ context.Context, chainID, base string) (*denoms.RegistryAsset, error) {
	return l.assets[chainID+"|"+base], nil
}

func (l *fakeLookup) ChainID(_ context.Context, name string) (string, error) {
	return l.names[name], nil
}

// publisher records what the set asks of the other sets.
type publisher struct{ keys []string }

func (p *publisher) Publish(d statesync.Dirty) {
	p.keys = append(p.keys, d.Keys(statesync.ChainRegistry)...)
}

// Recorded multi-hop denoms: ATONE through Osmosis, a cw20 through Osmosis
// and Juno.
const (
	atoneViaOsmosis = "ibc/E7CF15949EE673E0BD3F5AA7D711DD0A6C22992E7E5714A174DCEA289EB696A1"
	cw20ViaJuno     = "ibc/12C0B8B561AFCFDA3C73DEE0F7F84AA2B860D48493C27E8E81A5D14724FAB08B"
	atom            = "ibc/5FEB332D2B121921C792F1A0DBF7C3163FF205337B4AFE6E14F69E8E49545F49"
)

func six() *int { e := 6; return &e }

func ibcSet(t *testing.T, l *fakeLookup) (*denoms.Set, *fakeStore, *publisher) {
	n, st, p := newFakeNode(t), &fakeStore{}, &publisher{}
	return denoms.New(denoms.Deps{Bank: n, TokenFactory: n, Tradebin: n, Store: st, Transfer: n, Lookup: l, Misses: p,
		Logos: &fakeLogos{}}, 0), st, p
}

func TestIBCDenomsAreTracedEvenWithoutChannels(t *testing.T) {
	set, st, p := ibcSet(t, &fakeLookup{})
	require.NoError(t, set.FullResync(context.Background()))
	u := byDenom(st.last(t))[usdc]
	assert.Equal(t, "transfer/channel-3", u.IBCPath)
	assert.Equal(t, "uusdc", u.IBCBaseDenom)
	assert.Empty(t, u.OriginChainID, "channel-3's chain is not known before the channels sync")
	assert.Equal(t, "UUSDC", u.Symbol, "ibc-go's placeholder metadata until the origin is known")
	assert.Empty(t, p.keys, "nothing to ask of the registry")
}

func TestIBCDenomsTakeTheRegistryAssetOfTheirOrigin(t *testing.T) {
	l := &fakeLookup{
		channels: map[string]string{"channel-3": "noble-1", "channel-11": "cosmoshub-4"},
		assets: map[string]*denoms.RegistryAsset{
			"noble-1|uusdc": {Symbol: "USDC", Name: "USD Coin", Exponent: six(), LogoURL: "https://x/usdc.png"},
		},
	}
	set, st, p := ibcSet(t, l)
	require.NoError(t, set.FullResync(context.Background()))
	rows := byDenom(st.last(t))

	u := rows[usdc]
	assert.Equal(t, "noble-1", u.OriginChainID)
	assert.Equal(t, "USDC", u.Symbol, "the registry wins over ibc-go's placeholder metadata")
	assert.Equal(t, "USD Coin", u.Name)
	assert.Equal(t, 6, u.Exponent)
	assert.Equal(t, "https://x/usdc.png", u.LogoURL)
	assert.Contains(t, u.Description, "IBC token from", "the bank's description stays")

	a := rows[atom]
	assert.Equal(t, "cosmoshub-4", a.OriginChainID, "the origin is known even when its asset is not cached")
	assert.Equal(t, "UATOM", a.Symbol)
	assert.Equal(t, 0, a.Exponent, "no registry asset, placeholder metadata: the chain's 0, not 6")
	assert.Equal(t, []string{"cosmoshub-4"}, p.keys, "the missing asset asks for its chain")
}

func TestAMultiHopDenomIsFollowedToItsHomeChain(t *testing.T) {
	// On Osmosis, ATONE that came from AtomOne over channel-94814.
	onOsmosis := denoms.IBCDenom("transfer/channel-94814/uatone")
	l := &fakeLookup{
		channels: map[string]string{"channel-0": "osmosis-1"},
		assets: map[string]*denoms.RegistryAsset{
			"osmosis-1|" + onOsmosis: {Symbol: "ATONE", Traces: json.RawMessage(
				`[{"type":"ibc","counterparty":{"chain_name":"atomone","base_denom":"uatone","channel_id":"channel-2"}}]`)},
			"atomone-1|uatone": {Symbol: "ATONE", Name: "AtomOne", Exponent: six()},
		},
		names: map[string]string{"atomone": "atomone-1"},
	}
	set, st, p := ibcSet(t, l)
	require.NoError(t, set.FullResync(context.Background()))
	rows := byDenom(st.last(t))

	a := rows[atoneViaOsmosis]
	assert.Equal(t, "transfer/channel-0/transfer/channel-94814", a.IBCPath)
	assert.Equal(t, "atomone-1", a.OriginChainID, "the home chain, not the first hop")
	assert.Equal(t, "uatone", a.IBCBaseDenom)
	assert.Equal(t, "ATONE", a.Symbol)
	assert.Equal(t, 6, a.Exponent)
	assert.Equal(t, "osmosis-1", a.ViaChainID, "the first hop's chain")
	assert.Empty(t, rows[usdc].ViaChainID, "one hop: no via chain")

	c := rows[cw20ViaJuno]
	assert.Equal(t, "osmosis-1", c.OriginChainID, "unresolved: the first hop's chain")
	assert.Equal(t, "cw20:juno1rws84uz7969aaa7pej303udhlkt3j9ca0l3egpcae98jwak9quzq8szn2l", c.IBCBaseDenom, "and the raw base denom")
	assert.Contains(t, p.keys, "osmosis-1", "the first hop chain's asset is missing")
	assert.Equal(t, "osmosis-1", c.ViaChainID, "unresolved, still multi-hop")
}

func TestAMultiHopDenomWhoseHomeChainIsNotCachedAsksForItByName(t *testing.T) {
	onOsmosis := denoms.IBCDenom("transfer/channel-94814/uatone")
	l := &fakeLookup{
		channels: map[string]string{"channel-0": "osmosis-1"},
		assets: map[string]*denoms.RegistryAsset{"osmosis-1|" + onOsmosis: {Traces: json.RawMessage(
			`[{"type":"ibc","counterparty":{"chain_name":"atomone","base_denom":"uatone"}}]`)}},
	}
	set, st, p := ibcSet(t, l)
	require.NoError(t, set.FullResync(context.Background()))
	a := byDenom(st.last(t))[atoneViaOsmosis]
	assert.Equal(t, "osmosis-1", a.OriginChainID)
	assert.Contains(t, p.keys, statesync.RegistryNameKey("atomone"))

	// Once the registry set cached AtomOne but not the asset, the chain is
	// asked for by its id.
	l.names = map[string]string{"atomone": "atomone-1"}
	p.keys = nil
	require.NoError(t, set.FullResync(context.Background()))
	assert.Contains(t, p.keys, "atomone-1")
	assert.NotContains(t, p.keys, statesync.RegistryNameKey("atomone"))
}

func TestIBCDenom(t *testing.T) {
	assert.Equal(t, usdc, denoms.IBCDenom("transfer/channel-3/uusdc"))
	assert.Equal(t, atom, denoms.IBCDenom("transfer/channel-11/uatom"))
}

func TestATraceTheNodeDoesNotKnowLeavesTheDenomUntraced(t *testing.T) {
	n, st := newFakeNode(t), &fakeStore{}
	set := denoms.New(denoms.Deps{Bank: n, TokenFactory: n, Tradebin: n, Store: st, Transfer: noTrace{}}, 0)
	require.NoError(t, set.ResyncOne(context.Background(), usdc))
	assert.Empty(t, byDenom(st.last(t))[usdc].IBCPath)

	failing := denoms.New(denoms.Deps{Bank: n, TokenFactory: n, Tradebin: n, Store: st, Transfer: brokenTrace{}}, 0)
	require.Error(t, failing.ResyncOne(context.Background(), usdc))
}

// noTrace knows no trace on either query.
type noTrace struct{}

func (noTrace) Denom(context.Context, *ibctransfertypes.QueryDenomRequest, ...grpc.CallOption) (*ibctransfertypes.QueryDenomResponse, error) {
	return nil, status.Error(codes.NotFound, "no trace")
}

func (noTrace) DenomTrace(context.Context, *legacytransfer.QueryDenomTraceRequest, ...grpc.CallOption) (*legacytransfer.QueryDenomTraceResponse, error) {
	return nil, status.Error(codes.NotFound, "no trace")
}

type brokenTrace struct{}

func (brokenTrace) Denom(context.Context, *ibctransfertypes.QueryDenomRequest, ...grpc.CallOption) (*ibctransfertypes.QueryDenomResponse, error) {
	return nil, errors.New("node down")
}

func (brokenTrace) DenomTrace(context.Context, *legacytransfer.QueryDenomTraceRequest, ...grpc.CallOption) (*legacytransfer.QueryDenomTraceResponse, error) {
	return nil, errors.New("node down")
}

// oldNode is a node of a network before chain v8.3.0: no Denom query, the
// recorded DenomTrace answers instead.
type oldNode struct {
	*fakeNode
	denomCalls, traceCalls int
}

func (o *oldNode) Denom(context.Context, *ibctransfertypes.QueryDenomRequest, ...grpc.CallOption) (*ibctransfertypes.QueryDenomResponse, error) {
	o.denomCalls++
	return nil, status.Error(codes.Unimplemented, "unknown method Denom for service ibc.applications.transfer.v1.Query")
}

func (o *oldNode) DenomTrace(ctx context.Context, in *legacytransfer.QueryDenomTraceRequest, _ ...grpc.CallOption) (*legacytransfer.QueryDenomTraceResponse, error) {
	o.traceCalls++
	// The recorded traces are the Denom answers; the old answer is the same
	// data as one path string.
	d, err := o.fakeNode.Denom(ctx, &ibctransfertypes.QueryDenomRequest{Hash: in.Hash})
	require.NoError(o.t, err)
	hops := make([]string, 0, 2*len(d.Denom.Trace))
	for _, h := range d.Denom.Trace {
		hops = append(hops, h.PortId, h.ChannelId)
	}
	return &legacytransfer.QueryDenomTraceResponse{DenomTrace: &legacytransfer.DenomTrace{Path: strings.Join(hops, "/"), BaseDenom: d.Denom.Base}}, nil
}

// A node that has not upgraded to chain v8.3.0 answers Denom Unimplemented:
// the old DenomTrace query gives every IBC denom the same stored trace.
func TestAnOldNodeIsAskedForTheDenomTrace(t *testing.T) {
	n, current := newFakeNode(t), &fakeStore{}
	old, fallback := &oldNode{fakeNode: n}, &fakeStore{}
	require.NoError(t, denoms.New(denoms.Deps{Bank: n, TokenFactory: n, Tradebin: n, Store: current, Transfer: n}, 0).FullResync(context.Background()))
	require.NoError(t, denoms.New(denoms.Deps{Bank: n, TokenFactory: n, Tradebin: n, Store: fallback, Transfer: old}, 0).FullResync(context.Background()))

	want, got := byDenom(current.last(t)), byDenom(fallback.last(t))
	traced := 0
	for d, row := range want {
		if row.IBCPath == "" {
			continue
		}
		traced++
		assert.Equal(t, row.IBCPath, got[d].IBCPath, d)
		assert.Equal(t, row.IBCBaseDenom, got[d].IBCBaseDenom, d)
	}
	assert.Equal(t, 19, traced)
	assert.Equal(t, 19, old.denomCalls)
	assert.Equal(t, 19, old.traceCalls, "each Unimplemented Denom falls back once")
}

// The Denom answer maps to the stored path: the hops joined as
// port/channel pairs, the base denom as is, a multi-hop path included.
func TestTheDenomHopsBecomeThePath(t *testing.T) {
	set, st, _ := ibcSet(t, &fakeLookup{})
	require.NoError(t, set.FullResync(context.Background()))
	row := byDenom(st.last(t))[cw20ViaJuno]
	assert.Equal(t, "transfer/channel-0/transfer/channel-169", row.IBCPath)
	assert.Equal(t, "cw20:juno1rws84uz7969aaa7pej303udhlkt3j9ca0l3egpcae98jwak9quzq8szn2l", row.IBCBaseDenom)
}

// withSupply is the recorded bank with coins added to the total supply.
type withSupply struct {
	*fakeNode
	coins []sdk.Coin
}

func (w withSupply) TotalSupply(ctx context.Context, in *banktypes.QueryTotalSupplyRequest, opts ...grpc.CallOption) (*banktypes.QueryTotalSupplyResponse, error) {
	resp, err := w.fakeNode.TotalSupply(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	resp.Supply = append(resp.Supply, w.coins...)
	return resp, nil
}

func TestAHashedLPDenomTakesItsPairFromThePoolOnly(t *testing.T) {
	coreyLP := tradebintypes.GetLpDenom(corey + "_ubze") // in the hand-written pool list
	unknownLP := tradebintypes.GetLpDenom("abc_def")     // in no pool
	n, st := newFakeNode(t), &fakeStore{}
	bank := withSupply{n, []sdk.Coin{sdk.NewCoin(coreyLP, sdkmath.NewInt(7)), sdk.NewCoin(unknownLP, sdkmath.NewInt(9))}}
	set := denoms.New(denoms.Deps{Bank: bank, TokenFactory: n, Tradebin: n, Store: st}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	rows := byDenom(st.last(t))

	c := rows[coreyLP]
	assert.Equal(t, denoms.KindLP, c.Kind)
	assert.Equal(t, corey, c.LPBase)
	assert.Equal(t, "ubze", c.LPQuote)
	assert.Equal(t, "COREY/BZE LP", c.Symbol)
	assert.Equal(t, "COREY/BZE LP Shares", c.Name)

	u := rows[unknownLP]
	assert.Empty(t, u.LPBase, "a hash is never split")
	assert.Empty(t, u.LPQuote)
	assert.Empty(t, u.Symbol, "no pair: the names stay")
}

func TestAnLPWhoseAssetHasNoSymbolKeepsItsNames(t *testing.T) {
	set, n, st := newSet(t)
	n.pools = []tradebintypes.LiquidityPool{
		{Base: "factory/bze1nobody/unone", Quote: "ubze", LpDenom: vdlLP}, // an asset the bank does not list
	}
	require.NoError(t, set.FullResync(context.Background()))
	lp := byDenom(st.last(t))[vdlLP]
	assert.Equal(t, "factory/bze1nobody/unone", lp.LPBase, "the pool wins over the legacy denom")
	assert.Empty(t, lp.Symbol)
	assert.Empty(t, lp.Name)
}

func TestANodeWithoutPoolsSplitsTheLegacyDenoms(t *testing.T) {
	set, n, st := newSet(t)
	n.noPools = true
	require.NoError(t, set.FullResync(context.Background()))
	lp := byDenom(st.last(t))[vdlLP]
	assert.Equal(t, vdl, lp.LPBase)
	assert.Equal(t, "ubze", lp.LPQuote)
	assert.Equal(t, "VDL/BZE LP", lp.Symbol)

	n.noPools, n.err = false, errors.New("node down")
	require.ErrorContains(t, set.FullResync(context.Background()), "node down")
}

func TestTheLegacyFallbackNeedsExactlyTwoAssets(t *testing.T) {
	odd := "ulp_factory/bze1x/u_a_ubze" // three parts after the prefix
	n, st := newFakeNode(t), &fakeStore{}
	n.pools = []tradebintypes.LiquidityPool{}
	bank := withSupply{n, []sdk.Coin{sdk.NewCoin(odd, sdkmath.NewInt(1))}}
	set := denoms.New(denoms.Deps{Bank: bank, TokenFactory: n, Tradebin: n, Store: st}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	assert.Empty(t, byDenom(st.last(t))[odd].LPBase)
}

// listedBank answers the single-denom bank queries from the recorded lists.
type listedBank struct{ *fakeNode }

func (b listedBank) DenomMetadataByQueryString(ctx context.Context, in *banktypes.QueryDenomMetadataByQueryStringRequest, _ ...grpc.CallOption) (*banktypes.QueryDenomMetadataByQueryStringResponse, error) {
	all, err := b.DenomsMetadata(ctx, &banktypes.QueryDenomsMetadataRequest{})
	if err != nil {
		return nil, err
	}
	for _, m := range all.Metadatas {
		if m.Base == in.Denom {
			return &banktypes.QueryDenomMetadataByQueryStringResponse{Metadata: m}, nil
		}
	}
	return nil, status.Error(codes.NotFound, "no metadata")
}

func (b listedBank) SupplyOf(ctx context.Context, in *banktypes.QuerySupplyOfRequest, _ ...grpc.CallOption) (*banktypes.QuerySupplyOfResponse, error) {
	all, err := b.TotalSupply(ctx, &banktypes.QueryTotalSupplyRequest{})
	if err != nil {
		return nil, err
	}
	return &banktypes.QuerySupplyOfResponse{Amount: sdk.NewCoin(in.Denom, all.Supply.AmountOf(in.Denom))}, nil
}

func TestResyncingAnLPAloneResolvesItsAssetsForTheName(t *testing.T) {
	n, st := newFakeNode(t), &fakeStore{}
	set := denoms.New(denoms.Deps{Bank: listedBank{n}, TokenFactory: n, Tradebin: n, Store: st}, 0)
	require.NoError(t, set.ResyncOne(context.Background(), vdlLP))
	snap := st.last(t)
	require.Len(t, snap.Denoms, 1, "the assets are read, not saved")
	assert.Equal(t, "VDL/BZE LP", snap.Denoms[0].Symbol)
	assert.Equal(t, "VDL/BZE LP Shares", snap.Denoms[0].Name)
	assert.Equal(t, vdl, snap.Denoms[0].LPBase)
}

// Native and Factory denoms carry no logo in their bank metadata on mainnet:
// they take their asset's in the registry of the explorer's own chain.
func TestNativeAndFactoryDenomsTakeTheirChainsRegistryLogo(t *testing.T) {
	l := &fakeLookup{assets: map[string]*denoms.RegistryAsset{
		"beezee-1|ubze":   {Symbol: "BZE", LogoURL: "https://x/bze.png"},
		"beezee-1|" + vdl: {Symbol: "VDL", LogoURL: "https://x/vdl.png"},
		"noble-1|ubze":    {LogoURL: "https://x/wrong.png"},
	}}
	n, st := newFakeNode(t), &fakeStore{}
	set := denoms.New(denoms.Deps{Bank: n, TokenFactory: n, Tradebin: n, Store: st, Transfer: n, Lookup: l, ChainID: "beezee-1",
		Logos: &fakeLogos{}}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	rows := byDenom(st.last(t))
	assert.Equal(t, "https://x/bze.png", rows["ubze"].LogoURL)
	assert.Equal(t, "BZE", rows["ubze"].Symbol, "only the logo is taken")
	assert.Equal(t, "https://x/vdl.png", rows[vdl].LogoURL)
	assert.Empty(t, rows[corey].LogoURL, "not in the registry")

	// Without the chain id nothing is looked up.
	st = &fakeStore{}
	require.NoError(t, denoms.New(denoms.Deps{Bank: n, TokenFactory: n, Tradebin: n, Store: st, Transfer: n, Lookup: l,
		Logos: &fakeLogos{}}, 0).
		FullResync(context.Background()))
	assert.Empty(t, byDenom(st.last(t))["ubze"].LogoURL)
}

// assetLists records the asset list rebuilds the set asks for.
type assetLists struct{ n int }

func (a *assetLists) Publish(d statesync.Dirty) {
	if slices.Equal(d.Keys(statesync.AssetList), []string{statesync.All}) {
		a.n++
	}
}

// Every write asks for an asset list rebuild; a failed one does not.
func TestEveryWriteRebuildsTheAssetList(t *testing.T) {
	n, st := newFakeNode(t), &fakeStore{}
	lists := &assetLists{}
	set := denoms.New(denoms.Deps{Bank: n, TokenFactory: n, Tradebin: n, Store: st, Saved: lists}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	assert.Equal(t, 1, lists.n)
	require.NoError(t, set.ResyncOne(context.Background(), vdl))
	assert.Equal(t, 2, lists.n)

	st.err = errors.New("db down")
	require.Error(t, set.FullResync(context.Background()))
	require.Error(t, set.ResyncOne(context.Background(), vdl))
	assert.Equal(t, 2, lists.n, "nothing written, nothing to rebuild")
}

// bankWith answers TotalSupply with the given coins and DenomsMetadata with
// the given metadata.
type bankWith struct {
	*fakeNode
	coins sdk.Coins
	metas []banktypes.Metadata
}

func (b bankWith) TotalSupply(context.Context, *banktypes.QueryTotalSupplyRequest, ...grpc.CallOption) (*banktypes.QueryTotalSupplyResponse, error) {
	return &banktypes.QueryTotalSupplyResponse{Supply: b.coins}, nil
}

func (b bankWith) DenomsMetadata(context.Context, *banktypes.QueryDenomsMetadataRequest, ...grpc.CallOption) (*banktypes.QueryDenomsMetadataResponse, error) {
	return &banktypes.QueryDenomsMetadataResponse{Metadatas: b.metas}, nil
}

func TestTheNativeDenomKeepsItsExponentWhenItsMetadataListsNoDisplayUnit(t *testing.T) {
	n, st := newFakeNode(t), &fakeStore{}
	bank := bankWith{fakeNode: n, coins: sdk.NewCoins(sdk.NewCoin("ubze", sdkmath.NewInt(5))),
		metas: []banktypes.Metadata{{Base: "ubze", Display: "bze",
			DenomUnits: []*banktypes.DenomUnit{{Denom: "ubze", Exponent: 0}}}}}
	set := denoms.New(denoms.Deps{Bank: bank, TokenFactory: n, Tradebin: n, Store: st}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	bze := byDenom(st.last(t))["ubze"]
	assert.Equal(t, 6, bze.Exponent, "the chain's constants, not the unknown default 0")
	assert.Equal(t, "BZE", bze.Symbol, "the metadata names none: the chain's")
	assert.Equal(t, "BeeZee", bze.Name)

	// A listed display unit still wins.
	bank.metas[0].DenomUnits = append(bank.metas[0].DenomUnits, &banktypes.DenomUnit{Denom: "bze", Exponent: 3})
	bank.metas[0].Symbol = "BZE"
	set = denoms.New(denoms.Deps{Bank: bank, TokenFactory: n, Tradebin: n, Store: st}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	assert.Equal(t, 3, byDenom(st.last(t))["ubze"].Exponent)
}

func TestAFactoryDenomWithoutMetadataGetsTheChainsZero(t *testing.T) {
	n, st := newFakeNode(t), &fakeStore{}
	set := denoms.New(denoms.Deps{Bank: supplyOnly{n, sdk.NewCoin(vdl, sdkmath.NewInt(5))}, TokenFactory: n, Tradebin: n, Store: st}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	assert.Equal(t, 0, byDenom(st.last(t))[vdl].Exponent, "no metadata, no registry: 0 as the apps read it, not 6")
}

func TestAnUnknownIBCExponentHealsAtTheNextFullResync(t *testing.T) {
	l := &fakeLookup{channels: map[string]string{"channel-11": "cosmoshub-4"}, assets: map[string]*denoms.RegistryAsset{}}
	set, st, p := ibcSet(t, l)
	require.NoError(t, set.FullResync(context.Background()))
	assert.Equal(t, 0, byDenom(st.last(t))[atom].Exponent, "no registry asset yet: the chain's 0")
	assert.Contains(t, p.keys, "cosmoshub-4", "the miss asks the chain_registry set")

	// The chain_registry set cached the asset; the next full resync rewrites
	// the exponent.
	l.assets["cosmoshub-4|uatom"] = &denoms.RegistryAsset{Symbol: "ATOM", Name: "Cosmos Hub Atom", Exponent: six()}
	require.NoError(t, set.FullResync(context.Background()))
	a := byDenom(st.last(t))[atom]
	assert.True(t, st.last(t).Full)
	assert.Equal(t, 6, a.Exponent, "the registry's exponent replaces the 0")
	assert.Equal(t, "ATOM", a.Symbol)
}
