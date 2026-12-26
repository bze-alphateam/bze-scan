// Package denoms is the denoms set of the state sync: it rewrites
// explorer.denoms from the local node's bank, tokenfactory and tradebin
// queries. Supply and metadata always come from the node; the explorer never
// computes them from events.
//
// An IBC denom is resolved through the node's denom trace (path and base
// denom), the IBC channel of the path's first hop (its counterparty chain)
// and the chain registry cache (the asset's symbol, name, exponent and logo:
// they win over the bank metadata, which for an IBC voucher is the
// placeholder ibc-go writes on first receipt, exponent 0 and the base
// denom upper-cased as symbol). A multi-hop denom is followed through the
// first hop chain's registry asset and its traces to its home chain; when
// that fails, the first hop's chain and the raw base denom stay. A chain or
// an asset missing from the cache is asked of the chain_registry set. A
// multi-hop denom also keeps its first hop's chain as the via chain. A
// denom whose exponent neither the registry nor real bank metadata gives
// (a chain missing from the registry) gets DefaultExponent, 0: the exponent
// of the chain's own placeholder metadata, which the BZE apps read too.
// The registry's exponent replaces it at the next full resync after the
// chain_registry set has cached the asset.
//
// An LP denom is mapped to its pool's two assets through the tradebin pool
// list (a ulp/<hash> denom, chain v8.2.0+, is the hash of the pool id and
// cannot be reversed); a legacy ulp_<base>_<quote> missing from the list is
// split. It is named after the two assets' symbols, as the BZE dapps do.
package denoms

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cosmos/cosmos-sdk/types/query"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	ibctransfertypes "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	tokenfactorytypes "github.com/bze-alphateam/bze/x/tokenfactory/types"
	tradebintypes "github.com/bze-alphateam/bze/x/tradebin/types"

	"github.com/bze-alphateam/bze-scan/backend/internal/chain"
	"github.com/bze-alphateam/bze-scan/backend/internal/chainregistry"
	"github.com/bze-alphateam/bze-scan/backend/internal/legacytransfer"
	"github.com/bze-alphateam/bze-scan/backend/internal/logourl"
	"github.com/bze-alphateam/bze-scan/backend/internal/statesync"
)

// DefaultInterval is the safety-net period of the set.
const DefaultInterval = time.Hour

// PageLimit is the page size of the list queries.
const PageLimit = 1000

// Kinds of denoms, as the kind column stores them.
const (
	KindNative  = "native"
	KindFactory = "factory"
	KindIBC     = "ibc"
	KindLP      = "lp"
	KindUnknown = "unknown"
)

// LPExponent is a pool share's display exponent, as the BZE apps show it.
const LPExponent = 12

// DefaultExponent is the exponent of a denom whose decimals neither the
// chain registry nor real bank metadata give: 0, as in the placeholder
// metadata ibc-go writes for a voucher, which the BZE apps read the
// decimals from. Prices, amounts and USD values then match the apps'.
const DefaultExponent = 0

// Kind classifies a base denom by its shape: the native denom, a
// tokenfactory denom, an IBC voucher or a tradebin liquidity-pool share
// (ulp/<hash> since chain v8.2.0, ulp_<base>_<quote> before).
func Kind(denom string) string {
	switch {
	case denom == chain.BondDenom:
		return KindNative
	case strings.HasPrefix(denom, "factory/"):
		return KindFactory
	case strings.HasPrefix(denom, "ibc/"):
		return KindIBC
	case strings.HasPrefix(denom, "ulp/"), strings.HasPrefix(denom, "ulp_"):
		return KindLP
	default:
		return KindUnknown
	}
}

// seenPrefix starts the keys of denoms the indexer saw move in a block. The
// set resyncs such a denom only when it does not hold it yet, so a new IBC
// denom appears within a block without every ubze transfer costing a
// resync.
const seenPrefix = "seen:"

// SeenKey is the denoms-set key of a denom seen in a block's coins.
func SeenKey(denom string) string {
	if denom == "" {
		return ""
	}
	return seenPrefix + denom
}

// Bank is the part of the bank query client the set uses;
// banktypes.QueryClient satisfies it.
type Bank interface {
	TotalSupply(ctx context.Context, in *banktypes.QueryTotalSupplyRequest, opts ...grpc.CallOption) (*banktypes.QueryTotalSupplyResponse, error)
	SupplyOf(ctx context.Context, in *banktypes.QuerySupplyOfRequest, opts ...grpc.CallOption) (*banktypes.QuerySupplyOfResponse, error)
	DenomsMetadata(ctx context.Context, in *banktypes.QueryDenomsMetadataRequest, opts ...grpc.CallOption) (*banktypes.QueryDenomsMetadataResponse, error)
	DenomMetadataByQueryString(ctx context.Context, in *banktypes.QueryDenomMetadataByQueryStringRequest, opts ...grpc.CallOption) (*banktypes.QueryDenomMetadataByQueryStringResponse, error)
}

// TokenFactory is the part of the tokenfactory query client the set uses;
// tokenfactorytypes.QueryClient satisfies it.
type TokenFactory interface {
	DenomAuthority(ctx context.Context, in *tokenfactorytypes.QueryDenomAuthorityRequest, opts ...grpc.CallOption) (*tokenfactorytypes.QueryDenomAuthorityResponse, error)
	// DenomConfig is chain v8.3.0's; an older node answers Unimplemented.
	DenomConfig(ctx context.Context, in *tokenfactorytypes.QueryDenomConfigRequest, opts ...grpc.CallOption) (*tokenfactorytypes.QueryDenomConfigResponse, error)
}

// Tradebin is the part of the tradebin query client the set uses;
// tradebintypes.QueryClient satisfies it.
type Tradebin interface {
	AllMarkets(ctx context.Context, in *tradebintypes.QueryAllMarketsRequest, opts ...grpc.CallOption) (*tradebintypes.QueryAllMarketsResponse, error)
	HaltedDenoms(ctx context.Context, in *tradebintypes.QueryHaltedDenomsRequest, opts ...grpc.CallOption) (*tradebintypes.QueryHaltedDenomsResponse, error)
	AllLiquidityPools(ctx context.Context, in *tradebintypes.QueryAllLiquidityPoolsRequest, opts ...grpc.CallOption) (*tradebintypes.QueryAllLiquidityPoolsResponse, error)
}

// Transfer is the part of the IBC transfer query client the set uses: the
// Denom query of ibc-go v10 (nodes on chain v8.3.0 and later) and, for a node
// that has not upgraded yet and answers it Unimplemented, the old DenomTrace
// query. NewTransfer builds both over one connection.
type Transfer interface {
	Denom(ctx context.Context, in *ibctransfertypes.QueryDenomRequest, opts ...grpc.CallOption) (*ibctransfertypes.QueryDenomResponse, error)
	DenomTrace(ctx context.Context, in *legacytransfer.QueryDenomTraceRequest, opts ...grpc.CallOption) (*legacytransfer.QueryDenomTraceResponse, error)
}

type transfer struct {
	ibctransfertypes.QueryClient
	legacytransfer.Client
}

// NewTransfer returns the Transfer of a node connection.
func NewTransfer(cc grpc.ClientConnInterface) Transfer {
	return transfer{QueryClient: ibctransfertypes.NewQueryClient(cc), Client: legacytransfer.NewClient(cc)}
}

// denomTrace is an IBC denom's path of port/channel pairs
// (transfer/channel-0/transfer/channel-169) and its base denom.
type denomTrace struct {
	Path string
	Base string
}

// RegistryAsset is a cached chain-registry asset.
type RegistryAsset struct {
	Symbol   string
	Name     string
	Exponent *int
	LogoURL  string
	Traces   json.RawMessage
}

// Lookup reads what other sets keep: the IBC channels and the chain
// registry cache.
type Lookup interface {
	// ChannelChains maps the transfer channels to their counterparty chain
	// ids; a channel whose chain is not known yet is absent.
	ChannelChains(ctx context.Context) (map[string]string, error)
	// Asset returns the registry asset base of chainID; nil when the cache
	// has none.
	Asset(ctx context.Context, chainID, base string) (*RegistryAsset, error)
	// ChainID returns the chain id of the registry directory name; "" when
	// the cache has none.
	ChainID(ctx context.Context, registryName string) (string, error)
}

// Denom is one explorer.denoms row as the node describes it; first sight
// (created_*) and updated_at are the store's, and the columns of the
// holders and prices are left alone. Empty strings are stored as NULL.
type Denom struct {
	Denom       string
	Symbol      string
	Name        string
	Exponent    int
	Description string
	Kind        string
	// OriginChainID, IBCBaseDenom and IBCPath are an IBC denom's.
	OriginChainID string
	IBCBaseDenom  string
	IBCPath       string
	// ViaChainID is a multi-hop IBC denom's first hop chain (the
	// counterparty of the BZE channel); empty for one hop.
	ViaChainID string
	// LPBase and LPQuote are an LP denom's pool assets; empty when unknown.
	LPBase  string
	LPQuote string
	// Creator is the address in a factory denom.
	Creator string
	// Admin is the factory denom's admin; empty once renounced.
	Admin   string
	LogoURL string
	// Mintable is the factory denom's minting switch; nil when the node
	// predates v8.3.0 (its authority has no such field) or the denom has no
	// authority.
	Mintable *bool
	// Config is the factory denom's v8.3.0 settings; nil when unknown.
	Config *Config
	// Supply is the bank total supply in base units, "0" when the bank
	// holds none.
	Supply  string
	Halted  bool
	Markets []string
	// Metadata is the bank metadata as the node returns it; nil without.
	Metadata json.RawMessage
}

// Config is a factory denom's DenomConfig: the community pool address
// (empty for none) and the two ratios as decimal strings.
type Config struct {
	CommunityPool string
	TransferFee   string
	GasSurcharge  string
}

// Snapshot is one write of the set.
type Snapshot struct {
	// Denoms are upserted.
	Denoms []Denom
	// Full zeroes the supply, markets and halt of every stored denom absent
	// from Denoms: the bank holds none of it any more.
	Full bool
}

// Store persists the set.
type Store interface {
	// Save writes a snapshot in one transaction.
	Save(ctx context.Context, s Snapshot) error
}

// Deps of the set.
type Deps struct {
	Bank         Bank
	TokenFactory TokenFactory
	Tradebin     Tradebin
	Store        Store
	// Transfer traces IBC denoms; nil leaves them unresolved.
	Transfer Transfer
	// Lookup resolves the origin of traced IBC denoms; nil stops at the
	// trace.
	Lookup Lookup
	// Misses is told the chains whose registry cache an IBC denom missed;
	// nil drops them.
	Misses statesync.Publisher
	// ChainID is the explorer's own chain in the registry: a native or
	// Factory denom without a logo in its metadata takes its registry
	// asset's. Empty leaves them without.
	ChainID string
	// Saved, when set, is asked to rebuild the asset list after every
	// write.
	Saved statesync.Publisher
	// Logos decides which logo URLs are stored: one it does not serve is
	// stored as none, so the table never holds an untrusted URL. Nil stores
	// none.
	Logos logourl.Sanitizer
}

// Set is the denoms set.
type Set struct {
	deps     Deps
	interval time.Duration
	mu       sync.Mutex

	// noConfig is set when the node answered DenomConfig Unimplemented in the
	// current run; each run clears it.
	noConfig atomic.Bool

	// known are the stored denoms, for Canonical.
	knownMu sync.RWMutex
	known   map[string]bool
}

// New returns the set; interval zero is DefaultInterval.
func New(deps Deps, interval time.Duration) *Set {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Set{deps: deps, interval: interval}
}

var (
	_ statesync.Set           = (*Set)(nil)
	_ statesync.Canonicaliser = (*Set)(nil)
)

// Name is statesync.Denoms.
func (s *Set) Name() string { return statesync.Denoms }

// Interval is the safety-net period.
func (s *Set) Interval() time.Duration { return s.interval }

// Canonical turns the key of a denom seen in a block (SeenKey) into the
// denom when the set does not hold it yet, and into "" (no resync) when it
// does; other keys are returned as they are. Before the first full resync
// the set knows nothing yet and keeps the key: the syncer folds the queue
// again after the start resync.
func (s *Set) Canonical(key string) string {
	denom, seen := strings.CutPrefix(key, seenPrefix)
	if !seen {
		return key
	}
	s.knownMu.RLock()
	defer s.knownMu.RUnlock()
	if s.known == nil {
		return key
	}
	if s.known[denom] {
		return ""
	}
	return denom
}

// learn records stored denoms, replacing the whole set when full. A single
// resync before the first full one teaches nothing: the set would take every
// other denom for unknown.
func (s *Set) learn(full bool, denoms ...string) {
	s.knownMu.Lock()
	defer s.knownMu.Unlock()
	if full {
		s.known = map[string]bool{}
	}
	if s.known == nil {
		return
	}
	for _, d := range denoms {
		s.known[d] = true
	}
}

// FullResync reads every denom the bank knows (by supply or by metadata),
// with the factory admins, the markets and the halted denoms, and rewrites
// the table.
func (s *Set) FullResync(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noConfig.Store(false)

	supply := map[string]string{}
	var next []byte
	for {
		resp, err := s.deps.Bank.TotalSupply(ctx, &banktypes.QueryTotalSupplyRequest{
			Pagination: &query.PageRequest{Key: next, Limit: PageLimit},
		})
		if err != nil {
			return fmt.Errorf("bank TotalSupply: %w", err)
		}
		for _, c := range resp.Supply {
			supply[c.Denom] = c.Amount.String()
		}
		if resp.Pagination == nil || len(resp.Pagination.NextKey) == 0 {
			break
		}
		next = resp.Pagination.NextKey
	}

	metadata := map[string]*banktypes.Metadata{}
	next = nil
	for {
		resp, err := s.deps.Bank.DenomsMetadata(ctx, &banktypes.QueryDenomsMetadataRequest{
			Pagination: &query.PageRequest{Key: next, Limit: PageLimit},
		})
		if err != nil {
			return fmt.Errorf("bank DenomsMetadata: %w", err)
		}
		for i := range resp.Metadatas {
			metadata[resp.Metadatas[i].Base] = &resp.Metadatas[i]
		}
		if resp.Pagination == nil || len(resp.Pagination.NextKey) == 0 {
			break
		}
		next = resp.Pagination.NextKey
	}

	markets, err := s.markets(ctx)
	if err != nil {
		return err
	}
	halted, err := s.halted(ctx)
	if err != nil {
		return err
	}
	pools, err := s.pools(ctx)
	if err != nil {
		return err
	}

	origins, err := s.origins(ctx)
	if err != nil {
		return err
	}

	all := slices.Sorted(maps.Keys(supply))
	for d := range metadata {
		if _, ok := supply[d]; !ok {
			all = append(all, d)
		}
	}
	slices.Sort(all)
	snap := Snapshot{Full: true}
	symbols := map[string]string{}
	for _, d := range all {
		row, err := s.row(ctx, d, metadata[d], supply[d], markets, halted, pools, origins)
		if err != nil {
			return err
		}
		symbols[d] = row.Symbol
		snap.Denoms = append(snap.Denoms, row)
	}
	// LP rows last: their names need the symbols of both assets.
	for i := range snap.Denoms {
		nameLP(&snap.Denoms[i], symbols)
	}
	if err := s.deps.Store.Save(ctx, snap); err != nil {
		return err
	}
	statesync.Announce(s.deps.Saved, statesync.AssetList)
	s.learn(true, all...)
	origins.publish(s.deps.Misses)
	return nil
}

// ResyncOne rewrites the denom key.
func (s *Set) ResyncOne(ctx context.Context, key string) error {
	if key == statesync.All {
		return s.FullResync(ctx)
	}
	if denom, seen := strings.CutPrefix(key, seenPrefix); seen {
		key = denom
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noConfig.Store(false)

	md, err := s.metadata(ctx, key)
	if err != nil {
		return err
	}
	sup, err := s.deps.Bank.SupplyOf(ctx, &banktypes.QuerySupplyOfRequest{Denom: key})
	if err != nil {
		return fmt.Errorf("bank SupplyOf %s: %w", key, err)
	}
	markets, err := s.markets(ctx)
	if err != nil {
		return err
	}
	halted, err := s.halted(ctx)
	if err != nil {
		return err
	}
	pools, err := s.pools(ctx)
	if err != nil {
		return err
	}
	origins, err := s.origins(ctx)
	if err != nil {
		return err
	}
	row, err := s.row(ctx, key, md, sup.Amount.Amount.String(), markets, halted, pools, origins)
	if err != nil {
		return err
	}
	if row.LPBase != "" {
		// The assets are not resynced with it: resolve them for their
		// symbols only.
		symbols := map[string]string{}
		for _, side := range []string{row.LPBase, row.LPQuote} {
			sideMD, err := s.metadata(ctx, side)
			if err != nil {
				return err
			}
			r, err := s.row(ctx, side, sideMD, "", markets, halted, pools, origins)
			if err != nil {
				return err
			}
			symbols[side] = r.Symbol
		}
		nameLP(&row, symbols)
	}
	if err := s.deps.Store.Save(ctx, Snapshot{Denoms: []Denom{row}}); err != nil {
		return err
	}
	statesync.Announce(s.deps.Saved, statesync.AssetList)
	s.learn(false, key)
	origins.publish(s.deps.Misses)
	return nil
}

// metadata returns the bank metadata of denom; nil when the bank has none.
func (s *Set) metadata(ctx context.Context, denom string) (*banktypes.Metadata, error) {
	resp, err := s.deps.Bank.DenomMetadataByQueryString(ctx, &banktypes.QueryDenomMetadataByQueryStringRequest{Denom: denom})
	switch {
	case status.Code(err) == codes.NotFound:
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("bank DenomMetadata %s: %w", denom, err)
	}
	return &resp.Metadata, nil
}

// markets returns the tradebin market ids (base/quote) by denom, sorted.
func (s *Set) markets(ctx context.Context) (map[string][]string, error) {
	out := map[string][]string{}
	var next []byte
	for {
		resp, err := s.deps.Tradebin.AllMarkets(ctx, &tradebintypes.QueryAllMarketsRequest{
			Pagination: &query.PageRequest{Key: next, Limit: PageLimit},
		})
		if err != nil {
			return nil, fmt.Errorf("tradebin AllMarkets: %w", err)
		}
		for _, m := range resp.Market {
			id := tradebintypes.CreateMarketId(m.Base, m.Quote)
			out[m.Base] = append(out[m.Base], id)
			out[m.Quote] = append(out[m.Quote], id)
		}
		if resp.Pagination == nil || len(resp.Pagination.NextKey) == 0 {
			break
		}
		next = resp.Pagination.NextKey
	}
	for d := range out {
		slices.Sort(out[d])
		out[d] = slices.Compact(out[d])
	}
	return out, nil
}

// halted returns the denoms halted on the DEX. A node before chain v8.2.0
// has no halt and answers Unimplemented: nothing is halted.
func (s *Set) halted(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	var next []byte
	for {
		resp, err := s.deps.Tradebin.HaltedDenoms(ctx, &tradebintypes.QueryHaltedDenomsRequest{
			Pagination: &query.PageRequest{Key: next, Limit: PageLimit},
		})
		if status.Code(err) == codes.Unimplemented {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("tradebin HaltedDenoms: %w", err)
		}
		for _, d := range resp.Denoms {
			out[d] = true
		}
		if resp.Pagination == nil || len(resp.Pagination.NextKey) == 0 {
			return out, nil
		}
		next = resp.Pagination.NextKey
	}
}

// pools returns the two assets of every tradebin pool by its LP denom. A
// node without the AMM answers Unimplemented: no pools.
func (s *Set) pools(ctx context.Context) (map[string][2]string, error) {
	out := map[string][2]string{}
	var next []byte
	for {
		resp, err := s.deps.Tradebin.AllLiquidityPools(ctx, &tradebintypes.QueryAllLiquidityPoolsRequest{
			Pagination: &query.PageRequest{Key: next, Limit: PageLimit},
		})
		if status.Code(err) == codes.Unimplemented {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("tradebin AllLiquidityPools: %w", err)
		}
		for _, p := range resp.List {
			if p.LpDenom != "" && p.Base != "" && p.Quote != "" {
				out[p.LpDenom] = [2]string{p.Base, p.Quote}
			}
		}
		if resp.Pagination == nil || len(resp.Pagination.NextKey) == 0 {
			return out, nil
		}
		next = resp.Pagination.NextKey
	}
}

// lpPair returns the pool assets of an LP denom: the pool's, else, for a
// legacy ulp_<base>_<quote> denom only, its two parts. A ulp/<hash> denom
// missing from pools has none (the hash cannot be reversed).
func lpPair(denom string, pools map[string][2]string) (base, quote string, ok bool) {
	if p, found := pools[denom]; found {
		return p[0], p[1], true
	}
	rest, legacy := strings.CutPrefix(denom, "ulp_")
	if !legacy {
		return "", "", false
	}
	parts := strings.Split(rest, "_")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// nameLP names an LP row after its assets' symbols (BASE/QUOTE LP, BASE/QUOTE
// LP Shares); a row whose assets are unknown or lack a symbol keeps its
// names.
func nameLP(row *Denom, symbols map[string]string) {
	if row.LPBase == "" {
		return
	}
	base, quote := symbols[row.LPBase], symbols[row.LPQuote]
	if base == "" || quote == "" {
		return
	}
	row.Symbol = base + "/" + quote + " LP"
	row.Name = base + "/" + quote + " LP Shares"
}

// row maps one denom, querying the admin of a factory denom and the trace
// of an IBC denom.
func (s *Set) row(ctx context.Context, denom string, md *banktypes.Metadata, supply string,
	markets map[string][]string, halted map[string]bool, pools map[string][2]string, origins *origins) (Denom, error) {
	row := Denom{
		Denom:   denom,
		Kind:    Kind(denom),
		Supply:  supply,
		Halted:  halted[denom],
		Markets: markets[denom],
	}
	if row.Supply == "" {
		row.Supply = "0"
	}
	if row.Markets == nil {
		row.Markets = []string{}
	}
	// Whether a source gave the exponent: the chain registry (IBC), the bank
	// metadata's display unit, the native or the LP constants. Else it is
	// DefaultExponent.
	known := false
	if md != nil {
		known = applyMetadata(&row, md)
		row.LogoURL = s.logo(row.LogoURL)
		raw, err := json.Marshal(md)
		if err != nil {
			return Denom{}, fmt.Errorf("denom %s: metadata: %w", denom, err)
		}
		row.Metadata = raw
	}
	// The native denom without bank metadata, or with metadata that does
	// not list its display unit, takes the chain's constants; the
	// metadata's own symbol and name stay when it has them.
	if !known && denom == chain.BondDenom {
		if row.Symbol == "" {
			row.Symbol = chain.BondDenomSymbol
		}
		if row.Name == "" {
			row.Name = chain.BondDenomName
		}
		row.Exponent = chain.BondDenomExponent
		known = true
	}
	if row.Kind == KindFactory {
		if parts := strings.SplitN(denom, "/", 3); len(parts) == 3 {
			row.Creator = parts[1]
		}
		resp, err := s.deps.TokenFactory.DenomAuthority(ctx, &tokenfactorytypes.QueryDenomAuthorityRequest{Denom: denom})
		switch {
		case status.Code(err) == codes.NotFound:
		case err != nil:
			return Denom{}, fmt.Errorf("tokenfactory DenomAuthority %s: %w", denom, err)
		case resp.DenomAuthority != nil:
			row.Admin = resp.DenomAuthority.Admin
			if err := s.settings(ctx, &row, resp.DenomAuthority.Mintable); err != nil {
				return Denom{}, err
			}
		}
	}
	if (row.Kind == KindNative || row.Kind == KindFactory) && row.LogoURL == "" && origins != nil && s.deps.ChainID != "" {
		asset, err := origins.lookup.Asset(ctx, s.deps.ChainID, denom)
		if err != nil {
			return Denom{}, fmt.Errorf("denom %s: registry asset: %w", denom, err)
		}
		if asset != nil {
			row.LogoURL = s.logo(asset.LogoURL)
		}
	}
	if row.Kind == KindLP {
		row.LPBase, row.LPQuote, _ = lpPair(denom, pools)
		// The chain's metadata says 6; the BZE apps show pool shares with
		// 12 decimals (LP_ASSETS_DECIMALS), and so does the explorer.
		row.Exponent = LPExponent
		known = true
	}
	if row.Kind == KindIBC && s.deps.Transfer != nil {
		fromRegistry, err := s.ibc(ctx, &row, origins)
		if err != nil {
			return Denom{}, err
		}
		known = known || fromRegistry
	}
	if !known {
		row.Exponent = DefaultExponent
	}
	return row, nil
}

// settings reads the v8.3.0 settings of a factory denom. A node that answers
// DenomConfig Unimplemented predates them: it is probed once per run (the
// answer is remembered in noConfig) and the denom keeps NULLs, since its
// authority would otherwise decode as minting turned off.
func (s *Set) settings(ctx context.Context, row *Denom, mintable bool) error {
	if s.noConfig.Load() {
		return nil
	}
	resp, err := s.deps.TokenFactory.DenomConfig(ctx, &tokenfactorytypes.QueryDenomConfigRequest{Denom: row.Denom})
	switch {
	case status.Code(err) == codes.Unimplemented:
		s.noConfig.Store(true)
		return nil
	case err != nil:
		return fmt.Errorf("tokenfactory DenomConfig %s: %w", row.Denom, err)
	}
	row.Mintable = &mintable
	row.Config = &Config{
		CommunityPool: resp.Config.CommunityPool,
		TransferFee:   resp.Config.TransferFee.String(),
		GasSurcharge:  resp.Config.GasSurcharge.String(),
	}
	return nil
}

// origins is what one run resolves IBC denoms with: the channels' chains,
// and the registry keys the cache missed.
type origins struct {
	lookup Lookup
	chains map[string]string
	misses statesync.Dirty
}

// origins reads the channels' chains for one run; nil without a Lookup.
func (s *Set) origins(ctx context.Context) (*origins, error) {
	if s.deps.Lookup == nil {
		return nil, nil
	}
	chains, err := s.deps.Lookup.ChannelChains(ctx)
	if err != nil {
		return nil, err
	}
	return &origins{lookup: s.deps.Lookup, chains: chains}, nil
}

// miss asks the chain_registry set for key (a chain id or a
// RegistryNameKey).
func (o *origins) miss(key string) {
	o.misses.Mark(statesync.ChainRegistry, key)
}

func (o *origins) publish(p statesync.Publisher) {
	if o != nil && p != nil && !o.misses.Empty() {
		p.Publish(o.misses)
	}
}

// ibc fills an IBC denom's trace, origin and display fields from the
// registry asset; true when the asset gave the exponent.
func (s *Set) ibc(ctx context.Context, row *Denom, o *origins) (bool, error) {
	hash := strings.TrimPrefix(row.Denom, "ibc/")
	trace, err := s.trace(ctx, hash)
	switch {
	case err != nil:
		return false, fmt.Errorf("transfer trace %s: %w", row.Denom, err)
	case trace == nil:
		return false, nil
	}
	row.IBCPath, row.IBCBaseDenom = trace.Path, trace.Base
	if o == nil {
		return false, nil
	}
	hops := channels(trace.Path)
	if len(hops) == 0 {
		return false, nil
	}
	first := o.chains[hops[0]]
	if first == "" {
		return false, nil // the channel's chain is not known until the channels sync fills it
	}
	row.OriginChainID = first
	if len(hops) > 1 {
		row.ViaChainID = first
	}
	asset, err := s.originAsset(ctx, row, trace, first, o)
	if err != nil || asset == nil {
		return false, err
	}
	if asset.Symbol != "" {
		row.Symbol = asset.Symbol
	}
	if asset.Name != "" {
		row.Name = asset.Name
	}
	if logo := s.logo(asset.LogoURL); logo != "" {
		row.LogoURL = logo
	}
	if asset.Exponent == nil {
		return false, nil
	}
	row.Exponent = *asset.Exponent
	return true, nil
}

// originAsset returns the registry asset of a traced denom whose first hop
// is the chain first: the asset itself for one hop; for several, the first
// hop chain's asset for the rest of the path leads, through its traces, to
// the home chain, which then becomes the origin. nil when the cache has
// none (and the missing chain is asked for).
func (s *Set) originAsset(ctx context.Context, row *Denom, trace *denomTrace, first string, o *origins) (*RegistryAsset, error) {
	if len(channels(trace.Path)) == 1 {
		asset, err := o.lookup.Asset(ctx, first, trace.Base)
		if asset == nil && err == nil {
			o.miss(first)
		}
		return asset, err
	}
	_, rest, _ := strings.Cut(trace.Path, "/")
	_, rest, _ = strings.Cut(rest, "/")
	via, err := o.lookup.Asset(ctx, first, IBCDenom(rest+"/"+trace.Base))
	if err != nil {
		return nil, err
	}
	if via == nil {
		o.miss(first)
		return nil, nil
	}
	name, base, ok := chainregistry.Home(via.Traces)
	if !ok {
		return nil, nil
	}
	home, err := o.lookup.ChainID(ctx, name)
	if err != nil {
		return nil, err
	}
	if home == "" {
		o.miss(statesync.RegistryNameKey(name))
		return nil, nil
	}
	asset, err := o.lookup.Asset(ctx, home, base)
	if err != nil {
		return nil, err
	}
	if asset == nil {
		o.miss(home)
		return nil, nil
	}
	row.OriginChainID, row.IBCBaseDenom = home, base
	return asset, nil
}

// trace asks the node for the trace of an IBC denom's hash: Query/Denom,
// and, on a node that does not have it yet (Unimplemented, before its network
// upgrades to chain v8.3.0), the old Query/DenomTrace. nil when the node does
// not know the hash.
func (s *Set) trace(ctx context.Context, hash string) (*denomTrace, error) {
	resp, err := s.deps.Transfer.Denom(ctx, &ibctransfertypes.QueryDenomRequest{Hash: hash})
	switch status.Code(err) {
	case codes.OK:
		if resp.Denom == nil {
			return nil, nil
		}
		hops := make([]string, 0, 2*len(resp.Denom.Trace))
		for _, h := range resp.Denom.Trace {
			hops = append(hops, h.PortId, h.ChannelId)
		}
		return &denomTrace{Path: strings.Join(hops, "/"), Base: resp.Denom.Base}, nil
	case codes.NotFound:
		return nil, nil
	case codes.Unimplemented:
	default:
		return nil, err
	}
	old, err := s.deps.Transfer.DenomTrace(ctx, &legacytransfer.QueryDenomTraceRequest{Hash: hash})
	switch {
	case status.Code(err) == codes.NotFound:
		return nil, nil
	case err != nil:
		return nil, err
	case old.DenomTrace == nil:
		return nil, nil
	}
	return &denomTrace{Path: old.DenomTrace.Path, Base: old.DenomTrace.BaseDenom}, nil
}

// channels returns the channel ids of an IBC path (port/channel pairs:
// transfer/channel-0/transfer/channel-169), the first hop first; nil for a
// path that is not pairs.
func channels(path string) []string {
	parts := strings.Split(path, "/")
	if path == "" || len(parts)%2 != 0 {
		return nil
	}
	out := make([]string, 0, len(parts)/2)
	for i := 1; i < len(parts); i += 2 {
		out = append(out, parts[i])
	}
	return out
}

// IBCDenom is the voucher denom of a full IBC path with its base denom
// (transfer/channel-3/uusdc): ibc/ and the upper-case hex SHA-256 of it.
func IBCDenom(fullPath string) string {
	sum := sha256.Sum256([]byte(fullPath))
	return "ibc/" + strings.ToUpper(hex.EncodeToString(sum[:]))
}

// logo is raw when Logos serves it, else empty (no logo).
func (s *Set) logo(raw string) string {
	if raw == "" || s.deps.Logos == nil {
		return ""
	}
	if u := s.deps.Logos.Clean(raw); u != nil {
		return *u
	}
	return ""
}

// applyMetadata fills the display fields from bank metadata: the exponent is
// the display unit's; false when the display unit is not listed, as in the
// placeholder ibc-go writes for a voucher (its display is the full path).
func applyMetadata(row *Denom, md *banktypes.Metadata) bool {
	row.Symbol = md.Symbol
	row.Name = md.Name
	row.Description = md.Description
	row.LogoURL = md.URI
	for _, u := range md.DenomUnits {
		if u != nil && u.Denom == md.Display {
			row.Exponent = int(u.Exponent)
			return true
		}
	}
	return false
}
