# Gin Integration for the Shopware SDK for Go

This module connects the Shopware SDK for Go and the [Gin web framework](https://github.com/gin-gonic/gin).

## Features

- **Endpoint configuration** - Register the built-in registration and lifecycle endpoints with one call
- **Signature verification** - Attach middleware to custom webhook and signed Admin routes
- **Response signing** - Built-in lifecycle handlers and `WebhookMiddleware` sign webhook responses
- **Lifecycle webhooks** - Built-in handlers for app activation, deactivation and deletion
- **Context helpers** - Access the shop and the verified event in your handlers
- **Administration ACL token** - Middleware for requests of app iframes
- **CORS support** - Optional CORS middleware

## Installation

```bash
go get github.com/shopware/sdk-go/integrations/gin
```

## Quick Start

Set `SHOPWARE_APP_SECRET` to the secret from your app manifest. This example uses an in-memory shop store for local development.

```go
package main

import (
	"log"
	"log/slog"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/shopware/sdk-go/app"
	ginintegration "github.com/shopware/sdk-go/integrations/gin"
	"github.com/shopware/sdk-go/store"
)

func main() {
	sdk, err := app.New(app.Config{
		AppName:         "MyApp",
		AppSecret:       os.Getenv("SHOPWARE_APP_SECRET"),
		ConfirmationURL: "https://myapp.example.com/app/register/confirm",
		ShopStore:       store.NewInMemoryStore(),
	})
	if err != nil {
		log.Fatal(err)
	}

	router := gin.Default()
	logger := slog.Default()
	if err := ginintegration.Configure(router, ginintegration.Config{App: sdk, Logger: logger, EnableCORS: true}); err != nil {
		log.Fatal(err)
	}
	router.POST("/app/webhook/product", ginintegration.WebhookMiddleware(sdk, logger), func(c *gin.Context) {
		shop, hasShop := ginintegration.GetShop(c)
		event, hasEvent := ginintegration.GetVerifiedEvent(c)
		if !hasShop || !hasEvent {
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		logger.Info("Product webhook", "shop_id", shop.ShopID, "event", event.Data.Event)
		c.Status(http.StatusNoContent)
	})

	log.Fatal(router.Run(":8080"))
}
```

## Automatically Configured Endpoints

When you call `Configure()`, the following endpoints are automatically set up:

| Method | Path | Description |
|--------|------|-------------|
| GET | `/app/register` | App registration endpoint |
| POST | `/app/register/confirm` | Registration confirmation |
| POST | `/app/activate` | App activation webhook |
| POST | `/app/deactivate` | App deactivation webhook |
| POST | `/app/delete` | App deletion webhook |

By default these paths use `BasePath`. If `RegistrationBasePath` is set,
registration endpoints use that base path.

Lifecycle handlers verify the request and sign the response. Registration handlers verify their own signatures. When registering a custom route on your router, attach the middleware for that route explicitly.

## Configuration Options

### Using Individual Parameters

```go
import (
    "log/slog"
    "os"
)

log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

err := ginintegration.Configure(router, ginintegration.Config{
    AppName:         "MyApp",                                    // Required
    AppSecret:       "my-secret-min-8-chars",                   // Required (min 8 chars)
    ConfirmationURL: "https://myapp.com/app/register/confirm",  // Required
    ShopStore:       store,                                      // Required
    Logger:          log,                                        // Optional (uses no-op if not provided)
    BasePath:        "/app",                                     // Optional (default: "/app")
    RegistrationBasePath: "/internal/api/lifecycle",             // Optional (default: BasePath)
    EnableCORS:      true,                                       // Optional (default: false)
    MaxBodyBytes:    5 * 1024 * 1024,                            // Optional (default: 5 MiB; DoS guard, applied only when this integration builds the App)
})
```

### Using Pre-configured App Instance

```go
import (
    "log/slog"
    "os"

    "github.com/shopware/sdk-go/app"
)

log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

// Create App instance (the core SDK takes no logger)
sdk, err := app.New(app.Config{
    AppName:         "MyApp",
    AppSecret:       "my-secret-min-8-chars",
    ConfirmationURL: "https://myapp.com/app/register/confirm",
    ShopStore:       shopStore,
})

// Configure with App instance; logging happens in the integration
err = ginintegration.Configure(router, ginintegration.Config{
    App:    sdk,
    Logger: log,
})
```

## Adding Custom Webhooks

Pass the same SDK instance you gave to `Configure`. The middleware verifies the webhook, supplies the shop and event, and signs the response.

```go
router.POST("/app/webhook/custom", ginintegration.WebhookMiddleware(sdk, log), func(c *gin.Context) {
    // Get shop from context
    shop, exists := ginintegration.GetShop(c)
    if !exists {
        c.JSON(400, gin.H{"error": "Shop not found"})
        return
    }
    
    // Get verified event
    event, exists := ginintegration.GetVerifiedEvent(c)
    if !exists {
        c.JSON(400, gin.H{"error": "Event not found"})
        return
    }
    
    // Log with structured fields
    log.Info("Processing custom webhook",
        slog.String("shop_id", shop.ShopID),
        slog.String("event", event.Data.Event),
    )
    
    // Your webhook logic here...
    
    c.Status(204)
})
```

## Adding Action Button Handlers

For a signed action button POST, call `sdk.Resolver().ResolveFromPost(c.Request.Context(), c.Request)` and check its error before acting for the returned shop. The [response builders](../../docs/guide.md#response-builders) provide notifications and other action results.

## Verifying Requests of App Iframes

An app iframe in the Administration gets a signed token from `context.getAclToken()`
of the Meteor Admin SDK and sends it in the `x-shopware-auth` header.
`ACLTokenVerifier` verifies it against the shop secret and the app name of your SDK
config, and stores the shop and the claims in the context:

```go
router.GET("/api/products", ginintegration.ACLTokenVerifier(sdk, logger), func(c *gin.Context) {
    token, _ := ginintegration.GetACLToken(c)
    if !token.HasPermission("product:read") {
        c.AbortWithStatus(http.StatusForbidden)
        return
    }

    shop, _ := ginintegration.GetShop(c)
    // Handle the request for shop and token.UserID
})
```

A missing header answers 401 `missing_acl_token`, an unknown shop 404
`shop_not_found` and an invalid token 401 `invalid_acl_token`. These routes are
called cross-origin, so allow the `x-shopware-auth` header in the CORS setup of
your own routes.

## Context Helpers

### GetShop

Retrieves the authenticated shop from the context:

```go
func handler(c *gin.Context) {
    shop, exists := ginintegration.GetShop(c)
    if !exists {
        c.JSON(400, gin.H{"error": "Shop not found"})
        return
    }
    
    // Use shop data
    log.Info("Processing request",
        slog.String("shop_id", shop.ShopID),
        slog.String("shop_url", shop.ShopURL),
    )
}
```

### Signed Admin pages

Register `AdminLaunchMiddleware` on a page that can work with the verified shop
alone. It uses the SDK's configured query policy. A shop-only handler reads
`GetShop(c)`, including when the page opens from a development build.

```go
router.GET("/admin/overview", ginintegration.AdminLaunchMiddleware(sdk, logger), overview)
```

A handler that acts for a person must read the request's verified launch and
require a nonempty administrator ID.

```go
launch, ok := ginintegration.GetAdminLaunch(c)
if !ok {
    c.AbortWithStatus(http.StatusUnauthorized)
    return
}
userID, err := launch.AdminUserID()
if err != nil || userID == "" {
    c.AbortWithStatus(http.StatusForbidden)
    return
}
// Perform the action for userID within launch.Shop.ShopID.
```

`GetRequestVerifier` and `GetRequestVerifierWithPolicy` also populate both
context helpers. These existing entry points reject an unverified, nonempty
administrator claim before calling the handler.

### GetVerifiedEvent

Retrieves the verified webhook event:

```go
import "github.com/shopware/sdk-go/webhook"

func webhookHandler(c *gin.Context) {
    event, exists := ginintegration.GetVerifiedEvent(c)
    if !exists {
        c.JSON(400, gin.H{"error": "Event not found"})
        return
    }
    
    // Entity webhooks (e.g. product.written) carry a list of changes
    var changes []webhook.EntityChange
    if err := event.Data.UnmarshalPayload(&changes); err != nil {
        c.JSON(400, gin.H{"error": "Invalid payload"})
        return
    }
    for _, change := range changes {
        log.Info("Entity change",
            slog.String("entity", change.Entity),
            slog.String("operation", change.Operation),
        )
    }
}
```

### GetACLToken

Retrieves the verified Administration ACL token after `ACLTokenVerifier`:

```go
func handler(c *gin.Context) {
    token, exists := ginintegration.GetACLToken(c)
    if !exists {
        c.JSON(401, gin.H{"error": "Token not found"})
        return
    }

    // token.UserID, token.Permissions, token.HasPermission("order:read")
}
```

## Custom Base Paths

Change the base path for all Shopware endpoints:

```go
err := ginintegration.Configure(router, ginintegration.Config{
    AppName:   "MyApp",
    AppSecret: "my-secret-min-8-chars",
    ShopStore: store,
    BasePath:  "/shopware", // Changes all routes to /shopware/*
})
```

Use separate base paths for registration and lifecycle webhooks:

```go
err := ginintegration.Configure(router, ginintegration.Config{
    AppName:              "MyApp",
    AppSecret:            "my-secret-min-8-chars",
    ShopStore:            store,
    RegistrationBasePath: "/internal/api/lifecycle",
    BasePath:             "/api/lifecycle",
})
```

## CORS Support

Enable CORS for cross-origin requests:

```go
err := ginintegration.Configure(router, ginintegration.Config{
    AppName:    "MyApp",
    AppSecret:  "my-secret-min-8-chars",
    ShopStore:  store,
    EnableCORS: true, // Enables CORS middleware
})
```

## Error Handling

The integration automatically handles SDK errors and returns appropriate HTTP responses:

```go
import "github.com/shopware/sdk-go/sdkerrors"

// SDK errors are automatically converted to HTTP responses:
// - TypeInvalidSignature    -> 401 Unauthorized
// - TypeShopNotFound        -> 404 Not Found
// - TypeShopNotActive       -> 403 Forbidden
// - TypeTimestampExpired    -> 401 Unauthorized
// - TypeInvalidRequest      -> 400 Bad Request
// - TypeRegistrationState   -> 409 Conflict
// - TypeVerificationFailed  -> 401 Unauthorized
// - TypeInvalidPayload      -> 400 Bad Request
// - Internal errors         -> 500 Internal Server Error
```

## Logging

The integration logs through the standard library `log/slog`. Pass any `*slog.Logger`;
it depends on no third-party logging library. To use zap/zerolog/etc., wire them via
their `slog.Handler` bridge.

```go
import (
    "log/slog"
    "os"
)

// Production logging (JSON)
log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

// Development logging (text)
log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))

// No-op logger (testing / default when Logger is nil)
log := slog.New(slog.DiscardHandler)

// Use in handlers
log.Info("Processing webhook",
    slog.String("shop_id", shop.ShopID),
    slog.String("event", event.Data.Event),
)
```

## Example: Complete Application

See [`examples/gin-service/`](../../examples/gin-service/) for a complete example application.

## Testing

Run the tests from the module root:

```bash
cd integrations/gin && go test ./...
```

## Security

All security features are enabled by default:
- HMAC-SHA256 signature verification
- Constant-time signature comparison
- Replay attack protection (5-minute timestamp window)
- Automatic shop secret validation
- URL sanitization
- Request body size limit before authentication (`MaxBodyBytes`, default 5 MiB) — mitigates memory-exhaustion DoS; oversized requests are rejected with HTTP 413 and logged

## Performance

See [Benchmarks](../../docs/benchmarks.md) for the overhead of the registration and
webhook endpoints.

## License

MIT, see [LICENSE](../../LICENSE).
