//go:build e2e

package e2e_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/dto"
	"github.com/bze-alphateam/bze-scan/backend/internal/statesync"
	"github.com/bze-alphateam/bze-scan/backend/internal/testutil/fakenode"
)

// The logo URLs served are https on an allowlisted host (by default
// raw.githubusercontent.com only), else null.
const (
	hostileLogo = "https://evil.example/track.png"
	githubLogo  = "https://raw.githubusercontent.com/bze-alphateam/logos/main/corey.png"
)

// withMetadataURI is the recorded DenomsMetadata answer with denom's uri
// set as its creator would.
func withMetadataURI(t *testing.T, denom, uri string) []byte {
	t.Helper()
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(fakenode.ReadGRPCFixture(t, "bank", "DenomsMetadata", ""), &body))
	var items []map[string]any
	require.NoError(t, json.Unmarshal(body["metadatas"], &items))
	found := false
	for _, it := range items {
		if it["base"] == denom {
			it["uri"], found = uri, true
		}
	}
	require.True(t, found, denom)
	raw, err := json.Marshal(items)
	require.NoError(t, err)
	body["metadatas"] = raw
	out, err := json.Marshal(body)
	require.NoError(t, err)
	return out
}

// assetList waits for the API's first asset list build and returns it.
func assetList(t *testing.T, api string) assetListBody {
	t.Helper()
	var r response
	waitFor(t, 10*time.Second, func() bool {
		r = fetch(t, api+"/registry/assets")
		return r.status == http.StatusOK
	}, "the first build")
	return into[assetListBody](t, r)
}

func tokensByDenom(t *testing.T, api string) map[string]dto.TokenSummary {
	t.Helper()
	out := map[string]dto.TokenSummary{}
	for _, tok := range tokenPages(t, strings.TrimSuffix(api, "/api/v1"), "") {
		out[tok.Denom] = tok
	}
	return out
}

// A token creator's bank-metadata uri (COREY has no registry entry, so it
// is its only logo) is served by /registry/assets and /tokens alike: kept
// on GitHub, null on any other host, and never stored when rejected.
func TestACreatorSetLogoIsServedOnlyOnAnAllowedHost(t *testing.T) {
	for name, tc := range map[string]struct {
		uri  string
		want *string
	}{
		"another host": {uri: hostileLogo},
		"github":       {uri: githubLogo, want: ptrTo(githubLogo)},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSyncEnv(t)
			e.grpc.SetResponse("bank", "DenomsMetadata", "", withMetadataURI(t, coreyDenom, tc.uri))
			code, out := e.syncState(t)
			require.Equal(t, 0, code, out)
			stored := `SELECT coalesce(logo_url, '-') FROM explorer.denoms WHERE denom = $1`
			if tc.want == nil {
				assert.Equal(t, []string{"-"}, queryStrings(t, e.db, stored, coreyDenom), "never stored")
			} else {
				assert.Equal(t, []string{*tc.want}, queryStrings(t, e.db, stored, coreyDenom))
			}

			api := e.serveAPI(t)
			corey, ok := assetsByDenom(assetList(t, api))[coreyDenom]
			require.True(t, ok)
			assert.Equal(t, tc.want, corey.Logo, "/registry/assets")
			tok, ok := tokensByDenom(t, api)[coreyDenom]
			require.True(t, ok)
			assert.Equal(t, tc.want, tok.LogoURL, "/tokens agrees")
		})
	}
}

func ptrTo(s string) *string { return &s }

// Rows written before the allowlist, or by an edited registry entry or a
// Keybase user, are filtered when read: a hostile URL in the tables is
// served as null on every route.
func TestHostileStoredLogosAreServedAsNull(t *testing.T) {
	e := newSyncEnv(t)
	code, out := e.syncState(t)
	require.Equal(t, 0, code, out)
	// The channels' second run confirms channel-3 now Noble is cached.
	code, out = e.syncState(t, "--job", statesync.Channels)
	require.Equal(t, 0, code, out)

	for _, q := range []string{
		`UPDATE explorer.denoms SET logo_url = $1 WHERE denom = '` + vdlDenom + `'`,
		`UPDATE explorer.registry_assets SET logos = NULL, logo_url = $1 WHERE chain_id = 'beezee-1' AND base = '` + vdlDenom + `'`,
		`UPDATE explorer.chains SET logos = NULL, logo_url = $1 WHERE chain_id = 'noble-1'`,
		`UPDATE explorer.validators SET logo_url = $1 WHERE operator_address = '` + chainTools + `'`,
	} {
		res, err := e.db.Exec(q, hostileLogo)
		require.NoError(t, err, q)
		n, err := res.RowsAffected()
		require.NoError(t, err)
		require.Equal(t, int64(1), n, q)
	}
	kept := queryStrings(t, e.db, `SELECT operator_address FROM explorer.validators WHERE operator_address <> $1
		ORDER BY operator_address LIMIT 1`, chainTools)
	require.Len(t, kept, 1)
	_, err := e.db.Exec(`UPDATE explorer.validators SET logo_url = $1 WHERE operator_address = $2`, githubLogo, kept[0])
	require.NoError(t, err)

	api := e.serveAPI(t)
	base := strings.TrimSuffix(api, "/api/v1")

	// /registry/assets: the asset's registry logo, the counterparty and
	// route chain logos.
	list := assetsByDenom(assetList(t, api))
	assert.Nil(t, list[vdlDenom].Logo, "a registry asset logo on another host")
	nobleSeen := 0
	for denom, a := range list {
		for _, r := range a.Routes {
			if r.ChainID == "noble-1" {
				nobleSeen++
				assert.Nil(t, r.Logo, denom+" route to Noble")
			}
		}
		if a.IBC != nil && a.IBC.Counterparty.ChainID == "noble-1" {
			nobleSeen++
			assert.Nil(t, a.IBC.Counterparty.Logo, denom+" counterparty Noble")
		}
	}
	assert.Positive(t, nobleSeen, "Noble's chain logo is served somewhere")

	// /tokens: the stored row and the origin chain logo.
	tokens := tokensByDenom(t, api)
	assert.Nil(t, tokens[vdlDenom].LogoURL, "a row stored before the allowlist")
	nobleSeen = 0
	for denom, tok := range tokens {
		if tok.OriginChain != nil && tok.OriginChain.ChainID == "noble-1" {
			nobleSeen++
			assert.Nil(t, tok.OriginChain.LogoURL, denom)
		}
	}
	assert.Positive(t, nobleSeen, "a token from Noble")

	// An IBC endpoint with a chain logo.
	r := fetch(t, api+"/ibc/channels")
	require.Equal(t, http.StatusOK, r.status, string(r.body))
	nobleSeen = 0
	for _, ch := range into[dto.List[dto.IBCChannel]](t, r).Items {
		if ch.Counterparty.ChainID != nil && *ch.Counterparty.ChainID == "noble-1" {
			nobleSeen++
			assert.Nil(t, ch.Counterparty.LogoURL, ch.ChannelID)
		}
	}
	assert.Positive(t, nobleSeen, "a channel to Noble")

	// /validators: a hostile logo is null, a GitHub one is served.
	for _, v := range getValidators(t, base, "?limit=100").Items {
		switch v.OperatorAddress {
		case chainTools:
			assert.Nil(t, v.LogoURL)
		case kept[0]:
			assert.Equal(t, ptrTo(githubLogo), v.LogoURL)
		}
	}
}
