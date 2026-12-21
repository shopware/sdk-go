package gin_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	ginintegration "github.com/shopware/sdk-go/integrations/gin"
	"github.com/shopware/sdk-go/integrations/gin/internal/testutil"
	"github.com/shopware/sdk-go/sdkerrors"
	"github.com/shopware/sdk-go/signature"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func performACLTokenRequest(t *testing.T, router *gin.Engine, token string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/products", nil)
	if token != "" {
		req.Header.Set(signature.ACLTokenHeader, token)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	return w
}

func TestACLTokenVerifier(t *testing.T) {
	t.Parallel()

	testApp := createTestApp(t)
	shop := testutil.NewTestShop()
	require.NoError(t, testApp.Store().UpdateShop(context.Background(), shop))

	router := gin.New()
	router.GET("/api/products", ginintegration.ACLTokenVerifier(testApp, slog.New(slog.DiscardHandler)), func(c *gin.Context) {
		resolved, hasShop := ginintegration.GetShop(c)
		token, hasToken := ginintegration.GetACLToken(c)
		if !hasShop || !hasToken {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.JSON(http.StatusOK, gin.H{"shopId": resolved.ShopID, "userId": token.UserID, "permissions": token.Permissions})
	})

	validClaims := testutil.NewACLTokenClaims(shop.ShopID, "TestApp", time.Now())
	otherAppClaims := testutil.NewACLTokenClaims(shop.ShopID, "OtherApp", time.Now())
	unknownShopClaims := testutil.NewACLTokenClaims("unknown-shop", "TestApp", time.Now())

	t.Run("valid token", func(t *testing.T) {
		t.Parallel()

		w := performACLTokenRequest(t, router, testutil.SignACLToken(validClaims, shop.ShopSecret))

		require.Equal(t, http.StatusOK, w.Code)
		assert.JSONEq(t,
			`{"shopId":"test-shop-123","userId":"user-1","permissions":["product:read","sales_channel:read"]}`,
			w.Body.String(),
		)
	})

	tests := []struct {
		name     string
		token    string
		wantCode int
		wantType string
	}{
		{name: "missing header", wantCode: http.StatusUnauthorized, wantType: sdkerrors.TypeMissingACLToken},
		{
			name:     "unknown shop",
			token:    testutil.SignACLToken(unknownShopClaims, shop.ShopSecret),
			wantCode: http.StatusNotFound,
			wantType: sdkerrors.TypeShopNotFound,
		},
		{
			name:     "wrong secret",
			token:    testutil.SignACLToken(validClaims, "other-secret"),
			wantCode: http.StatusUnauthorized,
			wantType: sdkerrors.TypeInvalidACLToken,
		},
		{
			name:     "token of another app",
			token:    testutil.SignACLToken(otherAppClaims, shop.ShopSecret),
			wantCode: http.StatusUnauthorized,
			wantType: sdkerrors.TypeInvalidACLToken,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := performACLTokenRequest(t, router, tt.token)

			require.Equal(t, tt.wantCode, w.Code)
			var body struct {
				Type string `json:"type"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tt.wantType, body.Type)
		})
	}
}

func TestGetACLToken_WithoutMiddleware(t *testing.T) {
	t.Parallel()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	token, ok := ginintegration.GetACLToken(c)

	assert.Nil(t, token)
	assert.False(t, ok)
}
