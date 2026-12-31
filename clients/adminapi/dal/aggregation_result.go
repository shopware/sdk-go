package dal

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// AggregationResults holds the "aggregations" of a search response by name.
//
// The Get methods return an error if there is no result with the name, or if
// it does not have the values of the type, for example GetSum for a result
// with buckets.
type AggregationResults map[string]json.RawMessage

// UnmarshalJSON also reads the empty list Shopware sends for a search without
// aggregations.
func (a *AggregationResults) UnmarshalJSON(data []byte) error {
	results, err := decodeMap[json.RawMessage](data)
	if err != nil {
		return fmt.Errorf("dal: decode aggregations: %w", err)
	}
	*a = results
	return nil
}

// Has reports whether there is a result with the name.
func (a AggregationResults) Has(name string) bool {
	_, ok := a[name]
	return ok
}

// Names returns the names of all results in alphabetical order.
func (a AggregationResults) Names() []string { return slices.Sorted(maps.Keys(a)) }

// Decode decodes the result with the name into your own type. Use it for
// results the Get methods do not cover, for example those of a plugin.
func (a AggregationResults) Decode(name string, target any) error {
	raw, ok := a[name]
	if !ok {
		return fmt.Errorf("dal: no aggregation result %q, the response has: %s", name, orNone(a.Names()))
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("dal: decode aggregation result %q: %w", name, err)
	}
	return nil
}

// GetAvg returns the result of an AvgAggregation.
func (a AggregationResults) GetAvg(name string) (*AvgResult, error) {
	return get[AvgResult](a, name, "avg")
}

// GetSum returns the result of a SumAggregation.
func (a AggregationResults) GetSum(name string) (*SumResult, error) {
	return get[SumResult](a, name, "sum")
}

// GetCount returns the result of a CountAggregation.
func (a AggregationResults) GetCount(name string) (*CountResult, error) {
	return get[CountResult](a, name, "count")
}

// GetMin returns the result of a MinAggregation.
func (a AggregationResults) GetMin(name string) (*MinResult, error) {
	return get[MinResult](a, name, "min")
}

// GetMax returns the result of a MaxAggregation.
func (a AggregationResults) GetMax(name string) (*MaxResult, error) {
	return get[MaxResult](a, name, "max")
}

// GetStats returns the result of a StatsAggregation.
func (a AggregationResults) GetStats(name string) (*StatsResult, error) {
	return get[StatsResult](a, name, "min", "max", "avg", "sum")
}

// GetTerms returns the result of a TermsAggregation.
func (a AggregationResults) GetTerms(name string) (*TermsResult, error) {
	return get[TermsResult](a, name, "buckets")
}

// GetHistogram returns the result of a HistogramAggregation.
func (a AggregationResults) GetHistogram(name string) (*HistogramResult, error) {
	return get[HistogramResult](a, name, "buckets")
}

// GetRange returns the result of a RangeAggregation.
func (a AggregationResults) GetRange(name string) (*RangeResult, error) {
	return get[RangeResult](a, name, "ranges")
}

// GetEntity returns the result of an EntityAggregation.
func (a AggregationResults) GetEntity(name string) (*EntityResult, error) {
	return get[EntityResult](a, name, "entities")
}

// get decodes a result and checks that it has the fields of its type. Without
// the check, reading a result with buckets with GetSum would return 0.
func get[R any](a AggregationResults, name string, fields ...string) (*R, error) {
	var found map[string]json.RawMessage
	if err := a.Decode(name, &found); err != nil {
		return nil, err
	}
	for _, field := range fields {
		if _, ok := found[field]; !ok {
			return nil, fmt.Errorf("dal: aggregation result %q has no %q, it is a result of another type", name, field)
		}
	}

	var result R
	if err := a.Decode(name, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Numeric is a value that Shopware sends as a number or as a string, for
// example "1.5400" for a decimal column. The minimum and maximum of a date
// field are strings such as "2026-01-31 10:00:00.000"; read them with String.
type Numeric struct{ raw json.RawMessage }

// IsNull reports whether there is no value, for example because no record
// matched.
func (n Numeric) IsNull() bool { return len(n.raw) == 0 || isNull(n.raw) }

// String returns the value as text without quotes, or an empty string if there
// is no value.
func (n Numeric) String() string {
	if n.IsNull() {
		return ""
	}
	var text string
	if err := json.Unmarshal(n.raw, &text); err == nil {
		return text
	}
	return string(n.raw)
}

// Float returns the value as a number. It is an error if there is no value
// (see IsNull) or if the value is not a number.
func (n Numeric) Float() (float64, error) {
	if n.IsNull() {
		return 0, errors.New("dal: there is no value")
	}
	f, err := strconv.ParseFloat(n.String(), 64)
	if err != nil {
		return 0, fmt.Errorf("dal: the value is not a number: %w", err)
	}
	return f, nil
}

// UnmarshalJSON keeps the value as it was sent.
func (n *Numeric) UnmarshalJSON(data []byte) error {
	n.raw = slices.Clone(data)
	return nil
}

// MarshalJSON writes the value as it was sent.
func (n Numeric) MarshalJSON() ([]byte, error) { return n.raw.MarshalJSON() }

// AvgResult is the result of an AvgAggregation. Without matching records the
// average is 0; use StatsAggregation to tell the difference.
type AvgResult struct {
	Name string  `json:"name"`
	Avg  float64 `json:"avg"`
}

// SumResult is the result of a SumAggregation. Without matching records the sum
// is 0.
type SumResult struct {
	Name string  `json:"name"`
	Sum  float64 `json:"sum"`
}

// CountResult is the result of a CountAggregation.
type CountResult struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// MinResult is the result of a MinAggregation.
type MinResult struct {
	Name string  `json:"name"`
	Min  Numeric `json:"min"`
}

// MaxResult is the result of a MaxAggregation.
type MaxResult struct {
	Name string  `json:"name"`
	Max  Numeric `json:"max"`
}

// StatsResult is the result of a StatsAggregation. Without matching records
// there are no values, see Numeric.IsNull.
type StatsResult struct {
	Name string  `json:"name"`
	Min  Numeric `json:"min"`
	Max  Numeric `json:"max"`
	Avg  Numeric `json:"avg"`
	Sum  Numeric `json:"sum"`
}

// TermsResult is the result of a TermsAggregation.
type TermsResult struct {
	Name    string   `json:"name"`
	Buckets []Bucket `json:"buckets"`
}

// HistogramResult is the result of a HistogramAggregation. The buckets are
// ordered by date unless WithSorting was used.
//
// If the aggregation has a nested TermsAggregation, HistogramAggregation or
// EntityAggregation, Shopware can split an interval into several buckets with
// the same key. Each of them counts only a part of the records and holds one or
// more of the nested buckets or entities. Always add up all buckets with the
// same key:
//
//	perMonth := map[string]int{}
//	for _, bucket := range months.Buckets {
//		perMonth[bucket.Key] += bucket.Count
//	}
type HistogramResult struct {
	Name    string   `json:"name"`
	Buckets []Bucket `json:"buckets"`
}

// RangeResult is the result of a RangeAggregation: the number of records by
// the key of the range.
type RangeResult struct {
	Name   string         `json:"name"`
	Ranges map[string]int `json:"ranges"`
}

// UnmarshalJSON also reads ranges that PHP sent as a list, because there are
// none or because their keys are "0", "1" and so on.
func (r *RangeResult) UnmarshalJSON(data []byte) error {
	var result struct {
		Name   string          `json:"name"`
		Ranges json.RawMessage `json:"ranges"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	ranges, err := decodeMap[int](result.Ranges)
	if err != nil {
		return err
	}
	r.Name, r.Ranges = result.Name, ranges
	return nil
}

// EntityResult is the result of an EntityAggregation. To read the entities into
// your own type, use Decode instead of GetEntity:
//
//	var brands struct {
//		Entities []Manufacturer `json:"entities"`
//	}
//	err := results.Decode("brands", &brands)
type EntityResult struct {
	Name     string            `json:"name"`
	Entities []json.RawMessage `json:"entities"`
}

// Bucket is one group of a TermsResult or HistogramResult.
type Bucket struct {
	// Key is the value the records have in common. Shopware sends an empty
	// string for records without a value.
	Key string

	// Count is the number of records in the bucket.
	Count int

	// Nested holds the result of the aggregation added with WithNested. Read
	// it by its name, for example bucket.Nested.GetSum("revenue").
	Nested AggregationResults
}

// UnmarshalJSON reads the bucket and finds the nested result.
func (b *Bucket) UnmarshalJSON(data []byte) error {
	// Not a struct: encoding/json ignores the case of its fields and would read
	// a nested result "Count" as the count.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}

	var bucket Bucket
	if err := unmarshalField(fields, "key", &bucket.Key); err != nil {
		return err
	}
	if err := unmarshalField(fields, typeCount, &bucket.Count); err != nil {
		return err
	}
	for name, raw := range fields {
		// The result stands next to the other fields of the bucket, under its
		// own name, and repeats that name inside.
		var result struct {
			Name string `json:"name"`
		}
		if isBucketField(name) || json.Unmarshal(raw, &result) != nil || result.Name != name {
			continue
		}
		if bucket.Nested == nil {
			bucket.Nested = AggregationResults{}
		}
		bucket.Nested[name] = raw
	}
	*b = bucket
	return nil
}

// MarshalJSON writes the bucket the way Shopware sends it, with the nested
// result next to the other fields.
func (b Bucket) MarshalJSON() ([]byte, error) {
	body := map[string]any{"key": b.Key, typeCount: b.Count}
	for name, raw := range b.Nested {
		body[name] = raw
	}
	return json.Marshal(body)
}

func unmarshalField(fields map[string]json.RawMessage, name string, target any) error {
	raw, ok := fields[name]
	if !ok {
		return nil
	}
	return json.Unmarshal(raw, target)
}

// isBucketField reports whether Shopware uses the name inside the bucket. It
// removes "result" from every bucket.
func isBucketField(name string) bool {
	switch name {
	case "key", typeCount, "result", "extensions", "apiAlias":
		return true
	default:
		return false
	}
}

// decodeMap decodes a PHP array with string keys. PHP writes it as a list when
// it is empty or when its keys are 0, 1, 2 and so on.
func decodeMap[V any](data []byte) (map[string]V, error) {
	if len(data) > 0 && data[0] == '[' {
		var list []V
		if err := json.Unmarshal(data, &list); err != nil {
			return nil, err
		}
		values := make(map[string]V, len(list))
		for i, value := range list {
			values[strconv.Itoa(i)] = value
		}
		return values, nil
	}

	var values map[string]V
	if err := json.Unmarshal(data, &values); err != nil {
		return nil, err
	}
	return values, nil
}

func orNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
