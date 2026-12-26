package dto

import "github.com/bze-alphateam/bze-scan/backend/internal/logourl"

// logo is a stored logo URL as the API serves it: raw when logos serves it,
// else null (no logo, an empty one, or no sanitiser).
func logo(logos logourl.Sanitizer, raw *string) *string {
	if raw == nil || *raw == "" || logos == nil {
		return nil
	}
	return logos.Clean(*raw)
}
