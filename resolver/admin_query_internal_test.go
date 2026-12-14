package resolver

import (
	"net/url"
	"testing"

	"github.com/shopware/sdk-go/sdkerrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLaunchQueryPreservesEncodedValuesAndOrder(t *testing.T) {
	const fields = "shop-id=demo&view=My%20orders&filter=open&filter=recent"
	const signature = "shopware-shop-signature=placeholder"
	for _, raw := range []string{
		signature + "&" + fields,
		"shop-id=demo&" + signature + "&view=My%20orders&filter=open&filter=recent",
		fields + "&" + signature,
	} {
		values, signed, err := parseLaunchQuery(raw)
		require.NoError(t, err)
		assert.Equal(t, fields, signed)
		assert.Equal(t, "My orders", values.Get("view"))
		assert.Equal(t, []string{"open", "recent"}, values["filter"])
	}
}

func TestLaunchQueryRequiresOneOfEachProtocolField(t *testing.T) {
	for _, field := range []string{"shop-id", "shop-url", QueryParamTimestamp, signatureParam, versionParam, adminIDParam} {
		t.Run(field, func(t *testing.T) {
			values := url.Values{"shop-id": {"demo"}, signatureParam: {"placeholder"}}
			values[field] = []string{"one", "two"}
			_, _, err := parseLaunchQuery(values.Encode())
			require.ErrorIs(t, err, sdkerrors.ErrInvalidRequest)
		})
	}
}

func TestLaunchQueryRequiresCoreSignatureSpelling(t *testing.T) {
	_, _, err := parseLaunchQuery("shop-id=demo&shopware%2Dshop-signature=placeholder")
	require.ErrorIs(t, err, sdkerrors.ErrInvalidRequest)
}
