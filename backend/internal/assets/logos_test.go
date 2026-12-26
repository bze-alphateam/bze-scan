package assets_test

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/internal/assets"
)

// fakeLogos is a logourl.Sanitizer that serves every logo but the rejected
// ones and records each URL it is asked about.
type fakeLogos struct {
	mu        sync.Mutex
	asked     []string
	reject    map[string]bool
	rejectAll bool
}

func (f *fakeLogos) Clean(raw string) *string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, raw)
	if f.rejectAll || f.reject[raw] {
		return nil
	}
	return &raw
}

func (f *fakeLogos) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

// builtWith builds tables once with logos and returns the assets by denom.
func builtWith(t *testing.T, logos *fakeLogos) map[string]assets.Asset {
	t.Helper()
	deps := assets.Deps{Source: &fakeSource{t: tables()}, Curation: curation, ChainID: "beezee-1"}
	if logos != nil {
		deps.Logos = logos
	}
	l := assets.New(assets.Config{}, deps)
	require.NoError(t, l.Rebuild(context.Background()))
	var list struct {
		Assets []assets.Asset `json:"assets"`
	}
	require.NoError(t, json.Unmarshal(l.Current().Body, &list))
	out := map[string]assets.Asset{}
	for _, a := range list.Assets {
		out[a.Denom] = a
	}
	return out
}

func TestEveryRegistryAndMetadataLogoGoesThroughTheSanitizer(t *testing.T) {
	logos := &fakeLogos{}
	byDenom := builtWith(t, logos)
	seen := logos.seen()
	for _, u := range []string{
		"https://r/vdl.png",       // BZE's own registry entry
		"https://x/meta.png",      // bank metadata uri
		"https://r/usdc.svg",      // the home chain's registry asset
		"https://r/atone-old.png", // a stored PNG-first fallback
		"https://r/noble.svg",     // a counterparty chain's logo
		"https://r/osmo-old.png",  // a route's chain logo (stored fallback)
	} {
		assert.Contains(t, seen, u)
	}
	assert.NotContains(t, seen, assets.BZECircleLogo, "the native coin's own logo is ours")
	assert.NotContains(t, seen, "", "nothing to ask without a logo")
	assert.Equal(t, str(assets.BZECircleLogo), byDenom["ubze"].Logo)
}

func TestARejectedLogoIsServedAsNull(t *testing.T) {
	byDenom := builtWith(t, &fakeLogos{reject: map[string]bool{
		"https://x/meta.png": true, "https://r/usdc.svg": true, "https://r/noble.svg": true, "https://r/osmo-old.png": true,
	}})
	assert.Nil(t, byDenom[withMeta].Logo, "a creator-set metadata uri")
	assert.Nil(t, byDenom[usdc].Logo, "a registry asset logo")
	require.NotNil(t, byDenom[usdc].IBC)
	assert.Nil(t, byDenom[usdc].IBC.Counterparty.Logo, "a counterparty chain logo")
	for _, r := range byDenom["ubze"].Routes {
		if r.ChainID == "osmosis-1" {
			assert.Nil(t, r.Logo, "a route chain logo")
		}
	}
	assert.Equal(t, str("https://r/vdl.png"), byDenom[vdl].Logo, "the others stay")
	assert.Equal(t, str(assets.BZECircleLogo), byDenom["ubze"].Logo)
}

func TestWithoutASanitizerNoThirdPartyLogoIsServed(t *testing.T) {
	for name, logos := range map[string]*fakeLogos{"rejecting all": {rejectAll: true}, "none": nil} {
		t.Run(name, func(t *testing.T) {
			byDenom := builtWith(t, logos)
			for denom, a := range byDenom {
				if denom == "ubze" {
					assert.Equal(t, str(assets.BZECircleLogo), a.Logo, "untouched")
				} else {
					assert.Nil(t, a.Logo, denom)
				}
				if a.IBC != nil {
					assert.Nil(t, a.IBC.Counterparty.Logo, denom)
				}
				for _, r := range a.Routes {
					assert.Nil(t, r.Logo, denom+" route "+r.ChainID)
				}
			}
		})
	}
}
