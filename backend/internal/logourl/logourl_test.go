package logourl_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bze-alphateam/bze-scan/backend/internal/logourl"
)

// keybaseEntry is the entry that would allow the Keybase validator pictures.
const keybaseEntry = "s3.amazonaws.com/keybase_processed_uploads/"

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
		assert.Nil(t, a.Clean("https://s3.amazonaws.com/keybase_processed_uploads/0b/x_360_360.jpg"),
			"Keybase pictures are not in the default")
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
	a := allowlist(t, "raw.githubusercontent.com", keybaseEntry)
	for _, raw := range []string{
		"https://s3.amazonaws.com/keybase_processed_uploads/0b/c2/x_360_360.jpg",
		"https://s3.amazonaws.com/keybase_processed_uploads/a/../b.jpg",
		githubLogo,
	} {
		got := a.Clean(raw)
		require.NotNil(t, got, raw)
		assert.Equal(t, raw, *got)
	}
	for _, raw := range []string{
		"https://s3.amazonaws.com/other-bucket/x.jpg",
		"https://s3.amazonaws.com/keybase_processed_uploads_evil/x.jpg",
		"https://s3.amazonaws.com/",
		"https://s3.amazonaws.com",
		"https://s3.amazonaws.com/keybase_processed_uploads/../other-bucket/x.jpg",
		"https://s3.amazonaws.com/keybase_processed_uploads/a/b/../../../other-bucket/x.jpg",
		"https://s3.amazonaws.com/keybase_processed_uploads/%2e%2e/other-bucket/x.jpg",
		"https://s3.amazonaws.com/keybase_processed_uploads/..%2fother-bucket/x.jpg",
		"https://s3.amazonaws.com/keybase_processed_uploads/..\\other-bucket/x.jpg",
		"https://s3.amazonaws.com:443/keybase_processed_uploads/x.jpg",
		"http://s3.amazonaws.com/keybase_processed_uploads/x.jpg",
		"https://bucket.s3.amazonaws.com/keybase_processed_uploads/x.jpg",
	} {
		assert.Nil(t, a.Clean(raw), raw)
	}
}

func TestParseListNormalisesEntries(t *testing.T) {
	list, err := logourl.ParseList(" Raw.GitHubUserContent.com , " + keybaseEntry + ",S3.amazonaws.com/keybase_processed_uploads")
	require.NoError(t, err)
	assert.Equal(t, []string{"raw.githubusercontent.com", keybaseEntry, keybaseEntry}, list)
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
