package resolver

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/shopware/sdk-go/sdkerrors"
	"github.com/shopware/sdk-go/store"
)

const (
	signatureParam = "shopware-shop-signature"
	adminIDParam   = "sw-user-id"
	versionParam   = "sw-version"
)

var shopwareUserID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// AdminLaunch contains the verified shop and signer version for one signed GET.
// Administrator identity is request-scoped. Read it through AdminUserID.
type AdminLaunch struct {
	Shop            *store.Shop `json:"-"`
	ShopwareVersion string
	adminID         string
	unverifiedAdmin bool
}

// AdminUserID returns the server-derived administrator ID. An absent claim
// returns an empty string and nil. A claim the signer cannot vouch for returns
// an empty string and an error; the verified shop is still usable on its own.
func (l *AdminLaunch) AdminUserID() (string, error) {
	if l.unverifiedAdmin {
		return "", sdkerrors.NewVerificationFailed("Shopware signer cannot verify the administrator identity")
	}
	return l.adminID, nil
}

// ResolveAdminLaunch verifies a signed GET with the configured query policy.
// A shop-only handler can consume Shop directly. An administrator-bound handler
// must use AdminUserID and require a nonempty ID before acting for that person.
func (r *Resolver) ResolveAdminLaunch(ctx context.Context, req *http.Request) (*AdminLaunch, error) {
	return r.ResolveAdminLaunchWithPolicy(ctx, req, r.queryPolicy)
}

// ResolveAdminLaunchWithPolicy applies the given freshness and shop-state policy.
func (r *Resolver) ResolveAdminLaunchWithPolicy(ctx context.Context, req *http.Request, policy QueryPolicy) (*AdminLaunch, error) {
	fields, payload, err := parseLaunchQuery(req.URL.RawQuery)
	if err != nil {
		return nil, err
	}
	shop, err := r.verifyQueryShop(ctx, fields, payload, policy.withDefaults())
	if err != nil {
		return nil, err
	}

	launch := &AdminLaunch{Shop: shop, ShopwareVersion: fields.Get(versionParam)}
	id := fields.Get(adminIDParam)
	if id == "" {
		return launch, nil
	}
	if !hasServerDerivedAdminID(launch.ShopwareVersion) {
		launch.unverifiedAdmin = true
		return launch, nil
	}
	if !shopwareUserID.MatchString(id) {
		return nil, sdkerrors.NewInvalidRequest("invalid Shopware administrator ID")
	}
	launch.adminID = id
	return launch, nil
}

// Core QuerySigner signs the encoded URI query before adding the signature.
// Keep the remaining fields byte-for-byte and use Go's query parser for values.
func parseLaunchQuery(raw string) (url.Values, string, error) {
	fields, err := url.ParseQuery(raw)
	if err != nil {
		return nil, "", sdkerrors.NewInvalidRequest("malformed signed query")
	}
	for _, name := range []string{"shop-id", "shop-url", QueryParamTimestamp, signatureParam, versionParam, adminIDParam} {
		if len(fields[name]) > 1 {
			return nil, "", sdkerrors.NewInvalidRequest("conflicting signed query parameters")
		}
	}
	if fields.Get("shop-id") == "" {
		return nil, "", sdkerrors.NewMissingShopID()
	}
	if fields.Get(signatureParam) == "" {
		return nil, "", sdkerrors.NewMissingSignature()
	}

	parts := strings.Split(raw, "&")
	for i, part := range parts {
		if strings.HasPrefix(part, signatureParam+"=") {
			return fields, strings.Join(slices.Delete(parts, i, i+1), "&"), nil
		}
	}
	return nil, "", sdkerrors.NewInvalidRequest("invalid query signature field")
}

// Core 6.7.8.0 introduced the server-derived administrator ID. Later stable
// 6.x releases inherit that contract. Development builds on either side of
// the change can report the same version.
func hasServerDerivedAdminID(version string) bool {
	const versionParts = 4
	const firstMinor, firstRelease = 7, 8
	parts := strings.SplitN(version, ".", versionParts)
	if len(parts) != versionParts || parts[0] != "6" {
		return false
	}
	var numbers [3]uint64
	for i, part := range parts[1:] {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return false
		}
		numbers[i] = n
	}
	minor, release := numbers[0], numbers[1]
	return minor > firstMinor || (minor == firstMinor && release >= firstRelease)
}
