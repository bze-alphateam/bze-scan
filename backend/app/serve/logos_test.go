package serve_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/app/serve"
	"github.com/bze-alphateam/bze-scan/backend/config"
)

const keybaseLogo = "https://s3.amazonaws.com/keybase_processed_uploads/0b/c2/chaintools_360_360.jpg"

func TestTheLogoSanitizerDefaultsToGitHubOnly(t *testing.T) {
	logos, err := serve.NewLogoSanitizer(&config.Config{})
	require.NoError(t, err)
	gh := "https://raw.githubusercontent.com/cosmos/chain-registry/master/noble/images/stake.png"
	assert.Equal(t, &gh, logos.Clean(gh))
	assert.Nil(t, logos.Clean(keybaseLogo), "Keybase is not in the default")
}

func TestTheLogoSanitizerTakesTheConfiguredHosts(t *testing.T) {
	logos, err := serve.NewLogoSanitizer(&config.Config{LogoAllowedHosts: []string{
		"raw.githubusercontent.com", "s3.amazonaws.com/keybase_processed_uploads/",
	}})
	require.NoError(t, err)
	kb := keybaseLogo
	assert.Equal(t, &kb, logos.Clean(kb))
	assert.Nil(t, logos.Clean("https://s3.amazonaws.com/other-bucket/x.jpg"))

	_, err = serve.NewLogoSanitizer(&config.Config{LogoAllowedHosts: []string{"https://evil.example"}})
	require.Error(t, err)
}
