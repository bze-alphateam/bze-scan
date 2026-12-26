package logourl_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/internal/logourl"
)

// bucketEntry allows one bucket of a shared host, not the host.
const bucketEntry = "s3.amazonaws.com/bze-logos/"

const githubLogo = "https://raw.githubusercontent.com/cosmos/chain-registry/master/noble/images/stake.png"

func allowlist(t *testing.T, entries ...string) *logourl.Allowlist {
	t.Helper()
	a, err := logourl.New(entries)
	require.NoError(t, err)
	return a
}

func TestTheDefaultAllowsOnlyGitHubRawFiles(t *testing.T) {
	list, err := logourl.ParseList("")
	require.NoError(t, err)
	assert.Equal(t, []string{"raw.githubusercontent.com"}, list)
	list, err = logourl.ParseList("  ")
	require.NoError(t, err)
	assert.Equal(t, []string{"raw.githubusercontent.com"}, list, "blank is the default, never allow-all")

	for _, a := range []*logourl.Allowlist{allowlist(t), allowlist(t, list...)} {
		got := a.Clean(githubLogo)
		require.NotNil(t, got)
		assert.Equal(t, githubLogo, *got, "kept unchanged")
		assert.Nil(t, a.Clean("https://s3.amazonaws.com/bze-logos/0b/x_360_360.jpg"),
			"a shared host is not in the default")
	}
}

func TestRejectsWhatIsNotHTTPSOnAnAllowedHost(t *testing.T) {
	a := allowlist(t)
	for _, raw := range []string{
		"",
		"http://raw.githubusercontent.com/x.png",
		"ftp://raw.githubusercontent.com/x.png",
		"//raw.githubusercontent.com/x.png",
		"/images/x.png",
		"raw.githubusercontent.com/x.png",
		"https:raw.githubusercontent.com/x.png",
		"https://evil.io/x.png",
		"https://raw.githubusercontent.com.evil.io/x.png",
		"https://evil.raw.githubusercontent.com/x.png",
		"https://githubusercontent.com/x.png",
		"https://raw.githubusercontent.com@evil.io/x.png",
		"https://user@raw.githubusercontent.com/x.png",
		"https://user:pw@raw.githubusercontent.com/x.png",
		"https://evil.io/raw.githubusercontent.com/x.png",
		"https://raw.githubusercontent.com:8443/x.png",
		"https://raw.githubusercontent.com:443/x.png",
		"https://raw.githubusercontent.com:/x.png",
		"https://raw.githubusercontent.com./x.png",
		"https://raw%2Egithubusercontent.com/x.png",
		"https://185.199.108.133/x.png",
		"https://[2606:50c0:8000::154]/x.png",
		"https://raw.g\u0130thubusercontent.com/x.png", // İ lower-cases to i
		"https://raw.githubusercontent.com/x .png",
		" https://raw.githubusercontent.com/x.png",
		"https://raw.githubusercontent.com/x.png\n",
		"https://raw.githubusercontent.com/x\t.png",
		"https://raw.githubusercontent.com/x\x00.png",
		"https://raw.githubusercontent.com/x\u00a0.png",
		"https://raw.githubusercontent.com\\@evil.io/x.png",
		"https://raw.githubusercontent.com/%zz",
		"not a url at all",
		"https://raw.githubusercontent.com/" + strings.Repeat("a", logourl.MaxLength),
	} {
		assert.Nil(t, a.Clean(raw), "%q", raw)
	}
}

func TestUpperCaseSchemeAndHostMatchAndAreKeptAsWritten(t *testing.T) {
	a := allowlist(t)
	for _, raw := range []string{
		"HTTPS://raw.githubusercontent.com/x.png",
		"https://RAW.GitHubUserContent.COM/x.png",
		"https://raw.githubusercontent.com",
		"https://raw.githubusercontent.com/x.png?raw=1",
		"https://raw.githubusercontent.com/x.png#top",
	} {
		got := a.Clean(raw)
		require.NotNil(t, got, raw)
		assert.Equal(t, raw, *got)
	}
	ok := "https://raw.githubusercontent.com/" + strings.Repeat("a", logourl.MaxLength-len("https://raw.githubusercontent.com/"))
	assert.NotNil(t, a.Clean(ok), "exactly MaxLength bytes")
}

func TestAPathPrefixEntryAllowsOnlyInsideItsPrefix(t *testing.T) {
	a := allowlist(t, "raw.githubusercontent.com", bucketEntry)
	for _, raw := range []string{
		"https://s3.amazonaws.com/bze-logos/0b/c2/x_360_360.jpg",
		"https://s3.amazonaws.com/bze-logos/a/b/c.jpg",
		githubLogo,
	} {
		got := a.Clean(raw)
		require.NotNil(t, got, raw)
		assert.Equal(t, raw, *got)
	}
	for _, raw := range []string{
		"https://s3.amazonaws.com/other-bucket/x.jpg",
		"https://s3.amazonaws.com/bze-logos_evil/x.jpg",
		"https://s3.amazonaws.com/",
		"https://s3.amazonaws.com",
		"https://s3.amazonaws.com/bze-logos/../other-bucket/x.jpg",
		"https://s3.amazonaws.com/bze-logos/a/b/../../../other-bucket/x.jpg",
		"https://s3.amazonaws.com/bze-logos/%2e%2e/other-bucket/x.jpg",
		"https://s3.amazonaws.com/bze-logos/..%2fother-bucket/x.jpg",
		"https://s3.amazonaws.com/bze-logos/..\\other-bucket/x.jpg",
		"https://s3.amazonaws.com:443/bze-logos/x.jpg",
		"http://s3.amazonaws.com/bze-logos/x.jpg",
		"https://bucket.s3.amazonaws.com/bze-logos/x.jpg",
		"https://s3.amazonaws.com/bze-logos/a/../b.jpg",
		"https://s3.amazonaws.com/evil//../bze-logos/x.jpg",
		"https://s3.amazonaws.com/bze-logos/a%2fb/%2e%2e/%2e%2e/evil/x.jpg",
		"https://s3.amazonaws.com/bze-logos/a%2Fb/x.jpg",
		"https://s3.amazonaws.com/bze-logos/a%5Cb/x.jpg",
		"https://s3.amazonaws.com/bze-logos%2Fx/\u00e9", // a non-ASCII rune makes Go re-encode the path
		"https://s3.amazonaws.com/evil%2F..%2Fbze-logos/x/\u00e9",
		"https://s3.amazonaws.com/bze-logos/./x.jpg",
		"https://s3.amazonaws.com/bze-logos//x.jpg",
		"https://s3.amazonaws.com/BZE-Logos/x.jpg",
	} {
		assert.Nil(t, a.Clean(raw), raw)
	}
}

func TestANonASCIIHostNeverMatches(t *testing.T) {
	a := allowlist(t, "logos.kelvin.example")
	assert.NotNil(t, a.Clean("https://logos.kelvin.example/x.png"))
	assert.Nil(t, a.Clean("https://logos.\u212aelvin.example/x.png"), "the Kelvin sign lower-cases to k")
	assert.Nil(t, a.Clean("https://logos.\u212aELVIN.example/x.png"))
	assert.Nil(t, a.Clean("https://logos.kelv\u0130n.example/x.png"), "İ lower-cases to i")
}

func TestAPathPrefixIsCaseSensitive(t *testing.T) {
	a := allowlist(t, "S3.Amazonaws.com/BZE-Logos/")
	got := a.Clean("https://s3.amazonaws.com/BZE-Logos/x.jpg")
	require.NotNil(t, got, "the host is lower-cased, the path kept")
	assert.Nil(t, a.Clean("https://s3.amazonaws.com/bze-logos/x.jpg"), "URL paths are case-sensitive")
	list, err := logourl.ParseList("S3.Amazonaws.com/BZE-Logos/")
	require.NoError(t, err)
	assert.Equal(t, []string{"s3.amazonaws.com/BZE-Logos/"}, list)
}

func TestParseListNormalisesEntries(t *testing.T) {
	list, err := logourl.ParseList(" Raw.GitHubUserContent.com , " + bucketEntry + ",S3.amazonaws.com/bze-logos")
	require.NoError(t, err)
	assert.Equal(t, []string{"raw.githubusercontent.com", bucketEntry, bucketEntry}, list)
}

func TestMalformedEntriesAreErrors(t *testing.T) {
	for _, list := range []string{
		"raw.githubusercontent.com,",
		",raw.githubusercontent.com",
		"https://raw.githubusercontent.com",
		"raw.githubusercontent.com:443",
		"user@raw.githubusercontent.com",
		"185.199.108.133",
		"[::1]",
		"*.githubusercontent.com",
		"-bad.example.com",
		"bad..example.com",
		"raw.githubusercontent.com/a/../b",
		"raw.githubusercontent.com/a//b",
		"raw.githubusercontent.com/./a",
		"raw.githubusercontent.com/a%2fb",
		"raw.githubusercontent.com/a\\b",
		"raw.githubusercontent.com/a?b",
		"raw githubusercontent.com",
	} {
		_, err := logourl.ParseList(list)
		require.Error(t, err, list)
		_, err = logourl.New(strings.Split(list, ","))
		require.Error(t, err, list)
	}
}
