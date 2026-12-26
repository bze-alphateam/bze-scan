// Package logourl decides which token and chain logo URLs the API may serve.
// Those logos come from third parties (a token creator's bank metadata, a
// chain registry entry), and every client that renders one makes its user's
// browser or app fetch that host. A URL is served only when it is
// https on an allowlisted host; anything else is served as null, so clients
// show their fallback.
package logourl

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"unicode"
)

// DefaultAllowedHosts is the allowlist LOGO_ALLOWED_HOSTS defaults to: the
// one place to add a trusted logo host. Entries are comma-separated, each a
// host or a host/path-prefix (for example one bucket of a shared host,
// s3.amazonaws.com/bze-logos/ — never the bare shared host).
const DefaultAllowedHosts = "raw.githubusercontent.com"

// MaxLength is the longest logo URL served, in bytes.
const MaxLength = 2048

// Sanitizer turns a stored logo URL into what the API serves.
type Sanitizer interface {
	// Clean returns raw unchanged when it may be served, else nil.
	Clean(raw string) *string
}

// entry is one allowlist entry: an exact host and, optionally, a cleaned
// path prefix without its trailing slash.
type entry struct {
	host   string
	prefix string
}

// Allowlist is the Sanitizer over a list of allowed hosts.
type Allowlist struct {
	entries []entry
}

var _ Sanitizer = (*Allowlist)(nil)

// ParseList splits a comma-separated allowlist into its validated entries,
// lower-cased; a blank list is DefaultAllowedHosts. A malformed entry is an
// error.
func ParseList(list string) ([]string, error) {
	if strings.TrimSpace(list) == "" {
		list = DefaultAllowedHosts
	}
	var out []string
	for item := range strings.SplitSeq(list, ",") {
		e, err := parseEntry(strings.TrimSpace(item))
		if err != nil {
			return nil, err
		}
		out = append(out, e.String())
	}
	return out, nil
}

// New returns the allowlist of entries (as ParseList returns them); no
// entries is DefaultAllowedHosts. A malformed entry is an error.
func New(entries []string) (*Allowlist, error) {
	if len(entries) == 0 {
		var err error
		if entries, err = ParseList(DefaultAllowedHosts); err != nil {
			return nil, err
		}
	}
	a := &Allowlist{}
	for _, item := range entries {
		e, err := parseEntry(strings.TrimSpace(item))
		if err != nil {
			return nil, err
		}
		a.entries = append(a.entries, e)
	}
	return a, nil
}

// String is the entry as written in the list.
func (e entry) String() string {
	if e.prefix == "" {
		return e.host
	}
	return e.host + e.prefix + "/"
}

// parseEntry reads "host" or "host/path-prefix".
func parseEntry(item string) (entry, error) {
	if item == "" {
		return entry{}, errors.New("empty entry")
	}
	host, prefix, hasPath := strings.Cut(item, "/")
	host = strings.ToLower(host)
	if !validHost(host) {
		return entry{}, fmt.Errorf("entry %q: host must be a plain host name (no scheme, port, userinfo or IP address)", item)
	}
	e := entry{host: host}
	if !hasPath {
		return e, nil
	}
	if strings.ContainsAny(prefix, `\%?#:@ `) || strings.ContainsFunc(prefix, nonASCII) {
		return entry{}, fmt.Errorf("entry %q: path prefix has a character that is not allowed", item)
	}
	p := "/" + strings.TrimSuffix(prefix, "/")
	if p == "/" {
		return e, nil
	}
	if !cleanSegments(p) {
		return entry{}, fmt.Errorf("entry %q: path prefix must be a clean path (no //, . or ..)", item)
	}
	e.prefix = p
	return e, nil
}

// cleanSegments is whether every /-separated segment of p (which starts with
// "/") is a real name: none empty, "." or "..".
func cleanSegments(p string) bool {
	for seg := range strings.SplitSeq(p[1:], "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func nonASCII(r rune) bool { return r >= 0x80 }

// validHost is whether h is a lower-case DNS host name: dot-separated labels
// of letters, digits and hyphens, not an IP address.
func validHost(h string) bool {
	if h == "" || len(h) > 253 || net.ParseIP(h) != nil {
		return false
	}
	for label := range strings.SplitSeq(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

// Clean returns raw unchanged when it is https on an allowed host (inside
// its path prefix, if the entry has one), else nil. The check is on the
// parsed URL: the scheme must be https, with no userinfo, no port (not even
// :443), no IP address, an ASCII host name equal to an entry's, and raw must
// hold no whitespace, control character or backslash and be at most
// MaxLength bytes.
func (a *Allowlist) Clean(raw string) *string {
	if raw == "" || len(raw) > MaxLength || strings.ContainsFunc(raw, forbidden) {
		return nil
	}
	if len(raw) < len("https://") || !strings.EqualFold(raw[:len("https://")], "https://") {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil {
		return nil
	}
	// The authority as written in raw must be the parsed host, ASCII only
	// (so no escaped host and no Unicode letter that lower-cases to an ASCII
	// one gets by), and a plain host name: no port, brackets or IP address.
	authority := raw[len("https://"):]
	if i := strings.IndexAny(authority, "/?#"); i >= 0 {
		authority = authority[:i]
	}
	if authority != u.Host || strings.ContainsFunc(authority, nonASCII) {
		return nil
	}
	host := strings.ToLower(authority)
	if !validHost(host) {
		return nil
	}
	for _, e := range a.entries {
		if e.host == host && within(u, e.prefix) {
			out := raw
			return &out
		}
	}
	return nil
}

// within is whether u's path lies inside prefix on a segment boundary; any
// path is within an empty prefix. The path is never cleaned (browsers and Go
// resolve dot segments differently): one with an empty, "." or ".."
// segment, or an escaped dot, slash or backslash, is outside every prefix.
func within(u *url.URL, prefix string) bool {
	if prefix == "" {
		return true
	}
	p := u.EscapedPath()
	if !strings.HasPrefix(p, "/") || !cleanSegments(p) {
		return false
	}
	// The escapes are looked for in the path as written too: EscapedPath
	// re-encodes from the decoded path when the written one holds a
	// character Go deems invalid there, turning a written %2F into /.
	for _, written := range []string{p, u.RawPath} {
		lower := strings.ToLower(written)
		if strings.Contains(lower, "%2e") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
			return false
		}
	}
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

// forbidden are the runes no served logo URL holds: whitespace, control
// characters and the backslash browsers read as a slash.
func forbidden(r rune) bool {
	return r <= ' ' || r == 0x7f || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r)
}
