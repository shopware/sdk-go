// Package dal builds search requests for the Shopware Admin API and reads
// aggregation results. DAL is the data abstraction layer of Shopware, which
// answers /api/search/{entity}.
//
// The package only builds and reads JSON. Send a Criteria as the body of a
// request with the adminapi client:
//
//	criteria := dal.NewCriteria().
//		SetLimit(25).
//		AddFilter(
//			dal.Equals("active", true),
//			dal.Range("stock", dal.RangeParams{GTE: 1}),
//		).
//		AddSorting(dal.Sort("createdAt", dal.DESC)).
//		AddAssociation("manufacturer").
//		AddAggregation(dal.AvgAggregation("avg-stock", "stock"))
//
//	resp, err := client.Post(ctx, "/search/product", criteria)
//
// Read the aggregations of the response with AggregationResults:
//
//	var result struct {
//		Data         []Product              `json:"data"`
//		Aggregations dal.AggregationResults `json:"aggregations"`
//	}
//	err = resp.JSON(&result)
//	stock, err := result.Aggregations.GetAvg("avg-stock")
//
// # Errors
//
// Shopware does not report every mistake. A group without filters, for
// example, is no condition at all, so the search returns every record. The
// package refuses such a criteria: encoding it fails, the client returns that
// error and sends no request. The error names the place, for example
//
//	dal: /filter/1/queries/0: equalsAny filter on "id" without values
//
// Mistakes that Shopware reports itself, such as an unknown field or a limit
// above the maximum of the shop, are returned as *adminapi.APIError.
//
// # Dates
//
// Shopware stores dates in UTC and does not convert the dates of a filter. Pass
// a time.Time to Equals or Range: the package converts it to UTC and to the
// format Shopware uses. A string is sent as it is. For a field without a time,
// such as the orderDate of an order, pass a string like "2026-05-01": midnight
// in another time zone is a different day in UTC.
//
// # What the package does not know
//
// Filters, sortings and aggregations can only be created with the functions of
// this package. For a type that is missing here, send your own body with
// client.Post, for example a map[string]any.
//
// The package supports Shopware 6.6.0.0 and newer. Newer features name the
// version they need.
package dal
