// Package gin provides one-line Shopware app integration for the Gin web framework.
//
// This package automatically configures all required Shopware endpoints including
// registration, confirmation, lifecycle webhooks, signature verification, and CORS.
//
// # Quick Setup
//
//	import ginintegration "github.com/shopware/sdk-go/integrations/gin"
//
//	router := gin.Default()
//	err := ginintegration.Configure(router, ginintegration.Config{
//	    AppName:         "MyApp",
//	    AppSecret:       "your-app-secret",
//	    ConfirmationURL: "https://myapp.com/register/confirm",
//	    ShopStore:       store.NewInMemoryStore(),
//	    Logger:          slog.New(slog.NewJSONHandler(os.Stdout, nil)),
//	    EnableCORS:      true,
//	})
//
// # Automatically Configured Routes
//
//   - GET  /app/register           - Registration endpoint
//   - POST /app/register/confirm   - Confirmation endpoint
//   - POST /app/activate           - App activation webhook
//   - POST /app/deactivate         - App deactivation webhook
//   - POST /app/delete             - App deletion webhook
//
// BasePath defaults to "/app". RegistrationBasePath can be used to place
// registration endpoints on a separate base path.
//
// # Custom Webhook Handlers
//
// Use the same App instance for Configure and for the middleware on custom routes.
//
//	router.POST("/app/webhook/product", ginintegration.WebhookMiddleware(sdk, logger), handleProduct)
//
// For a signed Admin page that can operate with a verified shop alone, use
// AdminLaunchMiddleware. A handler that needs the administrator can obtain the
// request's launch with GetAdminLaunch and check AdminUserID before acting.
package gin
