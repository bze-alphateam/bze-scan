package dto_test

import (
	"slices"
	"sync"
	"testing"

	"cosmossdk.io/math"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/dto"
	"github.com/bze-alphateam/bze-scan/backend/app/repository"
	"github.com/bze-alphateam/bze-scan/backend/internal/emergency"
	"github.com/bze-alphateam/bze-scan/backend/internal/ratelimits"
)

// keepLogos is a logourl.Sanitizer that serves every logo.
type keepLogos struct{}

func (keepLogos) Clean(raw string) *string { return &raw }

// recordingLogos serves every logo but the rejected ones and records each
// URL it is asked about.
type recordingLogos struct {
	mu     sync.Mutex
	asked  []string
	reject map[string]bool
}

func (r *recordingLogos) Clean(raw string) *string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, raw)
	if r.reject[raw] {
		return nil
	}
	return &raw
}

func (r *recordingLogos) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}

const (
	tokenLogo  = "https://x/token.png"
	originLogo = "https://x/origin.png"
	viaLogo    = "https://x/via.png"
	chainLogo  = "https://x/chain.png"
	valLogo    = "https://x/validator.jpg"
)

func sp(s string) *string { return &s }

func tokenRow() repository.TokenSummary {
	return repository.TokenSummary{Denom: "ibc/AB", Kind: "ibc", LogoURL: sp(tokenLogo),
		OriginChainID: sp("noble-1"), OriginChainLogo: sp(originLogo),
		ViaChainID: sp("osmosis-1"), ViaChainLogo: sp(viaLogo)}
}

func chainRow() repository.Chain {
	return repository.Chain{ChainID: sp("noble-1"), PrettyName: sp("Noble"), LogoURL: sp(chainLogo)}
}

func TestTheTokenLogosGoThroughTheSanitizer(t *testing.T) {
	logos := &recordingLogos{}
	sum := dto.NewTokenSummary(tokenRow(), logos)
	assert.Equal(t, sp(tokenLogo), sum.LogoURL)
	require.NotNil(t, sum.OriginChain)
	assert.Equal(t, sp(originLogo), sum.OriginChain.LogoURL)
	require.NotNil(t, sum.ViaChain)
	assert.Equal(t, sp(viaLogo), sum.ViaChain.LogoURL)
	assert.ElementsMatch(t, []string{tokenLogo, originLogo, viaLogo}, logos.seen())

	reject := &recordingLogos{reject: map[string]bool{tokenLogo: true, originLogo: true, viaLogo: true}}
	sum = dto.NewTokenSummary(tokenRow(), reject)
	assert.Nil(t, sum.LogoURL)
	assert.Nil(t, sum.OriginChain.LogoURL)
	assert.Nil(t, sum.ViaChain.LogoURL)

	tok := dto.NewToken(&repository.Token{TokenSummary: tokenRow()}, nil, nil, repository.TransferVolume{Amount: "0"}, reject)
	assert.Nil(t, tok.LogoURL, "the token page too")
	assert.Nil(t, tok.OriginChain.LogoURL)
}

func TestTheChainLogosOfTheIBCMappingsGoThroughTheSanitizer(t *testing.T) {
	logos := &recordingLogos{reject: map[string]bool{chainLogo: true}}
	ch := dto.NewIBCChannel(repository.IBCChannel{ChannelID: "channel-3", PortID: "transfer", Counterparty: chainRow()}, logos)
	assert.Nil(t, ch.Counterparty.LogoURL)
	assert.Equal(t, sp("Noble"), ch.Counterparty.PrettyName, "the rest of the chain stays")
	tr := dto.NewIBCTransfer(repository.IBCTransfer{ChannelID: "channel-3", Counterparty: chainRow()}, logos)
	assert.Nil(t, tr.Counterparty.LogoURL)
	tx := dto.NewTx(&repository.Tx{TxSummary: repository.TxSummary{Hash: "AB"}}, nil, nil,
		[]repository.IBCTransfer{{ChannelID: "channel-3", Counterparty: chainRow()}}, logos)
	require.Len(t, tx.IBCTransfers, 1)
	assert.Nil(t, tx.IBCTransfers[0].Counterparty.LogoURL)
	assert.Equal(t, []string{chainLogo, chainLogo, chainLogo}, logos.seen())

	kept := dto.NewIBCChannel(repository.IBCChannel{ChannelID: "channel-3", PortID: "transfer", Counterparty: chainRow()}, keepLogos{})
	assert.Equal(t, sp(chainLogo), kept.Counterparty.LogoURL)
}

func TestTheValidatorLogoGoesThroughTheSanitizer(t *testing.T) {
	row := repository.ValidatorSummary{OperatorAddress: "bzevaloper1x", LogoURL: sp(valLogo)}
	assert.Equal(t, sp(valLogo), dto.NewValidator(row, keepLogos{}).LogoURL)
	reject := &recordingLogos{reject: map[string]bool{valLogo: true}}
	assert.Nil(t, dto.NewValidator(row, reject).LogoURL)
	assert.Nil(t, dto.NewValidatorDetail(&repository.ValidatorDetail{ValidatorSummary: row}, nil, nil, nil, reject).LogoURL)
	fame := dto.NewHallOfFame(&repository.HallOfFame{Members: []repository.ValidatorSummary{row}}, reject)
	require.Len(t, fame.Items, 1)
	assert.Nil(t, fame.Items[0].LogoURL)
	assert.Equal(t, []string{valLogo, valLogo, valLogo}, reject.seen())
}

func TestTheRateLimitAndEmergencyDenomLogosGoThroughTheSanitizer(t *testing.T) {
	reject := &recordingLogos{reject: map[string]bool{tokenLogo: true, chainLogo: true}}
	dir := ratelimits.Direction{MaxPercent: math.NewInt(1), Threshold: math.NewInt(1), NetFlow: math.NewInt(0),
		Used: math.NewInt(0), Remaining: math.NewInt(1)}
	l := dto.NewRateLimit(ratelimits.Limit{Denom: "ibc/AB", ChannelID: "channel-3", ChannelValue: math.NewInt(1),
		Inflow: math.NewInt(0), Outflow: math.NewInt(0), Send: dir, Recv: dir},
		repository.DenomBrief{Denom: "ibc/AB", LogoURL: sp(tokenLogo)}, chainRow(), reject)
	assert.Nil(t, l.LogoURL)
	assert.Nil(t, l.Counterparty.LogoURL)

	em := dto.NewEmergency(&emergency.State{BlockedDenoms: []string{"ibc/AB"}, HaltedDenoms: []string{"ibc/AB"}},
		map[string]repository.EmergencyDenom{"ibc/AB": {LogoURL: sp(tokenLogo)}}, nil, nil, reject)
	require.Len(t, em.BlockedDenoms, 1)
	assert.Nil(t, em.BlockedDenoms[0].LogoURL)
	require.Len(t, em.HaltedDenoms, 1)
	assert.Nil(t, em.HaltedDenoms[0].LogoURL)
	assert.Contains(t, reject.seen(), tokenLogo)
	assert.Contains(t, reject.seen(), chainLogo)
}

func TestWithoutASanitizerNoLogoIsServed(t *testing.T) {
	sum := dto.NewTokenSummary(tokenRow(), nil)
	assert.Nil(t, sum.LogoURL)
	assert.Nil(t, sum.OriginChain.LogoURL)
	assert.Nil(t, sum.ViaChain.LogoURL)
	assert.Nil(t, dto.NewValidator(repository.ValidatorSummary{LogoURL: sp(valLogo)}, nil).LogoURL)
	assert.Nil(t, dto.NewIBCChannel(repository.IBCChannel{Counterparty: chainRow()}, nil).Counterparty.LogoURL)
}

func TestAnEmptyLogoIsNullWithoutAsking(t *testing.T) {
	logos := &recordingLogos{}
	assert.Nil(t, dto.NewTokenSummary(repository.TokenSummary{Denom: "ubze", Kind: "native", LogoURL: sp("")}, logos).LogoURL)
	assert.Nil(t, dto.NewTokenSummary(repository.TokenSummary{Denom: "ubze", Kind: "native"}, logos).LogoURL)
	assert.Empty(t, logos.seen())
}
