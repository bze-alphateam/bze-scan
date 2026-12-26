package denoms_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/bze-alphateam/bze-scan/backend/internal/statesync/denoms"
)

const (
	hostileLogo = "https://evil.io/track.png"
	githubLogo  = "https://raw.githubusercontent.com/bze-alphateam/logos/main/vdl.png"
)

// fakeLogos is a logourl.Sanitizer that serves every logo but the rejected
// ones and records each URL it is asked about.
type fakeLogos struct {
	mu     sync.Mutex
	asked  []string
	reject map[string]bool
}

func (f *fakeLogos) Clean(raw string) *string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, raw)
	if f.reject[raw] {
		return nil
	}
	return &raw
}

func (f *fakeLogos) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

// withURIs is the recorded bank with the metadata uri of some denoms set
// by their creator (a metadata entry added for a denom without one).
type withURIs struct {
	*fakeNode
	uris map[string]string
}

func (w withURIs) DenomsMetadata(ctx context.Context, in *banktypes.QueryDenomsMetadataRequest, opts ...grpc.CallOption) (*banktypes.QueryDenomsMetadataResponse, error) {
	resp, err := w.fakeNode.DenomsMetadata(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	for denom, uri := range w.uris {
		i := slices.IndexFunc(resp.Metadatas, func(m banktypes.Metadata) bool { return m.Base == denom })
		if i < 0 {
			resp.Metadatas = append(resp.Metadatas, banktypes.Metadata{Base: denom, Display: denom,
				DenomUnits: []*banktypes.DenomUnit{{Denom: denom}}})
			i = len(resp.Metadatas) - 1
		}
		resp.Metadatas[i].URI = uri
	}
	return resp, nil
}

func TestAMetadataLogoTheSanitizerRejectsIsNeverStored(t *testing.T) {
	logos := &fakeLogos{reject: map[string]bool{hostileLogo: true}}
	n, st := newFakeNode(t), &fakeStore{}
	bank := withURIs{n, map[string]string{corey: hostileLogo, vdl: githubLogo}}
	set := denoms.New(denoms.Deps{Bank: bank, TokenFactory: n, Tradebin: n, Store: st, Logos: logos}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	rows := byDenom(st.last(t))
	assert.Empty(t, rows[corey].LogoURL, "a creator-set uri on another host is stored as no logo")
	assert.Equal(t, githubLogo, rows[vdl].LogoURL, "an allowed uri is stored unchanged")
	assert.Contains(t, logos.seen(), hostileLogo)
	assert.Contains(t, logos.seen(), githubLogo)
	assert.NotContains(t, logos.seen(), "", "nothing to ask without a logo")
}

func TestARejectedMetadataLogoFallsBackToTheRegistryLogo(t *testing.T) {
	registryLogo := "https://raw.githubusercontent.com/cosmos/chain-registry/master/beezee/images/corey.png"
	l := &fakeLookup{assets: map[string]*denoms.RegistryAsset{"beezee-1|" + corey: {LogoURL: registryLogo}}}
	n, st := newFakeNode(t), &fakeStore{}
	bank := withURIs{n, map[string]string{corey: hostileLogo}}
	set := denoms.New(denoms.Deps{Bank: bank, TokenFactory: n, Tradebin: n, Store: st, Transfer: n, Lookup: l,
		ChainID: "beezee-1", Logos: &fakeLogos{reject: map[string]bool{hostileLogo: true}}}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	assert.Equal(t, registryLogo, byDenom(st.last(t))[corey].LogoURL)
}

func TestARejectedRegistryLogoIsNeverStored(t *testing.T) {
	l := &fakeLookup{
		channels: map[string]string{"channel-3": "noble-1"},
		assets: map[string]*denoms.RegistryAsset{
			"noble-1|uusdc": {Symbol: "USDC", Exponent: six(), LogoURL: hostileLogo},
			"beezee-1|ubze": {LogoURL: hostileLogo},
		},
	}
	n, st := newFakeNode(t), &fakeStore{}
	logos := &fakeLogos{reject: map[string]bool{hostileLogo: true}}
	set := denoms.New(denoms.Deps{Bank: n, TokenFactory: n, Tradebin: n, Store: st, Transfer: n, Lookup: l,
		ChainID: "beezee-1", Logos: logos}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	rows := byDenom(st.last(t))
	assert.Equal(t, "USDC", rows[usdc].Symbol, "the rest of the registry asset is taken")
	assert.Empty(t, rows[usdc].LogoURL, "an IBC denom's registry logo")
	assert.Empty(t, rows["ubze"].LogoURL, "the explorer's own chain's registry logo")
	assert.Contains(t, logos.seen(), hostileLogo)
}

func TestWithoutASanitizerNoLogoIsStored(t *testing.T) {
	l := &fakeLookup{assets: map[string]*denoms.RegistryAsset{"beezee-1|" + vdl: {LogoURL: githubLogo}}}
	n, st := newFakeNode(t), &fakeStore{}
	bank := withURIs{n, map[string]string{corey: githubLogo}}
	set := denoms.New(denoms.Deps{Bank: bank, TokenFactory: n, Tradebin: n, Store: st, Transfer: n, Lookup: l,
		ChainID: "beezee-1"}, 0)
	require.NoError(t, set.FullResync(context.Background()))
	for _, d := range st.last(t).Denoms {
		assert.Empty(t, d.LogoURL, d.Denom)
	}
}
