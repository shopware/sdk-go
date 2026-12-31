package dal_test

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopware/sdk-go/clients/adminapi"
	"github.com/shopware/sdk-go/clients/adminapi/dal"
	"github.com/shopware/sdk-go/clients/adminapi/internal/assert"
)

// criteriaFiles maps each file in testdata/criteria to the criteria that must
// produce it.
func criteriaFiles() map[string]*dal.Criteria {
	createdAt := time.Date(2026, 12, 31, 10, 30, 0, 123456789, time.FixedZone("CET", 60*60))

	associations := dal.NewCriteria().
		SetLimit(10).
		AddAssociation("deliveries", "lineItems.product.manufacturer")
	associations.GetAssociation("lineItems").
		SetLimit(5).
		AddFilter(dal.Equals("type", "product")).
		AddSorting(dal.Sort("position", dal.ASC))
	associations.GetAssociation("lineItems.product.media").SetLimit(1)

	return map[string]*dal.Criteria{
		"empty": dal.NewCriteria(),
		"ids": dal.NewCriteria().
			SetIDs([]string{"0189d1a5c1b87c5c8e4f0a1b2c3d4e5f", "0189d1a5c1b87c5c8e4f0a1b2c3d4e60"}),
		"paging": dal.NewCriteria().SetPage(2).SetLimit(25).SetTotalCountMode(dal.TotalCountExact),
		"filters": dal.NewCriteria().
			AddFilter(
				dal.Equals("active", true),
				dal.Equals("parentId", nil),
				dal.EqualsAny("id", []string{"a", "b"}...),
				dal.EqualsAny("stock", []int{0, 5}...),
				dal.EqualsAny("position", []uint8{1, 2}...),
			).
			AddFilter(dal.EqualsAll("properties.id", "red", "large")).
			AddFilter(dal.Contains("name", "shirt")).
			AddFilter(dal.Prefix("productNumber", "SW-")).
			AddFilter(dal.Suffix("productNumber", "-XL")).
			AddPostFilter(dal.Equals("manufacturer.name", "Shopware")),
		"ranges": dal.NewCriteria().AddFilter(
			dal.Range("stock", dal.RangeParams{GTE: 0, LT: 100}),
			dal.Range("weight", dal.RangeParams{GT: 0.5, LTE: 2}),
			dal.Range("createdAt", dal.RangeParams{GTE: createdAt}),
			dal.Range("releaseDate", dal.RangeParams{LT: "2027-01-01"}),
		),
		"groups": dal.NewCriteria().AddFilter(
			dal.Or(
				dal.Equals("stock", 0),
				dal.And(
					dal.Equals("active", false),
					dal.Not(dal.Or(dal.Equals("ean", nil), dal.Prefix("name", "Test"))),
				),
			),
		),
		"search": dal.NewCriteria().
			SetTerm("blue shirt").
			AddQuery(
				dal.ScoreQuery{Filter: dal.Contains("name", "blue"), Score: 500},
				dal.ScoreQuery{Filter: dal.Equals("active", true), Score: 0.5, ScoreField: "sales"},
				dal.ScoreQuery{Filter: dal.Contains("name", "shirt")},
			).
			AddSorting(
				dal.Sort("_score", dal.DESC),
				dal.NaturalSort("productNumber", dal.ASC),
				dal.CountSort("productReviews.id", dal.DESC),
			),
		"fields": dal.NewCriteria().
			AddGrouping("displayGroup").
			AddFields("id", "manufacturer.name").
			AddIncludes("product", "id", "name").
			AddIncludes("product", "manufacturer").
			AddIncludes("product_manufacturer", "name").
			AddExcludes("product_media", "media"),
		"associations": associations,
		"metric-aggregations": dal.NewCriteria().AddAggregation(
			dal.AvgAggregation("avg-price", "price"),
			dal.SumAggregation("sum-stock", "stock"),
			dal.CountAggregation("manufacturers", "manufacturerId"),
			dal.MinAggregation("first", "createdAt"),
			dal.MaxAggregation("last", "createdAt"),
			dal.StatsAggregation("stock", "stock"),
			dal.EntityAggregation("brands", "manufacturerId", "product_manufacturer"),
			dal.RangeAggregation("levels", "stock",
				dal.AggregationRange{Key: "low", To: 10},
				dal.AggregationRange{From: 10, To: 99.5},
				dal.AggregationRange{From: 99.5},
			),
			dal.RangeAggregation("temperatures", "minTemperature", dal.AggregationRange{From: -10, To: 0}),
		),
		"bucket-aggregations": dal.NewCriteria().AddAggregation(
			dal.TermsAggregation("states", "stateId"),
			dal.TermsAggregation("customers", "orderCustomer.customerId",
				dal.WithLimit(10),
				dal.WithSorting(dal.Sort("_count", dal.DESC)),
				dal.WithNested(dal.SumAggregation("revenue", "amountTotal")),
			),
			dal.FilterAggregation("only-paid",
				[]dal.Filter{dal.Equals("transactions.stateMachineState.technicalName", "paid")},
				dal.SumAggregation("paid", "amountTotal"),
			),
			dal.HistogramAggregation("per-day", "orderDateTime", dal.IntervalDay),
			dal.HistogramAggregation("per-month", "orderDateTime", dal.IntervalMonth,
				dal.WithFormat("Y-m"),
				dal.WithTimeZone("Europe/Berlin"),
				dal.WithSorting(dal.Sort("orderDateTime", dal.DESC)),
				dal.WithNested(dal.TermsAggregation("countries", "billingAddress.countryId",
					dal.WithNested(dal.AvgAggregation("average", "amountTotal")),
				)),
			),
			// The names of bucket fields are fine outside a bucket.
			dal.FilterAggregation("active", []dal.Filter{dal.Equals("active", true)}, dal.CountAggregation("count", "id")),
		),
	}
}

func TestCriteriaBody(t *testing.T) {
	t.Parallel()

	criteria := criteriaFiles()
	files, err := filepath.Glob("testdata/criteria/*.json")
	assert.NoError(t, err)
	assert.Len(t, files, len(criteria), "every file needs a criteria")

	for name, c := range criteria {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want, readErr := os.ReadFile(filepath.Join("testdata", "criteria", name+".json"))
			assert.NoError(t, readErr)

			assert.JSONEq(t, encode(t, c), string(want))
			assert.JSONEq(t, encode(t, *c), string(want), "a Criteria value, not a pointer")
			assert.JSONEq(t, encode(t, c.Clone()), string(want), "a clone")
		})
	}
}

// recordedRequests returns the criteria whose bodies are in
// testdata/results/requests. The responses in testdata/results are the answers
// to these bodies.
func recordedRequests() map[string]*dal.Criteria {
	base := dal.NewCriteria().
		SetLimit(1).
		SetTotalCountMode(dal.TotalCountExact).
		AddFilter(dal.Prefix("productNumber", "SDK-FIXTURE-")).
		AddSorting(dal.Sort("productNumber", dal.ASC)).
		AddIncludes("product", "id")
	nothing := []dal.Filter{dal.Equals("productNumber", "SDK-FIXTURE-NOTHING")}
	withDate := []dal.Filter{dal.Not(dal.Equals("releaseDate", nil))}

	return map[string]*dal.Criteria{
		"empty": base,
		"metrics": base.Clone().
			AddIncludes("product_manufacturer", "id", "name").
			AddAggregation(
				dal.AvgAggregation("avg-price", "price"),
				dal.SumAggregation("sum-stock", "stock"),
				dal.CountAggregation("manufacturers", "manufacturerId"),
				dal.MinAggregation("lowest-price", "price"),
				dal.MaxAggregation("highest-stock", "stock"),
				dal.MaxAggregation("last-release", "releaseDate"),
				dal.StatsAggregation("weight", "weight"),
				dal.FilterAggregation("filter-no-records", nothing, dal.StatsAggregation("no-records", "weight")),
				dal.RangeAggregation("levels", "price",
					dal.AggregationRange{Key: "low", To: 10},
					dal.AggregationRange{From: 10, To: 99.5},
					dal.AggregationRange{From: 99.5},
				),
				dal.RangeAggregation("numbered-levels", "stock",
					dal.AggregationRange{Key: "0", To: 10},
					dal.AggregationRange{Key: "1", From: 10},
				),
				dal.FilterAggregation("filter-no-levels", nothing,
					dal.RangeAggregation("no-levels", "stock", dal.AggregationRange{Key: "low", To: 10})),
				dal.EntityAggregation("brands", "manufacturerId", "product_manufacturer"),
				dal.FilterAggregation("filter-no-brands", nothing,
					dal.EntityAggregation("no-brands", "manufacturerId", "product_manufacturer")),
			),
		"buckets": base.Clone().AddAggregation(
			dal.TermsAggregation("by-manufacturer", "manufacturerId",
				dal.WithSorting(dal.Sort("_count", dal.DESC)),
				dal.WithNested(dal.SumAggregation("total-stock", "stock")),
			),
			dal.FilterAggregation("filter-with-date", withDate,
				dal.HistogramAggregation("per-month", "releaseDate", dal.IntervalMonth,
					dal.WithFormat("Y-m"),
					dal.WithNested(dal.TermsAggregation("month-manufacturers", "manufacturerId",
						dal.WithNested(dal.AvgAggregation("average", "price")),
					)),
				),
			),
			dal.FilterAggregation("filter-nothing", nothing, dal.TermsAggregation("nothing", "manufacturerId")),
		),
	}
}

// If this test fails, the package sends another body than the shops answered:
// change the files and record the responses again.
func TestRecordedRequests(t *testing.T) {
	t.Parallel()

	for name, c := range recordedRequests() {
		want, err := os.ReadFile(filepath.Join("testdata", "results", "requests", name+".json"))
		assert.NoError(t, err)
		assert.JSONEq(t, encode(t, c), string(want), name)
	}
}

func TestHistogramIntervals(t *testing.T) {
	t.Parallel()

	for interval, want := range map[dal.Interval]string{
		dal.IntervalMinute:  "minute",
		dal.IntervalHour:    "hour",
		dal.IntervalDay:     "day",
		dal.IntervalWeek:    "week",
		dal.IntervalMonth:   "month",
		dal.IntervalQuarter: "quarter",
		dal.IntervalYear:    "year",
	} {
		assert.JSONEq(t, encode(t, dal.HistogramAggregation("h", "createdAt", interval)),
			`{"type":"histogram","name":"h","field":"createdAt","interval":"`+want+`"}`)
	}
}

func TestCriteriaNilIsNull(t *testing.T) {
	t.Parallel()

	var c *dal.Criteria
	assert.Equal(t, encode(t, c), "null")
	assert.Equal(t, encode(t, c.Clone()), "{}", "the clone of nil is an empty criteria")
}

func TestCriteriaTotalCountModes(t *testing.T) {
	t.Parallel()

	for _, mode := range []dal.TotalCountMode{dal.TotalCountNone, dal.TotalCountExact, dal.TotalCountNextPages} {
		body := encode(t, dal.NewCriteria().SetTotalCountMode(mode))
		assert.JSONEq(t, body, `{"total-count-mode":"`+string(mode)+`"}`)
	}
}

func TestCriteriaPageAndLimit(t *testing.T) {
	t.Parallel()

	c := dal.NewCriteria()
	assert.Equal(t, c.Page(), 0)
	assert.Equal(t, c.Limit(), 0)

	c.SetPage(3).SetLimit(50)
	assert.Equal(t, c.Page(), 3)
	assert.Equal(t, c.Limit(), 50)

	// Shopware refuses 0. Leaving it out would search without a limit.
	assert.JSONEq(t, encode(t, dal.NewCriteria().SetLimit(0)), `{"limit":0}`)

	// Only a later page needs a limit, and not with IDs, where Shopware ignores both.
	assert.JSONEq(t, encode(t, dal.NewCriteria().SetPage(1)), `{"page":1}`)
	assert.JSONEq(t, encode(t, dal.NewCriteria().SetPage(2).SetIDs([]string{"a"})), `{"page":2,"ids":["a"]}`)
}

func TestCriteriaAddAssociationTakesSeveralPaths(t *testing.T) {
	t.Parallel()

	want := `{"associations":{"deliveries":{},"lineItems":{"associations":{"product":{}}}}}`
	assert.JSONEq(t, encode(t, dal.NewCriteria().AddAssociation("deliveries", "lineItems.product")), want)
	assert.JSONEq(t, encode(t, dal.NewCriteria().AddAssociation("deliveries").AddAssociation("lineItems.product")), want)
	assert.JSONEq(t, encode(t, dal.NewCriteria().AddAssociation()), `{}`)
}

func TestNot(t *testing.T) {
	t.Parallel()

	a, b := dal.Equals("a", 1), dal.Equals("b", 2)
	const jsonA, jsonB = `{"type":"equals","field":"a","value":1}`, `{"type":"equals","field":"b","value":2}`
	or := dal.Or(a, b)

	assert.JSONEq(t, encode(t, dal.Not(a)), `{"type":"not","operator":"AND","queries":[`+jsonA+`]}`)
	assert.JSONEq(t, encode(t, dal.Not(or)), `{"type":"not","operator":"OR","queries":[`+jsonA+`,`+jsonB+`]}`)
	assert.JSONEq(t, encode(t, dal.Not(dal.And(a, b))), `{"type":"not","operator":"AND","queries":[`+jsonA+`,`+jsonB+`]}`)
	assert.JSONEq(t, encode(t, dal.Not(dal.Not(or))),
		`{"type":"not","operator":"AND","queries":[{"type":"not","operator":"OR","queries":[`+jsonA+`,`+jsonB+`]}]}`)

	assert.JSONEq(t, encode(t, or), `{"type":"multi","operator":"OR","queries":[`+jsonA+`,`+jsonB+`]}`, "Not must not change its argument")
}

func TestCriteriaCannotBeDecoded(t *testing.T) {
	t.Parallel()

	var job struct {
		Criteria *dal.Criteria `json:"criteria"`
	}
	err := json.Unmarshal([]byte(`{"criteria":{"filter":[]}}`), &job)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "dal: a Criteria cannot be read from JSON")
}

func TestCriteriaGetAssociationReturnsTheSameCriteria(t *testing.T) {
	t.Parallel()

	c := dal.NewCriteria().AddAssociation("lineItems.product")
	c.GetAssociation("lineItems").GetAssociation("product").SetLimit(1)
	c.AddAssociation("lineItems.product")

	assert.Equal(t, c.GetAssociation("lineItems.product").Limit(), 1)
}

func TestCriteriaCloneIsIndependent(t *testing.T) {
	t.Parallel()

	newOriginal := func() *dal.Criteria {
		c := dal.NewCriteria().
			SetIDs([]string{"a"}).
			SetPage(1).
			SetLimit(10).
			SetTotalCountMode(dal.TotalCountNone).
			SetTerm("shirt")
		// Three calls each: append then leaves room for a fourth element, which
		// a clone without its own list would share.
		for _, name := range []string{"x", "y", "z"} {
			c.AddFilter(dal.Equals(name, 1)).
				AddPostFilter(dal.Equals(name, 1)).
				AddQuery(dal.ScoreQuery{Filter: dal.Equals(name, 1), Score: 1}).
				AddSorting(dal.Sort(name, dal.ASC)).
				AddAggregation(dal.SumAggregation(name, "stock")).
				AddGrouping(name).
				AddFields(name).
				AddIncludes("product", name).
				AddExcludes("product", name)
		}
		c.GetAssociation("media.thumbnails").SetLimit(1)
		return c
	}
	change := func(c *dal.Criteria, value string) {
		c.SetIDs([]string{value}).
			SetPage(2).
			SetLimit(20).
			SetTotalCountMode(dal.TotalCountExact).
			SetTerm(value).
			AddFilter(dal.Equals("name", value)).
			AddPostFilter(dal.Equals("name", value)).
			AddQuery(dal.ScoreQuery{Filter: dal.Equals("name", value), Score: 2}).
			AddSorting(dal.Sort(value, dal.DESC)).
			AddAggregation(dal.SumAggregation(value, "stock")).
			AddGrouping(value).
			AddFields(value).
			AddIncludes("product", value).
			AddIncludes(value, "id").
			AddExcludes("product", value).
			AddAssociation(value)
		c.GetAssociation("media.thumbnails").SetLimit(2).AddFilter(dal.Equals("name", value))
	}

	original := newOriginal()
	want := encode(t, original)
	clone := original.Clone()

	change(clone, "clone")
	assert.JSONEq(t, encode(t, original), want, "changing the clone changed the original")

	// Appending to both must not write into memory they share.
	changed := encode(t, clone)
	change(original, "original")
	assert.JSONEq(t, encode(t, clone), changed, "changing the original changed the clone")
}

func TestCriteriaCopiesTheListsOfTheCaller(t *testing.T) {
	t.Parallel()

	ids := []string{"a", "b"}
	filters := []dal.Filter{dal.Equals("active", true), dal.Equals("stock", 1)}
	ranges := []dal.AggregationRange{{To: 1}, {From: 1}}
	c := dal.NewCriteria().
		SetIDs(ids).
		AddFilter(dal.And(filters...)).
		AddAggregation(
			dal.FilterAggregation("filter", filters, dal.SumAggregation("sum", "stock")),
			dal.RangeAggregation("range", "stock", ranges...),
		)
	want := encode(t, c)

	ids[0] = "changed"
	filters[0] = dal.Equals("active", false)
	ranges[0] = dal.AggregationRange{To: 2}

	assert.JSONEq(t, encode(t, c), want)
}

func TestCriteriaErrors(t *testing.T) {
	t.Parallel()

	filter := func(f dal.Filter) *dal.Criteria { return dal.NewCriteria().AddFilter(f) }
	aggregation := func(a ...dal.Aggregation) *dal.Criteria { return dal.NewCriteria().AddAggregation(a...) }
	sum := dal.SumAggregation("sum", "stock")
	var noIDs []string
	var noDate *time.Time
	var noBool *bool
	active := []dal.Filter{dal.Equals("active", true)}

	nested := dal.NewCriteria()
	nested.GetAssociation("lineItems.product").AddFilter(dal.And())

	tests := map[string]struct {
		criteria *dal.Criteria
		want     string
	}{
		"nil ids":       {dal.NewCriteria().SetIDs(noIDs), "dal: /ids: SetIDs was called without IDs"},
		"empty ids":     {dal.NewCriteria().SetIDs([]string{}), "dal: /ids: "},
		"unknown count": {dal.NewCriteria().SetTotalCountMode("all"), `dal: /total-count-mode: unknown mode "all"`},
		"empty count":   {dal.NewCriteria().SetTotalCountMode(""), `dal: /total-count-mode: unknown mode ""`},

		"later page without limit": {dal.NewCriteria().SetPage(2), "dal: /page: page 2 needs a limit"},
		"criteria of an association": {
			dal.NewCriteria().AddFilter(dal.Equals("active", true)).GetAssociation("lineItems").SetLimit(10),
			`dal: this is the criteria of the association "lineItems", not of the search`,
		},
		"criteria of an unnamed association": {dal.NewCriteria().GetAssociation(""), `dal: this is the criteria of the association ""`},
		"clone of an association":            {dal.NewCriteria().GetAssociation("lineItems").Clone(), `dal: this is the criteria of the association "lineItems"`},

		"zero filter":             {filter(dal.Filter{}), "dal: /filter/0: empty Filter"},
		"empty And":               {filter(dal.And()), "dal: /filter/0: group without filters"},
		"empty Or":                {filter(dal.Or()), "dal: /filter/0: group without filters"},
		"empty Not":               {filter(dal.Not(dal.And())), "dal: /filter/0: group without filters"},
		"Not of a zero filter":    {filter(dal.Not(dal.Filter{})), "dal: /filter/0/queries/0: empty Filter"},
		"empty Multi":             {filter(dal.Multi(dal.OperatorOr)), "dal: /filter/0: group without filters"},
		"unknown operator":        {filter(dal.Multi("XOR", dal.Equals("a", 1))), `dal: /filter/0: unknown operator "XOR"`},
		"EqualsAny without":       {filter(dal.EqualsAny("id", noIDs...)), `dal: /filter/0: equalsAny filter on "id" without values`},
		"EqualsAll without":       {filter(dal.EqualsAll("id", noIDs...)), `dal: /filter/0: equalsAll filter on "id" without values`},
		"Equals with a list":      {filter(dal.Equals("id", []string{"a"})), "dal: /filter/0/value: a single value is needed, got []string"},
		"Equals with a map":       {filter(dal.Equals("id", map[string]int{})), "dal: /filter/0/value: a single value is needed"},
		"Equals with bytes":       {filter(dal.Equals("id", []byte("a"))), "dal: /filter/0/value: a single value is needed, got []uint8"},
		"Equals with nil pointer": {filter(dal.Equals("active", noBool)), "dal: /filter/0/value: the value is a nil *bool"},
		"Equals not encodable":    {filter(dal.Equals("id", make(chan int))), "dal: /filter/0/value: json: unsupported type"},
		"Range without bounds":    {filter(dal.Range("stock", dal.RangeParams{})), `dal: /filter/0: range filter on "stock" without bounds`},
		"Range with GT and GTE":   {filter(dal.Range("stock", dal.RangeParams{GT: 1, GTE: 2})), "with both GT and GTE"},
		"Range with LT and LTE":   {filter(dal.Range("stock", dal.RangeParams{LT: 1, LTE: 2})), "with both LT and LTE"},
		"EqualsAny with NaN":      {filter(dal.EqualsAny("weight", 1, math.NaN())), "dal: /filter/0/value/1: json: unsupported value: NaN"},
		"Range with nil pointer":  {filter(dal.Range("createdAt", dal.RangeParams{LT: noDate})), "dal: /filter/0/parameters/lt: the value is a nil *time.Time"},
		"Range with a list":       {filter(dal.Range("stock", dal.RangeParams{LT: []int{1}})), "dal: /filter/0/parameters/lt: a single value"},
		"nested group": {
			filter(dal.Or(dal.Equals("a", 1), dal.And(dal.Not(dal.Or())))),
			"dal: /filter/0/queries/1/queries/0: group without filters",
		},
		"nested values": {
			filter(dal.Or(dal.Equals("a", 1), dal.EqualsAny("id", noIDs...))),
			"dal: /filter/0/queries/1: equalsAny filter",
		},

		"post-filter": {dal.NewCriteria().AddPostFilter(dal.Equals("a", 1), dal.And()), "dal: /post-filter/1: group"},
		"query":       {dal.NewCriteria().AddQuery(dal.ScoreQuery{Score: 1}), "dal: /query/0/query: empty Filter"},
		"association": {nested, "dal: /associations/lineItems/associations/product/filter/0: group"},
		"association path": {
			dal.NewCriteria().AddAssociation("lineItems..product"),
			"dal: /associations/lineItems/associations: association path with an empty part",
		},
		"empty association": {dal.NewCriteria().AddAssociation(""), "dal: /associations: association path"},
		"includes":          {dal.NewCriteria().AddIncludes("product"), "dal: /includes/product: no fields"},
		"excludes":          {dal.NewCriteria().AddExcludes("product"), "dal: /excludes/product: no fields"},

		"zero sorting":  {dal.NewCriteria().AddSorting(dal.Sorting{}), "dal: /sort/0: empty Sorting"},
		"unknown order": {dal.NewCriteria().AddSorting(dal.Sort("name", "down")), `dal: /sort/0: unknown order "down"`},

		"zero aggregation": {aggregation(dal.Aggregation{}), "dal: /aggregations/0: empty Aggregation"},
		"same name":        {aggregation(sum, dal.AvgAggregation("sum", "stock")), `dal: /aggregations/1: the name "sum" is used twice`},
		"same result name": {
			aggregation(sum, dal.FilterAggregation("active", active, sum)),
			`dal: /aggregations/1: the result name "sum" is used twice`,
		},
		"filter aggregation without filters": {aggregation(dal.FilterAggregation("f", nil, sum)), "dal: /aggregations/0/filter: "},
		"filter aggregation, empty group": {
			aggregation(dal.FilterAggregation("f", []dal.Filter{dal.And()}, sum)),
			"dal: /aggregations/0/filter/0: group",
		},
		"filter aggregation without nested": {
			aggregation(dal.FilterAggregation("f", []dal.Filter{dal.Equals("a", 1)}, dal.Aggregation{})),
			"dal: /aggregations/0/aggregation: empty Aggregation",
		},
		"two filter aggregations without nested": {
			aggregation(dal.FilterAggregation("f", active, dal.Aggregation{}), dal.FilterAggregation("g", active, dal.Aggregation{})),
			"dal: /aggregations/0/aggregation: empty Aggregation",
		},
		"terms limit": {aggregation(dal.TermsAggregation("t", "a", dal.WithLimit(0))), "dal: /aggregations/0/limit: "},
		"terms order": {
			aggregation(dal.TermsAggregation("t", "a", dal.WithSorting(dal.Sort("a", "")))),
			"dal: /aggregations/0/sort: unknown order",
		},
		"terms count sort": {
			aggregation(dal.TermsAggregation("t", "a", dal.WithSorting(dal.CountSort("a", dal.ASC)))),
			"dal: /aggregations/0/sort: CountSort does not work",
		},
		"nested name is a bucket field": {
			aggregation(dal.TermsAggregation("t", "a", dal.WithNested(dal.CountAggregation("count", "id")))),
			`dal: /aggregations/0/aggregation: the name "count" is a field of the bucket`,
		},
		"nested name Shopware removes": {
			aggregation(dal.TermsAggregation("t", "a", dal.WithNested(dal.SumAggregation("result", "stock")))),
			`dal: /aggregations/0/aggregation: the name "result" is a field of the bucket`,
		},
		"filter nested in terms": {
			aggregation(dal.TermsAggregation("t", "a", dal.WithNested(dal.FilterAggregation("f", active, sum)))),
			`dal: /aggregations/0/aggregation: the filters of "f" would also remove records from the buckets of "t", put the filter aggregation around "t"`,
		},
		"filter nested in a nested histogram": {
			aggregation(dal.TermsAggregation("t", "a", dal.WithNested(
				dal.HistogramAggregation("h", "b", dal.IntervalDay, dal.WithNested(dal.FilterAggregation("f", active, sum))),
			))),
			`dal: /aggregations/0/aggregation/aggregation: the filters of "f" would also remove records from the buckets of "h"`,
		},
		"nested buckets with the same name": {
			aggregation(dal.TermsAggregation("t", "a", dal.WithNested(dal.HistogramAggregation("h", "b", dal.IntervalDay, dal.WithNested(dal.TermsAggregation("t", "c")))))),
			`dal: /aggregations/0/aggregation: the name "t" is used twice`,
		},
		"two nested aggregations": {
			aggregation(dal.TermsAggregation("t", "a", dal.WithNested(sum), dal.WithNested(dal.AvgAggregation("avg", "stock")))),
			`dal: /aggregations/0/aggregation: aggregation "t" has 2 nested aggregations, only one is possible`,
		},
		"interval":             {aggregation(dal.HistogramAggregation("h", "a", "decade")), `dal: /aggregations/0/interval: unknown interval "decade"`},
		"no ranges":            {aggregation(dal.RangeAggregation("r", "a")), "dal: /aggregations/0/ranges: "},
		"range without bounds": {aggregation(dal.RangeAggregation("r", "a", dal.AggregationRange{Key: "all"})), "dal: /aggregations/0/ranges/0: range without bounds"},
		"range with text":      {aggregation(dal.RangeAggregation("r", "a", dal.AggregationRange{From: "ten"})), "dal: /aggregations/0/ranges/0/from: the bound must be a number"},
		"range with a list":    {aggregation(dal.RangeAggregation("r", "a", dal.AggregationRange{To: []int{1}})), "dal: /aggregations/0/ranges/0/to: a single value"},
		"range key twice": {
			aggregation(dal.RangeAggregation("r", "a", dal.AggregationRange{Key: "x", To: 1}, dal.AggregationRange{Key: "x", From: 1})),
			`dal: /aggregations/0/ranges/1: the key "x" is used twice`,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body, err := json.Marshal(tt.criteria)
			assert.Error(t, err, "body: %s", body)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

// Filters are also sent outside a criteria, for example to delete records.
func TestPartsEncodeOnTheirOwn(t *testing.T) {
	t.Parallel()

	assert.JSONEq(t, encode(t, []dal.Filter{dal.Equals("active", false)}), `[{"type":"equals","field":"active","value":false}]`)
	assert.JSONEq(t, encode(t, dal.Sort("name", dal.ASC)), `{"field":"name","order":"ASC"}`)
	assert.JSONEq(t, encode(t, dal.SumAggregation("sum", "stock")), `{"type":"sum","name":"sum","field":"stock"}`)

	for _, part := range []any{[]dal.Filter{dal.And()}, dal.Filter{}, dal.Sorting{}, dal.Aggregation{}} {
		_, err := json.Marshal(part)
		assert.Error(t, err, "%T", part)
	}
}

// The client must refuse an invalid criteria before it sends anything, also the
// login.
func TestClientSendsNoInvalidCriteria(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32
	shop := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer shop.Close()
	client, err := adminapi.NewClient(adminapi.Config{
		BaseURL:     shop.URL,
		Credentials: adminapi.IntegrationCredentials{ClientID: "id", ClientSecret: "secret"},
	})
	assert.NoError(t, err)

	_, err = client.Post(t.Context(), "/search/product", dal.NewCriteria().AddFilter(dal.And()))
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "dal: /filter/0: group without filters")
	assert.Equal(t, requests.Load(), int32(0))
}

func TestDatesAreSentInUTC(t *testing.T) {
	t.Parallel()

	date := time.Date(2026, 1, 1, 0, 30, 0, 0, time.FixedZone("CET", 60*60))
	want := `{"type":"equals","field":"createdAt","value":"2025-12-31 23:30:00.000"}`

	assert.JSONEq(t, encode(t, dal.Equals("createdAt", date)), want)
	assert.JSONEq(t, encode(t, dal.Equals("createdAt", &date)), want)
}

func TestValuesCanBePointers(t *testing.T) {
	t.Parallel()

	active, stock := false, 0
	assert.JSONEq(t, encode(t, dal.Equals("active", &active)), `{"type":"equals","field":"active","value":false}`)
	assert.JSONEq(t, encode(t, dal.Range("stock", dal.RangeParams{GT: &stock})), `{"type":"range","field":"stock","parameters":{"gt":0}}`)
}

// A variable behind a pointer can change after the filter was created, for
// example in a loop. The filter keeps the value it was created with.
func TestPointersAreReadAtOnce(t *testing.T) {
	t.Parallel()

	id, stock, limit := "a", 1, 10
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := dal.NewCriteria().
		AddFilter(
			dal.Equals("id", &id),
			dal.Range("stock", dal.RangeParams{GTE: &stock}),
			dal.Range("createdAt", dal.RangeParams{GTE: &since}),
		).
		AddAggregation(dal.RangeAggregation("levels", "stock", dal.AggregationRange{To: &limit}))
	id, stock, limit, since = "b", 2, 20, since.AddDate(1, 0, 0)

	want := `{
		"filter": [
			{"type": "equals", "field": "id", "value": "a"},
			{"type": "range", "field": "stock", "parameters": {"gte": 1}},
			{"type": "range", "field": "createdAt", "parameters": {"gte": "2026-01-01 00:00:00.000"}}
		],
		"aggregations": [{"type": "range", "name": "levels", "field": "stock", "ranges": [{"to": 10}]}]
	}`
	assert.JSONEq(t, encode(t, c), want)
	assert.JSONEq(t, encode(t, c.Clone()), want)
}

// stamp embeds a time, day has a time and its own format.
type (
	stamp struct{ time.Time }
	day   struct{ time.Time }
)

func (d day) MarshalJSON() ([]byte, error) { return json.Marshal(d.Format(time.DateOnly)) }

func TestDatesOfOwnTypes(t *testing.T) {
	t.Parallel()

	date := time.Date(2026, 1, 1, 0, 30, 0, 123456789, time.FixedZone("CET", 60*60))
	pointer := &date
	const inUTC = "2025-12-31 23:30:00.123"

	for name, tt := range map[string]struct {
		value any
		want  string
	}{
		"embedded time":            {stamp{date}, inUTC},
		"pointer to embedded time": {&stamp{date}, inUTC},
		"pointer to a pointer":     {&pointer, inUTC},
		"own format":               {day{date}, "2026-01-01"},
		"string":                   {"2026-01-01T00:30:00+01:00", "2026-01-01T00:30:00+01:00"},
	} {
		assert.JSONEq(t, encode(t, dal.Equals("createdAt", tt.value)),
			`{"type":"equals","field":"createdAt","value":"`+tt.want+`"}`, name)
	}
}

func encode(t *testing.T, v any) string {
	t.Helper()
	body, err := json.Marshal(v)
	assert.NoError(t, err)
	return string(body)
}
