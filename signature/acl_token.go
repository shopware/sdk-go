package signature

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// ACLTokenHeader is the header an app iframe sends the Administration ACL token in.
// It carries the raw token, without a "Bearer" prefix.
const ACLTokenHeader = "x-shopware-auth" //nolint:gosec // G101: header name, not a credential

const (
	aclTokenAlgorithm      = "HS256"
	aclTokenSegments       = 3
	aclTokenAudiencePrefix = "app:"
)

// ErrInvalidACLToken is wrapped by every error VerifyACLToken and
// UnverifiedACLTokenShopID return.
var ErrInvalidACLToken = errors.New("ACL token rejected")

// ACLToken holds the verified claims of an Administration ACL token.
type ACLToken struct {
	ShopID        string
	ShopURL       string
	AppName       string
	AppVersion    string
	UserID        string
	IntegrationID string
	Permissions   []string
	ExpiresAt     time.Time
}

// HasPermission reports whether the token grants the given privilege, e.g. "product:read".
func (t *ACLToken) HasPermission(permission string) bool {
	return slices.Contains(t.Permissions, permission)
}

// VerifyACLToken verifies the signed token the Administration issues for an app
// iframe (context.getAclToken() of the Meteor Admin SDK) and returns its claims.
//
// shopSecret is the secret of the shop from the app registration, not the app
// secret. The token must be signed with HS256, issued by shopID for appName and
// valid at now. Time claims are checked without leeway.
//
// Every error wraps ErrInvalidACLToken.
func VerifyACLToken(token, shopSecret, shopID, appName string, now time.Time) (*ACLToken, error) {
	if shopSecret == "" {
		return nil, invalidACLToken("missing shop secret")
	}

	segments, err := splitACLToken(token)
	if err != nil {
		return nil, err
	}
	header, payload, sig := segments[0], segments[1], segments[2]

	headerFields, err := decodeACLTokenSegment(header)
	if err != nil {
		return nil, err
	}
	if alg, ok := headerFields["alg"].(string); !ok || alg != aclTokenAlgorithm {
		return nil, invalidACLToken("algorithm must be " + aclTokenAlgorithm)
	}

	rawSig, err := base64.RawURLEncoding.Strict().DecodeString(sig)
	if err != nil {
		return nil, invalidACLToken("segment is not base64url")
	}
	mac := hmac.New(sha256.New, []byte(shopSecret))
	mac.Write([]byte(header + "." + payload))
	if !hmac.Equal(rawSig, mac.Sum(nil)) {
		return nil, invalidACLToken("signature mismatch")
	}

	claims, err := decodeACLTokenSegment(payload)
	if err != nil {
		return nil, err
	}

	return validateACLTokenClaims(claims, shopID, appName, now)
}

// UnverifiedACLTokenShopID reads the shop id (iss) from a token without
// verifying anything. Only use it to load the shop whose secret then verifies
// the token with VerifyACLToken.
func UnverifiedACLTokenShopID(token string) (string, error) {
	segments, err := splitACLToken(token)
	if err != nil {
		return "", err
	}

	claims, err := decodeACLTokenSegment(segments[1])
	if err != nil {
		return "", err
	}

	iss, ok := claims["iss"].(string)
	if !ok || iss == "" {
		return "", invalidACLToken("issuer is empty")
	}

	return iss, nil
}

func validateACLTokenClaims(claims map[string]any, shopID, appName string, now time.Time) (*ACLToken, error) {
	if iss, ok := claims["iss"].(string); !ok || iss != shopID {
		return nil, invalidACLToken("issuer mismatch")
	}
	if claimShopID, ok := claims["shopId"].(string); !ok || claimShopID != shopID {
		return nil, invalidACLToken("shopId mismatch")
	}
	if !aclTokenAudienceContains(claims["aud"], aclTokenAudiencePrefix+appName) {
		return nil, invalidACLToken("audience mismatch")
	}

	expiresAt, err := checkACLTokenTimes(claims, now)
	if err != nil {
		return nil, err
	}

	if claimAppName, ok := claims["appName"].(string); !ok || claimAppName != appName {
		return nil, invalidACLToken("appName mismatch")
	}

	userID, ok := claims["sub"].(string)
	if !ok || userID == "" {
		return nil, invalidACLToken("subject is empty")
	}

	shopURL, okURL := claims["shopUrl"].(string)
	appVersion, okVersion := claims["appVersion"].(string)
	integrationID, okIntegration := claims["integrationId"].(string)
	if !okURL || !okVersion || !okIntegration {
		return nil, invalidACLToken("shopUrl, appVersion and integrationId must be strings")
	}

	permissions, err := aclTokenPermissions(claims["permissions"])
	if err != nil {
		return nil, err
	}

	return &ACLToken{
		ShopID:        shopID,
		ShopURL:       shopURL,
		AppName:       appName,
		AppVersion:    appVersion,
		UserID:        userID,
		IntegrationID: integrationID,
		Permissions:   permissions,
		ExpiresAt:     expiresAt,
	}, nil
}

func checkACLTokenTimes(claims map[string]any, now time.Time) (time.Time, error) {
	iat, okIat := claims["iat"].(float64)
	nbf, okNbf := claims["nbf"].(float64)
	exp, okExp := claims["exp"].(float64)
	if !okIat || !okNbf || !okExp {
		return time.Time{}, invalidACLToken("iat, nbf and exp must be numbers")
	}

	nowSeconds := float64(now.UnixNano()) / float64(time.Second)
	if iat > nowSeconds {
		return time.Time{}, invalidACLToken("issued in the future")
	}
	if nbf > nowSeconds {
		return time.Time{}, invalidACLToken("not valid yet")
	}
	if exp <= nowSeconds {
		return time.Time{}, invalidACLToken("expired")
	}

	seconds, fraction := math.Modf(exp)

	return time.Unix(int64(seconds), int64(fraction*float64(time.Second))), nil
}

func aclTokenAudienceContains(aud any, expected string) bool {
	switch value := aud.(type) {
	case string:
		return value == expected
	case []any:
		return slices.Contains(value, any(expected))
	default:
		return false
	}
}

func aclTokenPermissions(raw any) ([]string, error) {
	list, ok := raw.([]any)
	if !ok {
		return nil, invalidACLToken("permissions must be a list of strings")
	}

	permissions := make([]string, 0, len(list))
	for _, entry := range list {
		permission, isString := entry.(string)
		if !isString {
			return nil, invalidACLToken("permissions must be a list of strings")
		}
		permissions = append(permissions, permission)
	}

	return permissions, nil
}

func splitACLToken(token string) ([]string, error) {
	segments := strings.Split(token, ".")
	if len(segments) != aclTokenSegments {
		return nil, invalidACLToken("token must have three segments")
	}

	return segments, nil
}

func decodeACLTokenSegment(segment string) (map[string]any, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(segment)
	if err != nil {
		return nil, invalidACLToken("segment is not base64url")
	}

	var value any
	if unmarshalErr := json.Unmarshal(raw, &value); unmarshalErr != nil {
		return nil, invalidACLToken("segment is not valid JSON")
	}

	object, ok := value.(map[string]any)
	if !ok {
		return nil, invalidACLToken("segment is not an object")
	}

	return object, nil
}

func invalidACLToken(reason string) error {
	return fmt.Errorf("%w: %s", ErrInvalidACLToken, reason)
}
