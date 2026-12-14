package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shopware/sdk-go/app"
	"github.com/shopware/sdk-go/examples/admin-extension/auth"
	"github.com/shopware/sdk-go/internal/testutil"
	"github.com/shopware/sdk-go/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShopTokenOnDevelopmentBuild(t *testing.T) {
	shop := testutil.NewTestShop()
	shops := store.NewInMemoryStore()
	require.NoError(t, shops.UpdateShop(t.Context(), shop))
	sdk, err := app.New(app.Config{
		AppName: "AdminExtensionApp", AppSecret: "test-secret-1234567890",
		ConfirmationURL: "https://app.example.test/confirm", ShopStore: shops,
	})
	require.NoError(t, err)
	manager, err := auth.NewTokenManager(strings.Repeat("x", auth.MinSecretLength))
	require.NoError(t, err)
	router := setupRouter(sdk, manager, slog.New(slog.DiscardHandler))
	params := "shop-id=" + shop.ShopID + "&sw-version=6.7.9999999-dev&sw-user-id=11223344556677889900aabbccddeeff"
	req := testutil.NewSignedQueryRequestAt("/api/auth/token", params, shop.ShopSecret, time.Now())
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	require.Equal(t, http.StatusOK, response.Code)
	var body struct{ Token string }
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	session, err := manager.Validate(body.Token)
	require.NoError(t, err)
	assert.Equal(t, shop.ShopID, session.ShopID)
}
