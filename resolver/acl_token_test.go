package resolver_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shopware/sdk-go/internal/testutil"
	"github.com/shopware/sdk-go/sdkerrors"
	"github.com/shopware/sdk-go/signature"
	"github.com/shopware/sdk-go/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const aclAppName = "MyApp"

func newACLTokenRequest(token string) *http.Request {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/products", nil)
	if token != "" {
		req.Header.Set(signature.ACLTokenHeader, token)
	}

	return req
}

func signedACLToken(shop *store.Shop, secret string) string {
	return testutil.SignACLToken(testutil.NewACLTokenClaims(shop.ShopID, aclAppName, time.Now()), secret)
}

func TestResolveFromACLToken_Success(t *testing.T) {
	t.Parallel()

	r, shopStore := newTestResolver(t)
	shop := testutil.NewTestShop()
	require.NoError(t, shopStore.UpdateShop(context.Background(), shop))

	resolved, token, err := r.ResolveFromACLToken(
		context.Background(), newACLTokenRequest(signedACLToken(shop, shop.ShopSecret)), aclAppName,
	)

	require.NoError(t, err)
	assert.Equal(t, shop.ShopID, resolved.ShopID)
	assert.Equal(t, shop.ShopID, token.ShopID)
	assert.Equal(t, "user-1", token.UserID)
	assert.True(t, token.HasPermission("product:read"))
}

func TestResolveFromACLToken_SecretRotation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		rotatedAt time.Duration
		wantErr   bool
	}{
		{name: "previous secret inside the grace window", rotatedAt: 10 * time.Second},
		{name: "previous secret after the grace window", rotatedAt: 2 * time.Minute, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, shopStore := newTestResolver(t)
			rotatedAt := time.Now().Add(-tt.rotatedAt)
			shop := testutil.NewTestShop(testutil.WithShopSecret("new-secret"))
			shop.PreviousShopSecret = "old-secret"
			shop.SecretsRotatedAt = &rotatedAt
			require.NoError(t, shopStore.UpdateShop(context.Background(), shop))

			_, token, err := r.ResolveFromACLToken(
				context.Background(), newACLTokenRequest(signedACLToken(shop, "old-secret")), aclAppName,
			)

			if tt.wantErr {
				testutil.AssertSDKError(t, err, sdkerrors.TypeInvalidACLToken)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, shop.ShopID, token.ShopID)
		})
	}
}

func TestResolveFromACLToken_ErrorPaths(t *testing.T) {
	t.Parallel()

	shop := testutil.NewTestShop()
	expired := testutil.NewACLTokenClaims(shop.ShopID, aclAppName, time.Now().Add(-10*time.Minute))

	tests := []struct {
		name     string
		token    string
		shop     *store.Shop
		appName  string
		wantType string
		wantCode int
		wantIs   error
	}{
		{
			name:     "missing header",
			shop:     shop,
			wantType: sdkerrors.TypeMissingACLToken,
			wantCode: http.StatusUnauthorized,
			wantIs:   sdkerrors.ErrMissingACLToken,
		},
		{
			name:     "malformed token",
			token:    "not-a-token",
			shop:     shop,
			wantType: sdkerrors.TypeInvalidACLToken,
			wantCode: http.StatusUnauthorized,
			wantIs:   sdkerrors.ErrInvalidACLToken,
		},
		{
			name:     "unknown shop",
			token:    signedACLToken(shop, shop.ShopSecret),
			wantType: sdkerrors.TypeShopNotFound,
			wantCode: http.StatusNotFound,
			wantIs:   sdkerrors.ErrShopNotFound,
		},
		{
			name:     "wrong secret",
			token:    signedACLToken(shop, "other-secret"),
			shop:     shop,
			wantType: sdkerrors.TypeInvalidACLToken,
			wantCode: http.StatusUnauthorized,
			wantIs:   signature.ErrInvalidACLToken,
		},
		{
			name:     "expired token",
			token:    testutil.SignACLToken(expired, shop.ShopSecret),
			shop:     shop,
			wantType: sdkerrors.TypeInvalidACLToken,
			wantCode: http.StatusUnauthorized,
			wantIs:   sdkerrors.ErrInvalidACLToken,
		},
		{
			name:     "token of another app",
			token:    signedACLToken(shop, shop.ShopSecret),
			shop:     shop,
			appName:  "OtherApp",
			wantType: sdkerrors.TypeInvalidACLToken,
			wantCode: http.StatusUnauthorized,
			wantIs:   sdkerrors.ErrInvalidACLToken,
		},
		{
			name:     "inactive shop",
			token:    signedACLToken(shop, shop.ShopSecret),
			shop:     testutil.NewTestShop(testutil.WithShopActive(false)),
			wantType: sdkerrors.TypeShopNotActive,
			wantCode: http.StatusForbidden,
			wantIs:   sdkerrors.ErrShopNotActive,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, shopStore := newTestResolver(t)
			if tt.shop != nil {
				require.NoError(t, shopStore.UpdateShop(context.Background(), tt.shop))
			}
			appName := aclAppName
			if tt.appName != "" {
				appName = tt.appName
			}

			resolved, token, err := r.ResolveFromACLToken(context.Background(), newACLTokenRequest(tt.token), appName)

			assert.Nil(t, resolved)
			assert.Nil(t, token)
			sdkErr := testutil.AssertSDKError(t, err, tt.wantType)
			assert.Equal(t, tt.wantCode, sdkErr.Code)
			assert.ErrorIs(t, err, tt.wantIs)
		})
	}
}

func TestResolveFromACLToken_StorageError(t *testing.T) {
	t.Parallel()

	shop := testutil.NewTestShop()
	r := newResolverForStore(t, testutil.NewFailingStore(errors.New("connection refused")))

	_, _, err := r.ResolveFromACLToken(
		context.Background(), newACLTokenRequest(signedACLToken(shop, shop.ShopSecret)), aclAppName,
	)

	testutil.AssertSDKError(t, err, sdkerrors.TypeStorageError)
}
