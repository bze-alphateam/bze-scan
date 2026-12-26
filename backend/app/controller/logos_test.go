package controller_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/dto"
	"github.com/bze-alphateam/bze-scan/backend/app/repository"
	"github.com/bze-alphateam/bze-scan/backend/internal/logourl"
)

// keepLogos is a logourl.Sanitizer that serves every logo.
type keepLogos struct{}

func (keepLogos) Clean(raw string) *string { return &raw }

// noLogos is a logourl.Sanitizer that serves none.
type noLogos struct{}

func (noLogos) Clean(string) *string { return nil }

// A validator's logo is Scan's own Keybase lookup: served as stored,
// whatever the sanitiser.
func TestTheValidatorRoutesServeTheLogoAsStored(t *testing.T) {
	for _, logos := range []logourl.Sanitizer{noLogos{}, nil} {
		rec := get(t, newAPIWith(validatorPage(), logos), "/validators/"+valoper)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, strp("https://x/chaintools.jpg"), decode[dto.ValidatorDetail](t, rec).LogoURL)
	}
}

func TestTheIBCRoutesServeOnlyTheChainLogosTheSanitizerKeeps(t *testing.T) {
	f := &fakeReader{channels: []repository.IBCChannel{{ChannelID: "channel-3", PortID: "transfer", Counterparty: noble()}}}
	rec := get(t, newAPIWith(f, noLogos{}), "/ibc/channels")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	items := decode[dto.List[dto.IBCChannel]](t, rec).Items
	require.Len(t, items, 1)
	assert.Nil(t, items[0].Counterparty.LogoURL)
	assert.Equal(t, str("Noble"), items[0].Counterparty.PrettyName)

	repo := &fakeAccounts{ibc: []repository.IBCTransfer{pendingTransfer()}}
	rec = get(t, newIBCAPIWith(repo, noLogos{}), "/accounts/"+account+"/ibc")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	transfers := decode[dto.List[dto.IBCTransfer]](t, rec).Items
	require.Len(t, transfers, 1)
	assert.Nil(t, transfers[0].Counterparty.LogoURL)
}

func TestTheTokenListServesOnlyTheLogosTheSanitizerKeeps(t *testing.T) {
	f := &fakeTokens{tokens: []repository.TokenSummary{
		{Denom: "ibc/AB", Kind: "ibc", LogoURL: strp("https://x/usdc.png"), OriginChainID: strp("noble-1"),
			OriginChainLogo: strp("https://x/noble.png"), ViaChainID: strp("osmosis-1"), ViaChainLogo: strp("https://x/osmo.png")},
	}}
	rec := get(t, tokenServerWith(f, noLogos{}), "/api/v1/tokens?kind=ibc")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	items := decode[dto.List[dto.TokenSummary]](t, rec).Items
	require.Len(t, items, 1)
	assert.Nil(t, items[0].LogoURL)
	require.NotNil(t, items[0].OriginChain)
	assert.Nil(t, items[0].OriginChain.LogoURL)
	require.NotNil(t, items[0].ViaChain)
	assert.Nil(t, items[0].ViaChain.LogoURL)
}
