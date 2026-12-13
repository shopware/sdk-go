package resolver_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shopware/sdk-go/internal/testutil"
	"github.com/shopware/sdk-go/resolver"
	"github.com/shopware/sdk-go/sdkerrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These ordinary launches were produced by Core's QuerySigner at the tagged
// versions, with the SDK's test shop and an AdminApiSource. Keep the PHP
// signatures as fixtures independent of the Go verifier.
func TestCoreAdminLaunches(t *testing.T) {
	var fixtures []struct {
		Version     string `json:"version"`
		AdminUserID string `json:"adminUserID"`
		Query       string `json:"query"`
	}
	data, readErr := os.ReadFile("testdata/admin_launches.json")
	require.NoError(t, readErr)
	require.NoError(t, json.Unmarshal(data, &fixtures))
	require.Len(t, fixtures, 2)

	r, shops := newTestResolver(t)
	shop := testutil.NewTestShop()
	require.NoError(t, shops.UpdateShop(t.Context(), shop))
	// Fixture timestamps belong to their original PHP signatures.
	policy := resolver.QueryPolicy{Timestamp: resolver.TimestampIgnore}
	for _, fixture := range fixtures {
		t.Run(fixture.Version, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/module?"+fixture.Query, nil)
			resolved, err := r.ResolveFromQueryWithPolicy(t.Context(), req, policy)
			require.NoError(t, err)
			assert.Equal(t, shop.ShopID, resolved.ShopID)

			launch, err := r.ResolveAdminLaunchWithPolicy(t.Context(), req, policy)
			require.NoError(t, err)
			assert.Equal(t, fixture.Version, launch.ShopwareVersion)
			id, err := launch.AdminUserID()
			require.NoError(t, err)
			assert.Equal(t, fixture.AdminUserID, id)
		})
	}
}

func TestAdminLaunchSignerContract(t *testing.T) {
	r, shops := newTestResolver(t)
	shop := testutil.NewTestShop()
	require.NoError(t, shops.UpdateShop(t.Context(), shop))
	const userID = "11223344556677889900aabbccddeeff"
	tests := []struct {
		name       string
		version    string
		claim      string
		wantID     string
		unverified bool
	}{
		{name: "current administrator", version: "6.7.12.1", claim: userID, wantID: userID},
		{name: "first supported release", version: "6.7.8.0", claim: userID, wantID: userID},
		{name: "next minor", version: "6.8.0.0", claim: userID, wantID: userID},
		{name: "later minor", version: "6.9.1.2", claim: userID, wantID: userID},
		{name: "double digit minor", version: "6.10.0.0", claim: userID, wantID: userID},
		{name: "current shop only", version: "6.7.12.1"},
		{name: "older shop only", version: "6.7.7.1"},
		{name: "older signer with claim", version: "6.7.7.1", claim: userID, unverified: true},
		{name: "unknown signer", version: "7.0.0.0", claim: userID, unverified: true},
		{name: "prerelease", version: "6.7.8.0-rc1", claim: userID, unverified: true},
		{name: "Core development fallback", version: "6.7.9999999-dev", claim: userID, unverified: true},
		{name: "development build", version: "6.7.9999999.9999999-dev", claim: userID, unverified: true},
		{name: "later development build", version: "6.8.0.0-dev", claim: userID, unverified: true},
		{name: "noncanonical version", version: "6.7.08.0", claim: userID, unverified: true},
		{name: "missing signer", claim: userID, unverified: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			query := "shop-id=" + shop.ShopID + "&sw-version=" + tc.version + "&sw-user-id=" + tc.claim
			req := testutil.NewSignedQueryRequestAt("http://app.example.test/", query, shop.ShopSecret, time.Now())
			launch, err := r.ResolveAdminLaunch(t.Context(), req)
			require.NoError(t, err)
			assert.Equal(t, shop.ShopID, launch.Shop.ShopID)
			id, claimErr := launch.AdminUserID()
			assert.Equal(t, tc.wantID, id)
			resolved, strictErr := r.ResolveFromQuery(t.Context(), req)
			if tc.unverified {
				require.ErrorIs(t, claimErr, sdkerrors.ErrVerificationFailed)
				require.ErrorIs(t, strictErr, sdkerrors.ErrVerificationFailed)
				assert.Nil(t, resolved)
			} else {
				require.NoError(t, claimErr)
				require.NoError(t, strictErr)
				assert.Equal(t, shop.ShopID, resolved.ShopID)
			}
		})
	}
}

func TestAdminLaunchRequiresStoredSigningSecret(t *testing.T) {
	r, shops := newTestResolver(t)
	shop := testutil.NewTestShop()
	req := testutil.NewSignedQueryRequestAt("http://app.example.test/", "shop-id="+shop.ShopID, shop.ShopSecret, time.Now())
	shop.ShopSecret = ""
	require.NoError(t, shops.UpdateShop(t.Context(), shop))

	launch, err := r.ResolveAdminLaunch(t.Context(), req)
	require.ErrorIs(t, err, sdkerrors.ErrVerificationFailed)
	assert.Nil(t, launch)
}

func TestAdminLaunchRejectsInvalidUserID(t *testing.T) {
	r, shops := newTestResolver(t)
	shop := testutil.NewTestShop()
	require.NoError(t, shops.UpdateShop(t.Context(), shop))
	req := testutil.NewSignedQueryRequestAt("http://app.example.test/", "shop-id="+shop.ShopID+
		"&sw-version=6.7.8.0&sw-user-id=unknown", shop.ShopSecret, time.Now())
	launch, err := r.ResolveAdminLaunch(t.Context(), req)
	require.ErrorIs(t, err, sdkerrors.ErrInvalidRequest)
	assert.Nil(t, launch)
}

// TestAdminLaunchRejectsReinterpretedQuery covers a signed launch whose query is
// rewritten so that the signed bytes and the parsed fields disagree. Each tamper
// keeps the original signature and leaves the parser reading a different
// administrator. Verification must use the exact signed bytes and reject it.
func TestAdminLaunchRejectsReinterpretedQuery(t *testing.T) {
	t.Parallel()

	const (
		realID   = "11111111111111111111111111111111"
		forgedID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	)
	tests := []struct {
		name   string
		realID string
		tamper func(raw string) string
	}{
		{
			name: "percent-encoded key adds an unsigned administrator",
			tamper: func(raw string) string {
				return raw + "&sw%2Duser%2Did=" + forgedID
			},
		},
		{
			name:   "signed administrator folded into the previous value",
			realID: realID,
			tamper: func(raw string) string {
				folded := strings.Replace(raw, "&sw-user-id="+realID, "%26sw-user-id%3D"+realID, 1)
				return folded + "&sw%2Duser%2Did=" + forgedID
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, shops := newTestResolver(t)
			shop := testutil.NewTestShop()
			require.NoError(t, shops.UpdateShop(t.Context(), shop))

			query := "shop-id=" + shop.ShopID + "&sw-version=6.7.8.0&sw-user-language=en-GB"
			if tt.realID != "" {
				query += "&sw-user-id=" + tt.realID
			}
			signed := testutil.NewSignedQueryRequestAt("http://app.example.test/", query, shop.ShopSecret, time.Now())

			// Control: the untouched launch verifies and yields the signed administrator.
			launch, err := r.ResolveAdminLaunch(t.Context(), signed)
			require.NoError(t, err)
			id, err := launch.AdminUserID()
			require.NoError(t, err)
			require.Equal(t, tt.realID, id)

			tampered := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
				"http://app.example.test/?"+tt.tamper(signed.URL.RawQuery), nil)
			// The tamper is meaningful only if a plain parser now reads the forged ID.
			require.Equal(t, forgedID, tampered.URL.Query().Get("sw-user-id"))

			launch, err = r.ResolveAdminLaunch(t.Context(), tampered)
			require.ErrorIs(t, err, sdkerrors.ErrInvalidSignature)
			assert.Nil(t, launch)

			resolved, err := r.ResolveFromQuery(t.Context(), tampered)
			require.ErrorIs(t, err, sdkerrors.ErrInvalidSignature)
			assert.Nil(t, resolved)
		})
	}
}
