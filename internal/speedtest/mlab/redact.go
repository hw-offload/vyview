package mlab

import (
	"regexp"
	"strings"
)

var (
	urlPattern                 = regexp.MustCompile(`(?i)\b(?:wss?|https?)://[^\s"'<>]+`)
	bearerPattern              = regexp.MustCompile(`(?i)\bBearer\s+[^\s,;"'<>}]+`)
	jwtPattern                 = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*`)
	doubleQuotedJSONCredRegexp = regexp.MustCompile(`(?i)("(?:access_token|priority_token|authorization)"\s*:\s*)"(?:\\.|[^"\r\n])*"`)
	singleQuotedJSONCredRegexp = regexp.MustCompile(`(?i)('(?:access_token|priority_token|authorization)'\s*:\s*)'(?:\\.|[^'\r\n])*'`)
	authHeaderPattern          = regexp.MustCompile(`(?i)\b(authorization)\s*:\s*([^\r\n]+)`)
	credentialPattern          = regexp.MustCompile(`(?i)\b(access_token|priority_token|authorization)\s*=\s*(?:"(?:\\.|[^"\r\n])*"|'(?:\\.|[^'\r\n])*'|[^\s&;,}'"]+)`)
	colonCredentialPattern     = regexp.MustCompile(`(?i)\b(access_token|priority_token)\s*:\s*(?:"(?:\\.|[^"\r\n])*"|'(?:\\.|[^'\r\n])*'|[^\s&;,}'"]+)`)
)

type sanitizedError struct {
	message string
	cause   error
}

func (e *sanitizedError) Error() string { return e.message }
func (e *sanitizedError) Unwrap() error { return e.cause }

// Redact removes complete service URLs, bearer credentials, JWTs, and token values
// from arbitrary diagnostics. It is intentionally conservative.
func Redact(value string) string {
	value = urlPattern.ReplaceAllString(value, "<redacted-url>")
	value = bearerPattern.ReplaceAllString(value, "Bearer <redacted>")
	value = jwtPattern.ReplaceAllString(value, "<redacted-token>")
	value = doubleQuotedJSONCredRegexp.ReplaceAllString(value, `$1"<redacted>"`)
	value = singleQuotedJSONCredRegexp.ReplaceAllString(value, `$1'<redacted>'`)
	value = authHeaderPattern.ReplaceAllStringFunc(value, func(match string) string {
		sub := authHeaderPattern.FindStringSubmatch(match)
		if len(sub) < 3 {
			return match
		}
		trimmed := strings.TrimSpace(sub[2])
		const redactedBearer = "Bearer <redacted>"
		if len(trimmed) >= len(redactedBearer) && strings.EqualFold(trimmed[:len(redactedBearer)], redactedBearer) {
			rest := trimmed[len(redactedBearer):]
			if rest == "" {
				return sub[1] + ": " + redactedBearer
			}
			if rest[0] == ' ' || rest[0] == '\t' || rest[0] == ',' || rest[0] == ';' {
				return sub[1] + ": " + redactedBearer + rest
			}
		}
		return sub[1] + ": <redacted>"
	})
	value = credentialPattern.ReplaceAllString(value, "$1=<redacted>")
	value = colonCredentialPattern.ReplaceAllString(value, "$1: <redacted>")
	return value
}
