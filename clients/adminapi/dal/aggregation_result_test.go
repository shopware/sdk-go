package dal_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/shopware/sdk-go/clients/adminapi/dal"
	"github.com/shopware/sdk-go/clients/adminapi/internal/assert"
)

// version is a folder of testdata/results with responses recorded from a shop,
// and the texts that differ between the versions.
type version struct {
	name string

	// weightMin and weightMax are the stats of a decimal column, which
	// Shopware sends with the scale of the database column.
	weightMin, weightMax string
}

var versions = []version{
	{name: "6.6.0.0", weightMin: "0.500", weightMax: "12.250"},
	{name: "6.7.17.1", weightMin: "0.500000", weightMax: "12.250000"},
}

// The ids of testdata/results/requests/data.json.
const (
	shopwareID = "f1c70000000000000000000000000001"
	acmeID     = "f1c70000000000000000000000000002"
)

// forEachVersion runs the test once per folder of recorded responses.
func forEachVersion(t *testing.T, test func(t *testing.T, v version)) {
	t.Helper()
	for _, v := range versions {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			test(t, v)
		})
	}
}

func readResults(t *testing.T, v version, file string) dal.AggregationResults {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "results", v.name, file))
	assert.NoError(t, err)

	var response struct {
		Total        int                    `json:"total"`
		Aggregations dal.AggregationResults `json:"aggregations"`
	}
	assert.NoError(t, json.Unmarshal(body, &response))
	assert.Equal(t, response.Total, 6, "the searches read the six test products")
	return response.Aggregations
}

func decodeResults(t *testing.T, body string) dal.AggregationResults {
	t.Helper()
	var results dal.AggregationResults
	assert.NoError(t, json.Unmarshal([]byte(body), &results))
	return results
}

func TestResultsWithoutAggregations(t *testing.T) {
	t.Parallel()
	forEachVersion(t, func(t *testing.T, v version) {
		results := readResults(t, v, "empty.json")
		assert.Len(t, results, 0)
		assert.Len(t, results.Names(), 0)
		assert.False(t, results.Has("sum"))

		_, err := results.GetSum("sum")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), `no aggregation result "sum", the response has: none`)
	})
}

func TestResultsNames(t *testing.T) {
	t.Parallel()
	forEachVersion(t, func(t *testing.T, v version) {
		results := readResults(t, v, "buckets.json")
		// The filter aggregations "filter-with-date" and "filter-nothing" are
		// returned under the names of their nested aggregations.
		assert.Equal(t, results.Names(), []string{"by-manufacturer", "nothing", "per-month"})
		assert.True(t, results.Has("by-manufacturer"))
		assert.False(t, results.Has("manufacturer"))

		_, err := results.GetTerms("manufacturer")
		assert.Error(t, err)
		assert.Contains(t, err.Error(),
			`no aggregation result "manufacturer", the response has: by-manufacturer, nothing, per-month`)

		assert.Equal(t, readResults(t, v, "metrics.json").Names(), []string{
			"avg-price", "brands", "highest-stock", "last-release", "levels", "lowest-price",
			"manufacturers", "no-brands", "no-levels", "no-records", "numbered-levels", "sum-stock", "weight",
		})
	})
}

func TestMetricResults(t *testing.T) {
	t.Parallel()
	forEachVersion(t, func(t *testing.T, v version) {
		results := readResults(t, v, "metrics.json")

		avg, err := results.GetAvg("avg-price")
		assert.NoError(t, err)
		assert.Equal(t, *avg, dal.AvgResult{Name: "avg-price", Avg: 50.25})

		sum, err := results.GetSum("sum-stock")
		assert.NoError(t, err)
		assert.Equal(t, *sum, dal.SumResult{Name: "sum-stock", Sum: 150})

		// The product without manufacturer is not counted.
		count, err := results.GetCount("manufacturers")
		assert.NoError(t, err)
		assert.Equal(t, *count, dal.CountResult{Name: "manufacturers", Count: 2})

		lowest, err := results.GetMin("lowest-price")
		assert.NoError(t, err)
		assert.Equal(t, lowest.Min.String(), "1.5000")
		assertFloat(t, lowest.Min, 1.5)

		highest, err := results.GetMax("highest-stock")
		assert.NoError(t, err)
		assert.Equal(t, highest.Max.String(), "99")
		assertFloat(t, highest.Max, 99)

		last, err := results.GetMax("last-release")
		assert.NoError(t, err)
		assert.Equal(t, last.Max.String(), "2026-11-30 23:30:00.000")
		_, err = last.Max.Float()
		assert.Error(t, err, "a date is not a number")

		stats, err := results.GetStats("weight")
		assert.NoError(t, err)
		assert.Equal(t, stats.Min.String(), v.weightMin)
		assert.Equal(t, stats.Max.String(), v.weightMax)
		assertFloat(t, stats.Min, 0.5)
		assertFloat(t, stats.Max, 12.25)
		assertFloat(t, stats.Avg, 4)
		assertFloat(t, stats.Sum, 20)
	})
}

func TestStatsWithoutRecords(t *testing.T) {
	t.Parallel()
	forEachVersion(t, func(t *testing.T, v version) {
		stats, err := readResults(t, v, "metrics.json").GetStats("no-records")
		assert.NoError(t, err)
		for _, value := range []dal.Numeric{stats.Min, stats.Max, stats.Avg, stats.Sum} {
			assert.True(t, value.IsNull())
		}
		assert.Equal(t, stats.Min.String(), "")

		_, err = stats.Min.Float()
		assert.Error(t, err, "null is not 0")
	})
	assert.True(t, dal.Numeric{}.IsNull())
}

func TestRangeResults(t *testing.T) {
	t.Parallel()
	forEachVersion(t, func(t *testing.T, v version) {
		results := readResults(t, v, "metrics.json")

		for name, want := range map[string]map[string]int{
			"levels": {"low": 1, "10-99.5": 3, "99.5-*": 2},
			// The keys of these ranges are "0" and "1", so PHP sends the
			// list [2, 4] instead of an object.
			"numbered-levels": {"0": 2, "1": 4},
			"no-levels":       {"low": 0},
		} {
			levels, err := results.GetRange(name)
			assert.NoError(t, err)
			assert.Equal(t, *levels, dal.RangeResult{Name: name, Ranges: want})
		}
	})
}

// PHP writes an empty array as a list. A shop does not send it for a range
// aggregation, which always has ranges, but the result can still be read.
func TestRangeResultWithoutRanges(t *testing.T) {
	t.Parallel()

	levels, err := decodeResults(t, `{"levels": {"name": "levels", "ranges": []}}`).GetRange("levels")
	assert.NoError(t, err)
	assert.Equal(t, *levels, dal.RangeResult{Name: "levels", Ranges: map[string]int{}})
}

func TestEntityResults(t *testing.T) {
	t.Parallel()
	forEachVersion(t, func(t *testing.T, v version) {
		results := readResults(t, v, "metrics.json")

		brands, err := results.GetEntity("brands")
		assert.NoError(t, err)
		assert.Len(t, brands.Entities, 2)

		none, err := results.GetEntity("no-brands")
		assert.NoError(t, err)
		assert.Len(t, none.Entities, 0)

		var typed struct {
			Entities []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"entities"`
		}
		assert.NoError(t, results.Decode("brands", &typed))
		// The order of the entities is not guaranteed.
		names := map[string]string{}
		for _, entity := range typed.Entities {
			names[entity.ID] = entity.Name
		}
		assert.Equal(t, names, map[string]string{shopwareID: "Shopware", acmeID: "Acme"})

		// "includes" limits the fields of the entities.
		for _, entity := range brands.Entities {
			var fields map[string]json.RawMessage
			assert.NoError(t, json.Unmarshal(entity, &fields))
			assert.Len(t, fields, 3)
			for _, field := range []string{"id", "name", "apiAlias"} {
				assert.Contains(t, fields, field)
			}
		}
	})
}

func TestTermsResult(t *testing.T) {
	t.Parallel()
	forEachVersion(t, func(t *testing.T, v version) {
		results := readResults(t, v, "buckets.json")

		manufacturers, err := results.GetTerms("by-manufacturer")
		assert.NoError(t, err)
		assert.Len(t, manufacturers.Buckets, 3)

		type bucket struct{ count, stock int }
		got := map[string]bucket{}
		for _, b := range manufacturers.Buckets {
			stock, stockErr := b.Nested.GetSum("total-stock")
			assert.NoError(t, stockErr)
			assert.Equal(t, b.Nested.Names(), []string{"total-stock"})
			got[b.Key] = bucket{count: b.Count, stock: int(stock.Sum)}
		}
		// The product without manufacturer has the key "".
		assert.Equal(t, got, map[string]bucket{
			shopwareID: {count: 3, stock: 35},
			acmeID:     {count: 2, stock: 115},
			"":         {count: 1, stock: 0},
		})

		nothing, err := results.GetTerms("nothing")
		assert.NoError(t, err)
		assert.Len(t, nothing.Buckets, 0)
	})
}

// A shop sends "" for records without a value; a key null is read the same way.
func TestBucketWithNullKey(t *testing.T) {
	t.Parallel()

	terms, err := decodeResults(t, `{"t": {"name": "t", "buckets": [{"key": null, "count": 2}]}}`).GetTerms("t")
	assert.NoError(t, err)
	assert.Len(t, terms.Buckets, 1)
	assert.Equal(t, terms.Buckets[0].Key, "")
	assert.Equal(t, terms.Buckets[0].Count, 2)
}

func TestHistogramResultWithNestedBuckets(t *testing.T) {
	t.Parallel()
	forEachVersion(t, func(t *testing.T, v version) {
		months, err := readResults(t, v, "buckets.json").GetHistogram("per-month")
		assert.NoError(t, err)

		// November is sent twice, because the first release date of the month
		// is different for the two manufacturers. See HistogramResult.
		keys := make([]string, 0, len(months.Buckets))
		type group struct {
			count int
			avg   float64
		}
		perMonth := map[string]int{}
		groups := map[string]group{}
		for _, b := range months.Buckets {
			keys = append(keys, b.Key)
			perMonth[b.Key] += b.Count

			manufacturers, termsErr := b.Nested.GetTerms("month-manufacturers")
			assert.NoError(t, termsErr)
			for _, m := range manufacturers.Buckets {
				average, avgErr := m.Nested.GetAvg("average")
				assert.NoError(t, avgErr)
				groups[b.Key+" "+m.Key] = group{count: m.Count, avg: average.Avg}
			}
		}
		assert.Equal(t, keys, []string{"2026-10", "2026-11", "2026-11"})
		assert.Equal(t, perMonth, map[string]int{"2026-10": 2, "2026-11": 3})
		assert.Equal(t, groups, map[string]group{
			"2026-10 " + shopwareID: {count: 2, avg: 10.875},
			"2026-11 " + shopwareID: {count: 1, avg: 50.25},
			"2026-11 " + acmeID:     {count: 2, avg: 109.75},
		})
	})
}

// Shopware can put other fields next to the nested result. Go reads a map in
// random order, so the bucket is decoded many times.
func TestBucketFindsNestedResultByName(t *testing.T) {
	t.Parallel()

	const body = `{
		"key": "a", "count": 1, "apiAlias": "aggregation_bucket",
		"extensions": {"name": "extensions"},
		"other": {"name": "something"}, "text": "text", "list": [1],
		"revenue": {"name": "revenue", "sum": 5}
	}`
	for range 50 {
		var bucket dal.Bucket
		assert.NoError(t, json.Unmarshal([]byte(body), &bucket))
		assert.Equal(t, bucket.Nested.Names(), []string{"revenue"})
	}
}

// encoding/json ignores the case of struct fields.
func TestBucketNestedNameInAnotherCase(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"Count", "Key", "KEY"} {
		var bucket dal.Bucket
		body := `{"key":"a","count":3,"` + name + `":{"name":"` + name + `","sum":2}}`
		assert.NoError(t, json.Unmarshal([]byte(body), &bucket))
		assert.Equal(t, bucket.Key, "a")
		assert.Equal(t, bucket.Count, 3)

		sum, err := bucket.Nested.GetSum(name)
		assert.NoError(t, err)
		assert.Equal(t, sum.Sum, 2.0)
	}
}

func TestBucketWithoutNestedResult(t *testing.T) {
	t.Parallel()

	var bucket dal.Bucket
	assert.NoError(t, json.Unmarshal([]byte(`{"key":"a","count":1,"apiAlias":"aggregation_bucket"}`), &bucket))
	_, err := bucket.Nested.GetSum("revenue")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), `no aggregation result "revenue", the response has: none`)
}

func TestResultOfAnotherType(t *testing.T) {
	t.Parallel()
	forEachVersion(t, func(t *testing.T, v version) {
		results := readResults(t, v, "metrics.json")

		_, err := results.GetSum("avg-price")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), `"avg-price" has no "sum", it is a result of another type`)

		// "levels" is a range result, "brands" is an entity result.
		for name, get := range map[string]func(string) error{
			"GetAvg":       func(name string) error { _, e := results.GetAvg(name); return e },
			"GetSum":       func(name string) error { _, e := results.GetSum(name); return e },
			"GetCount":     func(name string) error { _, e := results.GetCount(name); return e },
			"GetMin":       func(name string) error { _, e := results.GetMin(name); return e },
			"GetMax":       func(name string) error { _, e := results.GetMax(name); return e },
			"GetStats":     func(name string) error { _, e := results.GetStats(name); return e },
			"GetTerms":     func(name string) error { _, e := results.GetTerms(name); return e },
			"GetHistogram": func(name string) error { _, e := results.GetHistogram(name); return e },
			"GetRange":     func(name string) error { _, e := results.GetRange(name); return e },
			"GetEntity":    func(name string) error { _, e := results.GetEntity(name); return e },
		} {
			if name != "GetRange" {
				assert.Error(t, get("levels"), name)
			}
			if name != "GetEntity" {
				assert.Error(t, get("brands"), name)
			}
		}
	})
}

func TestInvalidResults(t *testing.T) {
	t.Parallel()

	var results dal.AggregationResults
	assert.Error(t, json.Unmarshal([]byte(`"text"`), &results))
	assert.NoError(t, json.Unmarshal([]byte(`null`), &results))
	assert.Len(t, results, 0)

	results = dal.AggregationResults{
		"sum":    json.RawMessage(`{"name":"sum","sum":"x"}`),
		"ranges": json.RawMessage(`{"name":"ranges","ranges":["x"]}`),
		"name":   json.RawMessage(`{"name":1,"ranges":[]}`),
		"bucket": json.RawMessage(`{"name":"bucket","buckets":[{"key":{}}]}`),
		"count":  json.RawMessage(`{"name":"count","buckets":[{"key":"a","count":"x"}]}`),
		"list":   json.RawMessage(`{"name":"list","buckets":[[]]}`),
	}
	_, err := results.GetSum("sum")
	assert.Error(t, err)
	_, err = results.GetRange("ranges")
	assert.Error(t, err)
	_, err = results.GetRange("name")
	assert.Error(t, err)
	_, err = results.GetTerms("bucket")
	assert.Error(t, err)
	_, err = results.GetTerms("count")
	assert.Error(t, err)
	_, err = results.GetTerms("list")
	assert.Error(t, err)
}

// An app may send a result on to its frontend or keep it in a cache.
func TestResultsCanBeEncodedAgain(t *testing.T) {
	t.Parallel()
	forEachVersion(t, func(t *testing.T, v version) {
		manufacturers, err := readResults(t, v, "buckets.json").GetTerms("by-manufacturer")
		assert.NoError(t, err)
		var again dal.TermsResult
		assert.NoError(t, json.Unmarshal([]byte(encode(t, manufacturers)), &again))
		assert.JSONEq(t, encode(t, again), encode(t, manufacturers))
		assert.Equal(t, again.Buckets[0].Nested.Names(), []string{"total-stock"})

		metrics := readResults(t, v, "metrics.json")
		stats, err := metrics.GetStats("no-records")
		assert.NoError(t, err)
		assert.JSONEq(t, encode(t, stats), `{"name":"no-records","min":null,"max":null,"avg":null,"sum":null}`)
		lowest, err := metrics.GetMin("lowest-price")
		assert.NoError(t, err)
		assert.JSONEq(t, encode(t, lowest), `{"name":"lowest-price","min":"1.5000"}`)
		weight, err := metrics.GetStats("weight")
		assert.NoError(t, err)
		assert.JSONEq(t, encode(t, weight),
			`{"name":"weight","min":"`+v.weightMin+`","max":"`+v.weightMax+`","avg":4,"sum":20}`)
		levels, err := metrics.GetRange("levels")
		assert.NoError(t, err)
		assert.JSONEq(t, encode(t, levels), `{"name":"levels","ranges":{"low":1,"10-99.5":3,"99.5-*":2}}`)
	})
	assert.Equal(t, encode(t, dal.Numeric{}), "null")
}

func assertFloat(t *testing.T, n dal.Numeric, want float64) {
	t.Helper()
	got, err := n.Float()
	assert.NoError(t, err)
	assert.InDelta(t, got, want, 1e-9)
}
