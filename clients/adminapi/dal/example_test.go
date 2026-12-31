package dal_test

import (
	"encoding/json"
	"fmt"

	"github.com/shopware/sdk-go/clients/adminapi/dal"
)

// Describe a search and send it as the body of client.Post.
func ExampleCriteria() {
	criteria := dal.NewCriteria().
		SetLimit(10).
		AddFilter(
			dal.Equals("active", true),
			dal.Or(
				dal.Range("stock", dal.RangeParams{LTE: 0}),
				dal.EqualsAny("productNumber", "SW-1", "SW-2"),
			),
		).
		AddSorting(dal.Sort("createdAt", dal.DESC))

	// resp, err := client.Post(ctx, "/search/product", criteria)
	body, err := json.MarshalIndent(criteria, "", "  ")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(body))
	// Output:
	// {
	//   "filter": [
	//     {
	//       "field": "active",
	//       "type": "equals",
	//       "value": true
	//     },
	//     {
	//       "operator": "OR",
	//       "queries": [
	//         {
	//           "field": "stock",
	//           "parameters": {
	//             "lte": 0
	//           },
	//           "type": "range"
	//         },
	//         {
	//           "field": "productNumber",
	//           "type": "equalsAny",
	//           "value": [
	//             "SW-1",
	//             "SW-2"
	//           ]
	//         }
	//       ],
	//       "type": "multi"
	//     }
	//   ],
	//   "limit": 10,
	//   "sort": [
	//     {
	//       "field": "createdAt",
	//       "order": "DESC"
	//     }
	//   ]
	// }
}

// Load orders with at most five of their line items.
func ExampleCriteria_GetAssociation() {
	criteria := dal.NewCriteria().AddAssociation("orderCustomer")
	criteria.GetAssociation("lineItems").
		SetLimit(5).
		AddSorting(dal.Sort("position", dal.ASC))

	body, err := json.Marshal(criteria)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(body))
	// Output:
	// {"associations":{"lineItems":{"limit":5,"sort":[{"field":"position","order":"ASC"}]},"orderCustomer":{}}}
}

// An empty selection is an error instead of a search for all records.
func ExampleCriteria_SetIDs() {
	var selected []string // nothing was selected

	_, err := json.Marshal(dal.NewCriteria().SetIDs(selected))
	fmt.Println(err != nil)
	// Output:
	// true
}

// Read the revenue per customer from a search response.
func ExampleAggregationResults() {
	criteria := dal.NewCriteria().
		SetLimit(1). // only the aggregation matters
		AddAggregation(dal.TermsAggregation("customers", "orderCustomer.customerId",
			dal.WithNested(dal.SumAggregation("revenue", "amountTotal")),
		))
	_ = criteria // resp, err := client.Post(ctx, "/search/order", criteria)

	response := []byte(`{"total": 1, "data": [], "aggregations": {"customers": {"name": "customers", "buckets": [
		{"key": "c1", "count": 3, "revenue": {"name": "revenue", "sum": 250.5}},
		{"key": "c2", "count": 1, "revenue": {"name": "revenue", "sum": 10}}
	]}}}`)

	var result struct {
		Aggregations dal.AggregationResults `json:"aggregations"`
	}
	if err := json.Unmarshal(response, &result); err != nil {
		fmt.Println(err)
		return
	}
	customers, err := result.Aggregations.GetTerms("customers")
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, bucket := range customers.Buckets {
		revenue, sumErr := bucket.Nested.GetSum("revenue")
		if sumErr != nil {
			fmt.Println(sumErr)
			return
		}
		fmt.Println(bucket.Key, bucket.Count, revenue.Sum)
	}
	// Output:
	// c1 3 250.5
	// c2 1 10
}

// Read the products per month and manufacturer. Shopware can send a month in
// several buckets, so the counts are added up.
func ExampleHistogramResult() {
	criteria := dal.NewCriteria().
		SetLimit(1). // only the aggregation matters
		AddFilter(dal.Not(dal.Equals("releaseDate", nil))).
		AddAggregation(dal.HistogramAggregation("per-month", "releaseDate", dal.IntervalMonth,
			dal.WithFormat("Y-m"),
			dal.WithNested(dal.TermsAggregation("manufacturers", "manufacturerId")),
		))
	_ = criteria // resp, err := client.Post(ctx, "/search/product", criteria)

	response := []byte(`{"total": 1, "data": [], "aggregations": {"per-month": {"name": "per-month", "buckets": [
		{"key": "2026-10", "count": 2, "manufacturers": {"name": "manufacturers", "buckets": [
			{"key": "m1", "count": 2}
		]}},
		{"key": "2026-11", "count": 4, "manufacturers": {"name": "manufacturers", "buckets": [
			{"key": "m1", "count": 3},
			{"key": "m2", "count": 1}
		]}},
		{"key": "2026-11", "count": 5, "manufacturers": {"name": "manufacturers", "buckets": [
			{"key": "m3", "count": 5}
		]}}
	]}}}`)

	var result struct {
		Aggregations dal.AggregationResults `json:"aggregations"`
	}
	if err := json.Unmarshal(response, &result); err != nil {
		fmt.Println(err)
		return
	}
	months, err := result.Aggregations.GetHistogram("per-month")
	if err != nil {
		fmt.Println(err)
		return
	}

	perMonth := map[string]int{}
	perManufacturer := map[string]map[string]int{}
	for _, month := range months.Buckets {
		perMonth[month.Key] += month.Count

		manufacturers, termsErr := month.Nested.GetTerms("manufacturers")
		if termsErr != nil {
			fmt.Println(termsErr)
			return
		}
		if perManufacturer[month.Key] == nil {
			perManufacturer[month.Key] = map[string]int{}
		}
		for _, manufacturer := range manufacturers.Buckets {
			perManufacturer[month.Key][manufacturer.Key] += manufacturer.Count
		}
	}
	fmt.Println(perMonth)
	fmt.Println(perManufacturer["2026-11"])
	// Output:
	// map[2026-10:2 2026-11:9]
	// map[m1:3 m2:1 m3:5]
}
