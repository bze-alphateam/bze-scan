package serve

import (
	"fmt"

	"github.com/bze-alphateam/bze-scan/backend/config"
	"github.com/bze-alphateam/bze-scan/backend/internal/logourl"
)

// NewLogoSanitizer is the sanitiser of every logo URL the API serves and
// the denoms set stores: https on cfg.LogoAllowedHosts (none is
// logourl.DefaultAllowedHosts), anything else null.
func NewLogoSanitizer(cfg *config.Config) (logourl.Sanitizer, error) {
	a, err := logourl.New(cfg.LogoAllowedHosts)
	if err != nil {
		return nil, fmt.Errorf("logo allowlist: %w", err)
	}
	return a, nil
}
