package testutil

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"time"
)

const aclTokenLifetime = 5 * time.Minute

// NewACLTokenClaims returns the claims of an Administration ACL token as
// Shopware issues it at issuedAt, with a lifetime of five minutes.
func NewACLTokenClaims(shopID, appName string, issuedAt time.Time) map[string]any {
	return map[string]any{
		"iss":           shopID,
		"aud":           "app:" + appName,
		"sub":           "user-1",
		"iat":           issuedAt.Unix(),
		"nbf":           issuedAt.Unix(),
		"exp":           issuedAt.Add(aclTokenLifetime).Unix(),
		"jti":           "token-1",
		"shopId":        shopID,
		"shopUrl":       "https://test-shop.com",
		"appName":       appName,
		"appVersion":    "1.0.0",
		"integrationId": "integration-1",
		"permissions":   []string{"product:read", "sales_channel:read"},
	}
}

// SignACLToken builds an HS256 token from the claims, signed with secret.
func SignACLToken(claims map[string]any, secret string) string {
	return SignACLTokenSegments(mustMarshal(map[string]string{"alg": "HS256", "typ": "JWT"}), mustMarshal(claims), secret)
}

// SignACLTokenSegments builds a token from a raw header and payload, signed
// with HMAC-SHA256. Use it for tokens Shopware would never issue.
func SignACLTokenSegments(header, payload []byte, secret string) string {
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
