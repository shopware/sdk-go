package signature_test

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/shopware/sdk-go/internal/testutil"
	"github.com/shopware/sdk-go/signature"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	aclSecret  = "shop-secret"
	aclShopID  = "shop-1"
	aclAppName = "MyApp"
)

var aclNow = time.Date(2026, time.June, 15, 12, 0, 0, 0, time.UTC)

func aclClaims(overrides map[string]any) map[string]any {
	claims := testutil.NewACLTokenClaims(aclShopID, aclAppName, aclNow)
	for key, value := range overrides {
		if value == nil {
			delete(claims, key)
			continue
		}
		claims[key] = value
	}

	return claims
}

func aclToken(overrides map[string]any) string {
	return testutil.SignACLToken(aclClaims(overrides), aclSecret)
}

func aclTokenWithHeader(t *testing.T, header map[string]any) string {
	t.Helper()
	rawHeader, err := json.Marshal(header)
	require.NoError(t, err)
	rawClaims, err := json.Marshal(aclClaims(nil))
	require.NoError(t, err)

	return testutil.SignACLTokenSegments(rawHeader, rawClaims, aclSecret)
}

func verifyACLToken(token string) (*signature.ACLToken, error) {
	return signature.VerifyACLToken(token, aclSecret, aclShopID, aclAppName, aclNow)
}

func TestVerifyACLToken_Valid(t *testing.T) {
	t.Parallel()

	token, err := verifyACLToken(aclToken(nil))

	require.NoError(t, err)
	assert.Equal(t, &signature.ACLToken{
		ShopID:        aclShopID,
		ShopURL:       "https://test-shop.com",
		AppName:       aclAppName,
		AppVersion:    "1.0.0",
		UserID:        "user-1",
		IntegrationID: "integration-1",
		Permissions:   []string{"product:read", "sales_channel:read"},
		ExpiresAt:     aclNow.Add(5 * time.Minute).Local(),
	}, token)
	assert.True(t, token.HasPermission("product:read"))
	assert.False(t, token.HasPermission("product:write"))
}

func TestVerifyACLToken_AudienceList(t *testing.T) {
	t.Parallel()

	_, err := verifyACLToken(aclToken(map[string]any{"aud": []string{"app:OtherApp", "app:" + aclAppName}}))

	require.NoError(t, err)
}

func TestVerifyACLToken_EmptyPermissions(t *testing.T) {
	t.Parallel()

	token, err := verifyACLToken(aclToken(map[string]any{"permissions": []string{}}))

	require.NoError(t, err)
	assert.Empty(t, token.Permissions)
	assert.False(t, token.HasPermission("product:read"))
}

func TestVerifyACLToken_FractionalTimestamps(t *testing.T) {
	t.Parallel()

	now := float64(aclNow.Unix())
	token, err := verifyACLToken(aclToken(map[string]any{"iat": now - 0.75, "nbf": now - 0.5, "exp": now + 0.5}))

	require.NoError(t, err)
	assert.Equal(t, aclNow.Add(500*time.Millisecond).UnixMilli(), token.ExpiresAt.UnixMilli())
}

func TestVerifyACLToken_Algorithm(t *testing.T) {
	t.Parallel()

	rawClaims, err := json.Marshal(aclClaims(nil))
	require.NoError(t, err)
	hs384Header := []byte(`{"alg":"HS384","typ":"JWT"}`)
	hs384Input := base64.RawURLEncoding.EncodeToString(hs384Header) + "." + base64.RawURLEncoding.EncodeToString(rawClaims)
	mac := hmac.New(sha512.New384, []byte(aclSecret))
	mac.Write([]byte(hs384Input))
	unsigned := strings.SplitN(aclTokenWithHeader(t, map[string]any{"alg": "none"}), ".", 3)

	tests := []struct {
		name  string
		token string
	}{
		{name: "none without signature", token: unsigned[0] + "." + unsigned[1] + "."},
		{name: "none with signature", token: aclTokenWithHeader(t, map[string]any{"alg": "none", "typ": "JWT"})},
		{name: "HS384", token: hs384Input + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))},
		{name: "lower case", token: aclTokenWithHeader(t, map[string]any{"alg": "hs256"})},
		{name: "missing", token: aclTokenWithHeader(t, map[string]any{"typ": "JWT"})},
		{name: "not a string", token: aclTokenWithHeader(t, map[string]any{"alg": 1})},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, verifyErr := verifyACLToken(tt.token)

			require.ErrorIs(t, verifyErr, signature.ErrInvalidACLToken)
			assert.ErrorContains(t, verifyErr, "algorithm must be HS256")
		})
	}
}

func TestVerifyACLToken_Signature(t *testing.T) {
	t.Parallel()

	valid := strings.Split(aclToken(nil), ".")
	forged := strings.Split(aclToken(map[string]any{"permissions": []string{"order:delete"}}), ".")

	tests := []struct {
		name        string
		token       string
		errContains string
	}{
		{name: "other secret", token: testutil.SignACLToken(aclClaims(nil), "other-secret"), errContains: "signature mismatch"},
		{name: "changed claims", token: valid[0] + "." + forged[1] + "." + valid[2], errContains: "signature mismatch"},
		{name: "empty signature", token: valid[0] + "." + valid[1] + ".", errContains: "signature mismatch"},
		{name: "signature not base64url", token: valid[0] + "." + valid[1] + ".!!!", errContains: "not base64url"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := verifyACLToken(tt.token)

			require.ErrorIs(t, err, signature.ErrInvalidACLToken)
			assert.ErrorContains(t, err, tt.errContains)
		})
	}
}

func TestVerifyACLToken_EmptySecret(t *testing.T) {
	t.Parallel()

	token := testutil.SignACLToken(aclClaims(nil), "")

	_, err := signature.VerifyACLToken(token, "", aclShopID, aclAppName, aclNow)

	require.ErrorIs(t, err, signature.ErrInvalidACLToken)
	assert.ErrorContains(t, err, "missing shop secret")
}

func TestVerifyACLToken_Malformed(t *testing.T) {
	t.Parallel()

	valid := strings.Split(aclToken(nil), ".")
	header := []byte(`{"alg":"HS256"}`)

	tests := []struct {
		name        string
		token       string
		errContains string
	}{
		{name: "empty", token: "", errContains: "three segments"},
		{name: "two segments", token: valid[0] + "." + valid[1], errContains: "three segments"},
		{name: "four segments", token: strings.Join(valid, ".") + "." + valid[1], errContains: "three segments"},
		{name: "header not base64url", token: "!!!." + valid[1] + "." + valid[2], errContains: "not base64url"},
		{name: "padded header", token: valid[0] + "=." + valid[1] + "." + valid[2], errContains: "not base64url"},
		{
			name:        "header not JSON",
			token:       testutil.SignACLTokenSegments([]byte("not json"), []byte("{}"), aclSecret),
			errContains: "not valid JSON",
		},
		{
			name:        "header not an object",
			token:       testutil.SignACLTokenSegments([]byte("[]"), []byte("{}"), aclSecret),
			errContains: "not an object",
		},
		{
			name:        "payload not JSON",
			token:       testutil.SignACLTokenSegments(header, []byte("not json"), aclSecret),
			errContains: "not valid JSON",
		},
		{
			name:        "payload not an object",
			token:       testutil.SignACLTokenSegments(header, []byte("[]"), aclSecret),
			errContains: "not an object",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := verifyACLToken(tt.token)

			require.ErrorIs(t, err, signature.ErrInvalidACLToken)
			assert.ErrorContains(t, err, tt.errContains)
		})
	}
}

func TestVerifyACLToken_InvalidClaims(t *testing.T) {
	t.Parallel()

	now := aclNow.Unix()

	tests := []struct {
		name        string
		claims      map[string]any
		errContains string
	}{
		{name: "issuer", claims: map[string]any{"iss": "other-shop"}, errContains: "issuer mismatch"},
		{name: "missing issuer", claims: map[string]any{"iss": nil}, errContains: "issuer mismatch"},
		{name: "shopId claim", claims: map[string]any{"shopId": "other-shop"}, errContains: "shopId mismatch"},
		{name: "missing shopId claim", claims: map[string]any{"shopId": nil}, errContains: "shopId mismatch"},
		{name: "audience", claims: map[string]any{"aud": "app:OtherApp"}, errContains: "audience mismatch"},
		{name: "audience without prefix", claims: map[string]any{"aud": aclAppName}, errContains: "audience mismatch"},
		{name: "missing audience", claims: map[string]any{"aud": nil}, errContains: "audience mismatch"},
		{name: "audience type", claims: map[string]any{"aud": 1}, errContains: "audience mismatch"},
		{name: "audience list without app", claims: map[string]any{"aud": []string{"app:OtherApp"}}, errContains: "audience mismatch"},
		{name: "iat in the future", claims: map[string]any{"iat": now + 1}, errContains: "issued in the future"},
		{name: "nbf in the future", claims: map[string]any{"nbf": now + 1}, errContains: "not valid yet"},
		{name: "nbf a fraction in the future", claims: map[string]any{"nbf": float64(now) + 0.001}, errContains: "not valid yet"},
		{name: "expired", claims: map[string]any{"exp": now - 1}, errContains: "expired"},
		{name: "expires right now", claims: map[string]any{"exp": now}, errContains: "expired"},
		{name: "iat type", claims: map[string]any{"iat": "1"}, errContains: "must be numbers"},
		{name: "missing nbf", claims: map[string]any{"nbf": nil}, errContains: "must be numbers"},
		{name: "missing exp", claims: map[string]any{"exp": nil}, errContains: "must be numbers"},
		{name: "appName claim", claims: map[string]any{"appName": "OtherApp"}, errContains: "appName mismatch"},
		{name: "empty subject", claims: map[string]any{"sub": ""}, errContains: "subject is empty"},
		{name: "missing subject", claims: map[string]any{"sub": nil}, errContains: "subject is empty"},
		{name: "subject type", claims: map[string]any{"sub": 1}, errContains: "subject is empty"},
		{name: "shopUrl type", claims: map[string]any{"shopUrl": 1}, errContains: "must be strings"},
		{name: "missing appVersion", claims: map[string]any{"appVersion": nil}, errContains: "must be strings"},
		{name: "integrationId type", claims: map[string]any{"integrationId": 1}, errContains: "must be strings"},
		{name: "permissions type", claims: map[string]any{"permissions": "product:read"}, errContains: "permissions"},
		{name: "permission entry type", claims: map[string]any{"permissions": []any{"product:read", 1}}, errContains: "permissions"},
		{name: "missing permissions", claims: map[string]any{"permissions": nil}, errContains: "permissions"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := verifyACLToken(aclToken(tt.claims))

			require.ErrorIs(t, err, signature.ErrInvalidACLToken)
			assert.ErrorContains(t, err, tt.errContains)
		})
	}
}

func TestVerifyACLToken_NullPermissions(t *testing.T) {
	t.Parallel()

	claims := aclClaims(nil)
	claims["permissions"] = nil

	_, err := verifyACLToken(testutil.SignACLToken(claims, aclSecret))

	require.ErrorIs(t, err, signature.ErrInvalidACLToken)
	assert.ErrorContains(t, err, "permissions")
}

func TestVerifyACLToken_Clock(t *testing.T) {
	t.Parallel()

	token := aclToken(nil)

	tests := []struct {
		name        string
		now         time.Time
		errContains string
	}{
		{name: "one second before issue", now: aclNow.Add(-time.Second), errContains: "issued in the future"},
		{name: "at issue", now: aclNow},
		{name: "last moment", now: aclNow.Add(5*time.Minute - time.Millisecond)},
		{name: "at expiry", now: aclNow.Add(5 * time.Minute), errContains: "expired"},
		{name: "after expiry", now: aclNow.Add(5*time.Minute + time.Second), errContains: "expired"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := signature.VerifyACLToken(token, aclSecret, aclShopID, aclAppName, tt.now)

			if tt.errContains == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, signature.ErrInvalidACLToken)
			assert.ErrorContains(t, err, tt.errContains)
		})
	}
}

func TestUnverifiedACLTokenShopID(t *testing.T) {
	t.Parallel()

	t.Run("reads the issuer without verifying the signature", func(t *testing.T) {
		t.Parallel()

		shopID, err := signature.UnverifiedACLTokenShopID(testutil.SignACLToken(aclClaims(nil), "other-secret"))

		require.NoError(t, err)
		assert.Equal(t, aclShopID, shopID)
	})

	tests := []struct {
		name        string
		token       string
		errContains string
	}{
		{name: "missing issuer", token: aclToken(map[string]any{"iss": nil}), errContains: "issuer is empty"},
		{name: "empty issuer", token: aclToken(map[string]any{"iss": ""}), errContains: "issuer is empty"},
		{name: "issuer type", token: aclToken(map[string]any{"iss": 1}), errContains: "issuer is empty"},
		{name: "malformed", token: "invalid", errContains: "three segments"},
		{name: "payload not base64url", token: "a.!!!.c", errContains: "not base64url"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := signature.UnverifiedACLTokenShopID(tt.token)

			require.ErrorIs(t, err, signature.ErrInvalidACLToken)
			assert.ErrorContains(t, err, tt.errContains)
		})
	}
}

func TestDualVerifier_VerifyACLTokenWithFallback(t *testing.T) {
	t.Parallel()

	rotatedAt := func(ago time.Duration) *time.Time {
		at := aclNow.Add(-ago)
		return &at
	}
	currentToken := testutil.SignACLToken(aclClaims(nil), "new-secret")
	previousToken := testutil.SignACLToken(aclClaims(nil), "old-secret")
	expiredPreviousToken := testutil.SignACLToken(aclClaims(map[string]any{"exp": aclNow.Unix() - 1}), "old-secret")

	tests := []struct {
		name        string
		token       string
		rotatedAt   *time.Time
		errContains string
	}{
		{name: "current secret", token: currentToken, rotatedAt: rotatedAt(time.Second)},
		{name: "previous secret inside the window", token: previousToken, rotatedAt: rotatedAt(59 * time.Second)},
		{name: "previous secret at the end of the window", token: previousToken, rotatedAt: rotatedAt(60 * time.Second), errContains: "signature mismatch"},
		{name: "previous secret after the window", token: previousToken, rotatedAt: rotatedAt(10 * time.Minute), errContains: "signature mismatch"},
		{name: "previous secret without rotation time", token: previousToken, errContains: "signature mismatch"},
		{name: "expired token of the previous secret", token: expiredPreviousToken, rotatedAt: rotatedAt(time.Second), errContains: "signature mismatch"},
		{name: "unknown secret inside the window", token: aclToken(nil), rotatedAt: rotatedAt(time.Second), errContains: "signature mismatch"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dual := signature.NewDualVerifier(signature.NewVerifier(), 0)
			token, err := dual.VerifyACLTokenWithFallback(tt.token, &signature.ShopState{
				ShopSecret:         "new-secret",
				PreviousShopSecret: "old-secret",
				SecretsRotatedAt:   tt.rotatedAt,
			}, aclShopID, aclAppName, aclNow)

			if tt.errContains == "" {
				require.NoError(t, err)
				assert.Equal(t, "user-1", token.UserID)
				return
			}
			require.ErrorIs(t, err, signature.ErrInvalidACLToken)
			assert.ErrorContains(t, err, tt.errContains)
		})
	}
}

func TestDualVerifier_VerifyACLTokenWithFallback_NoPreviousSecret(t *testing.T) {
	t.Parallel()

	rotatedAt := aclNow.Add(-time.Second)
	dual := signature.NewDualVerifier(signature.NewVerifier(), 0)

	_, err := dual.VerifyACLTokenWithFallback(testutil.SignACLToken(aclClaims(nil), ""), &signature.ShopState{
		ShopSecret:       "new-secret",
		SecretsRotatedAt: &rotatedAt,
	}, aclShopID, aclAppName, aclNow)

	require.ErrorIs(t, err, signature.ErrInvalidACLToken)
	assert.ErrorContains(t, err, "signature mismatch")
}
