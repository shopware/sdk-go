package gin_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	ginintegration "github.com/shopware/sdk-go/integrations/gin"
	"github.com/shopware/sdk-go/integrations/gin/internal/testutil"
	"github.com/shopware/sdk-go/resolver"
	"github.com/shopware/sdk-go/sdkerrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdminLaunchMiddleware(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		name := "configured policy"
		if explicit {
			name = "route policy"
		}
		t.Run(name, func(t *testing.T) {
			sdk := createTestApp(t)
			shop := testutil.NewTestShop()
			require.NoError(t, sdk.Store().UpdateShop(t.Context(), shop))
			log := slog.New(slog.DiscardHandler)
			middleware := ginintegration.GetRequestVerifier(sdk, log)
			if explicit {
				middleware = ginintegration.GetRequestVerifierWithPolicy(sdk, log, resolver.DefaultQueryPolicy())
			}
			router := gin.New()
			var seen []string
			router.GET("/custom", middleware, func(c *gin.Context) {
				launch, ok := ginintegration.GetAdminLaunch(c)
				require.True(t, ok)
				resolved, ok := ginintegration.GetShop(c)
				require.True(t, ok)
				require.Same(t, resolved, launch.Shop)
				user, err := launch.AdminUserID()
				require.NoError(t, err)
				seen = append(seen, user)
				c.Status(http.StatusNoContent)
			})
			users := []string{"11223344556677889900aabbccddeeff", "ffeeddccbbaa00998877665544332211", ""}
			versions := []string{"6.8.0.0", "6.9.0.0", "6.7.8.0"}
			for i, user := range users {
				query := "shop-id=" + shop.ShopID + "&sw-version=" + versions[i] + "&sw-user-id=" + user
				res := doSignedGet(router, testutil.SignedQuery(query, shop.ShopSecret))
				require.Equal(t, http.StatusNoContent, res.Code)
			}
			for _, version := range []string{"6.7.7.1", "6.7.9999999-dev"} {
				params := "shop-id=" + shop.ShopID + "&sw-version=" + version + "&sw-user-id=" + users[0]
				res := doSignedGet(router, testutil.SignedQuery(params, shop.ShopSecret))
				require.Equal(t, http.StatusUnauthorized, res.Code)
				assertErrorType(t, res.Body.Bytes(), sdkerrors.TypeVerificationFailed)
			}

			// SignedQuery supplies the timestamp for this request.
			repeated := "shop-id=" + shop.ShopID + "&timestamp=1234"
			res := doSignedGet(router, testutil.SignedQuery(repeated, shop.ShopSecret))
			require.Equal(t, http.StatusBadRequest, res.Code)
			assertErrorType(t, res.Body.Bytes(), sdkerrors.TypeInvalidRequest)
			assert.Equal(t, users, seen)
		})
	}
}

func TestAdminLaunchMiddlewareShopAndAdministratorPages(t *testing.T) {
	sdk := createTestApp(t)
	shop := testutil.NewTestShop()
	require.NoError(t, sdk.Store().UpdateShop(t.Context(), shop))
	router := gin.New()
	pages := router.Group("/admin", ginintegration.AdminLaunchMiddleware(sdk, slog.New(slog.DiscardHandler)))
	pages.GET("/shop", func(c *gin.Context) {
		resolved, ok := ginintegration.GetShop(c)
		require.True(t, ok)
		c.String(http.StatusOK, resolved.ShopID)
	})
	pages.GET("/me", func(c *gin.Context) {
		launch, ok := ginintegration.GetAdminLaunch(c)
		require.True(t, ok)
		id, err := launch.AdminUserID()
		if err != nil || id == "" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.String(http.StatusOK, id)
	})

	const adminID = "11223344556677889900aabbccddeeff"
	for _, tc := range []struct {
		version string
		id      string
		adminOK bool
	}{
		{"6.8.0.0", adminID, true},
		{"6.9.0.0", adminID, true},
		{"6.7.9999999-dev", adminID, false},
		{"6.7.9999999.9999999-dev", adminID, false},
		{"6.7.7.1", "", false},
		{"6.9.0.0", "", false},
	} {
		t.Run(tc.version+"/"+tc.id, func(t *testing.T) {
			params := "shop-id=" + shop.ShopID + "&sw-version=" + tc.version
			if tc.id != "" {
				params += "&sw-user-id=" + tc.id
			}
			query := testutil.SignedQuery(params, shop.ShopSecret)
			shopPage := httptest.NewRecorder()
			router.ServeHTTP(shopPage, httptest.NewRequest(http.MethodGet, "/admin/shop?"+query, nil))
			require.Equal(t, http.StatusOK, shopPage.Code)
			assert.Equal(t, shop.ShopID, shopPage.Body.String())
			adminPage := httptest.NewRecorder()
			router.ServeHTTP(adminPage, httptest.NewRequest(http.MethodGet, "/admin/me?"+query, nil))
			if tc.adminOK {
				require.Equal(t, http.StatusOK, adminPage.Code)
				assert.Equal(t, tc.id, adminPage.Body.String())
			} else {
				assert.Equal(t, http.StatusUnauthorized, adminPage.Code)
			}
		})
	}
}

func TestAdminLaunchMiddlewareRequiresAnActiveShop(t *testing.T) {
	sdk := createTestApp(t)
	router, shop := newPolicyRouter(t, ginintegration.AdminLaunchMiddleware(sdk, slog.New(slog.DiscardHandler)),
		sdk, testutil.WithShopActive(false))
	query := testutil.SignedQuery("shop-id="+shop.ShopID+"&sw-version=6.7.9999999-dev", shop.ShopSecret)
	response := doSignedGet(router, query)
	require.Equal(t, http.StatusForbidden, response.Code)
	assertErrorType(t, response.Body.Bytes(), sdkerrors.TypeShopNotActive)
}

// TestAdminLaunchMiddlewareRejectsReinterpretedQuery keeps a valid signature while
// rewriting the query so a plain parser reads a forged administrator. Both
// middlewares must answer 401 before a handler sees the request.
func TestAdminLaunchMiddlewareRejectsReinterpretedQuery(t *testing.T) {
	const (
		realID   = "11111111111111111111111111111111"
		forgedID = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	)
	sdk := createTestApp(t)
	shop := testutil.NewTestShop()
	require.NoError(t, sdk.Store().UpdateShop(t.Context(), shop))
	log := slog.New(slog.DiscardHandler)

	base := "shop-id=" + shop.ShopID + "&sw-version=6.7.8.0&sw-user-language=en-GB"
	withAdmin := testutil.SignedQuery(base+"&sw-user-id="+realID, shop.ShopSecret)
	vectors := map[string]string{
		"percent-encoded key": testutil.SignedQuery(base, shop.ShopSecret) + "&sw%2Duser%2Did=" + forgedID,
		"folded administrator": strings.Replace(withAdmin, "&sw-user-id="+realID, "%26sw-user-id%3D"+realID, 1) +
			"&sw%2Duser%2Did=" + forgedID,
	}
	middlewares := map[string]gin.HandlerFunc{
		"GetRequestVerifier":    ginintegration.GetRequestVerifier(sdk, log),
		"AdminLaunchMiddleware": ginintegration.AdminLaunchMiddleware(sdk, log),
	}

	for middlewareName, middleware := range middlewares {
		router := gin.New()
		router.GET("/custom", middleware, func(c *gin.Context) { c.Status(http.StatusNoContent) })
		for vectorName, query := range vectors {
			t.Run(middlewareName+"/"+vectorName, func(t *testing.T) {
				parsed, err := url.ParseQuery(query)
				require.NoError(t, err)
				require.Equal(t, forgedID, parsed.Get("sw-user-id"))

				res := doSignedGet(router, query)
				require.Equal(t, http.StatusUnauthorized, res.Code)
				assertErrorType(t, res.Body.Bytes(), sdkerrors.TypeInvalidSignature)
			})
		}
		t.Run(middlewareName+"/untampered", func(t *testing.T) {
			assert.Equal(t, http.StatusNoContent, doSignedGet(router, withAdmin).Code)
		})
	}
}
