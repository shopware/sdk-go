package dal

import (
	"slices"
	"strconv"
)

const (
	aggregationTerms     = "terms"
	aggregationHistogram = "histogram"
	aggregationRange     = "range"
	aggregationFilter    = "filter"
	aggregationEntity    = "entity"
)

// Aggregation calculates a value over all records that match the filters of a
// criteria, not only over the records of the page. Create it with a function
// of this package, such as SumAggregation. The zero value is an error when the
// criteria is encoded.
//
// If a filter or the aggregation uses a to-many association, for example
// "lineItems.type", Shopware reads a record once per associated record that
// matches. Sums, averages and the counts of buckets are then too high or wrong.
type Aggregation struct {
	kind     string
	name     string
	field    string
	entity   string
	interval Interval
	format   string
	timeZone string
	limit    *int
	filters  []Filter
	ranges   []numberRange
	sorting  *Sorting
	nested   []Aggregation // at most one
}

// AvgAggregation calculates the average of a field. Read it with GetAvg.
func AvgAggregation(name, field string) Aggregation {
	return Aggregation{kind: "avg", name: name, field: field}
}

// SumAggregation calculates the sum of a field. Read it with GetSum.
func SumAggregation(name, field string) Aggregation {
	return Aggregation{kind: "sum", name: name, field: field}
}

// CountAggregation counts the different values of a field. Records without a
// value are not counted. Read it with GetCount.
func CountAggregation(name, field string) Aggregation {
	return Aggregation{kind: typeCount, name: name, field: field}
}

// MinAggregation finds the smallest value of a field. Read it with GetMin.
func MinAggregation(name, field string) Aggregation {
	return Aggregation{kind: "min", name: name, field: field}
}

// MaxAggregation finds the largest value of a field. Read it with GetMax.
func MaxAggregation(name, field string) Aggregation {
	return Aggregation{kind: "max", name: name, field: field}
}

// StatsAggregation calculates minimum, maximum, average and sum of a field.
// Read it with GetStats.
func StatsAggregation(name, field string) Aggregation {
	return Aggregation{kind: "stats", name: name, field: field}
}

// EntityAggregation loads the different entities a field points to, for
// example all manufacturers of the products found:
//
//	dal.EntityAggregation("manufacturers", "manufacturerId", "product_manufacturer")
//
// Read it with GetEntity.
func EntityAggregation(name, field, entity string) Aggregation {
	return Aggregation{kind: aggregationEntity, name: name, field: field, entity: entity}
}

// FilterAggregation runs another aggregation only over the records that also
// match the filters:
//
//	dal.FilterAggregation("only-completed",
//		[]dal.Filter{dal.Equals("stateMachineState.technicalName", "completed")},
//		dal.SumAggregation("completed", "amountTotal"),
//	)
//
// Shopware returns the result under the name of the nested aggregation. Here it
// is read with GetSum("completed"); there is no result "only-completed".
//
// It is an error when the criteria is encoded if there are no filters, or if the
// aggregation is used in WithNested.
func FilterAggregation(name string, filters []Filter, nested Aggregation) Aggregation {
	return Aggregation{kind: aggregationFilter, name: name, filters: slices.Clone(filters), nested: []Aggregation{nested}}
}

// TermsAggregation groups the records by the value of a field and counts them.
// The options are WithNested, WithSorting and WithLimit. Read it with
// GetTerms.
//
//	dal.TermsAggregation("top-customers", "orderCustomer.customerId",
//		dal.WithSorting(dal.Sort("_count", dal.DESC)),
//		dal.WithLimit(10),
//		dal.WithNested(dal.SumAggregation("revenue", "amountTotal")),
//	)
func TermsAggregation(name, field string, opts ...TermsOption) Aggregation {
	a := Aggregation{kind: aggregationTerms, name: name, field: field}
	for _, opt := range opts {
		if opt != nil {
			opt.applyToTerms(&a)
		}
	}
	return a
}

// Interval is the length of time one bucket of a histogram covers.
type Interval string

// Intervals of HistogramAggregation.
const (
	IntervalMinute  Interval = "minute"
	IntervalHour    Interval = "hour"
	IntervalDay     Interval = "day"
	IntervalWeek    Interval = "week" // wrong at New Year up to Shopware 6.7: 2025-12-30 is in week 1 of 2025
	IntervalMonth   Interval = "month"
	IntervalQuarter Interval = "quarter"
	IntervalYear    Interval = "year"
)

func (i Interval) valid() bool {
	switch i {
	case IntervalMinute, IntervalHour, IntervalDay, IntervalWeek, IntervalMonth, IntervalQuarter, IntervalYear:
		return true
	default:
		return false
	}
}

// HistogramAggregation groups the records by a date field and counts them. The
// options are WithNested, WithSorting, WithFormat and WithTimeZone. Read it
// with GetHistogram.
//
// The key of a bucket is the start of the interval, for example
// "2026-06-01 00:00:00" for a month. Weeks and quarters are "2026 23" and
// "2026 2". WithFormat changes the keys. Intervals without records are not
// part of the result.
//
// With a nested TermsAggregation, HistogramAggregation or EntityAggregation,
// Shopware can split an interval into several buckets with the same key.
// HistogramResult shows how to read them.
//
// Shopware counts records without a date in the current interval. If the field
// can be empty, exclude them:
//
//	criteria.AddFilter(dal.Not(dal.Equals("releaseDate", nil)))
func HistogramAggregation(name, field string, interval Interval, opts ...HistogramOption) Aggregation {
	a := Aggregation{kind: aggregationHistogram, name: name, field: field, interval: interval}
	for _, opt := range opts {
		if opt != nil {
			opt.applyToHistogram(&a)
		}
	}
	return a
}

// AggregationRange is one range of a RangeAggregation. From and To are numbers;
// nil means that this side is open. From belongs to the range, To does not.
type AggregationRange struct {
	// Key is the name of the range in the result. Without it Shopware uses
	// the bounds, for example "0-100", "*-100" or "100-*".
	Key  string
	From any
	To   any
}

// RangeAggregation counts the records in each range of a number field:
//
//	dal.RangeAggregation("stock-levels", "stock",
//		dal.AggregationRange{Key: "low", To: 10},
//		dal.AggregationRange{Key: "high", From: 10},
//	)
//
// Read it with GetRange. No range, or a range without bounds, is an error when
// the criteria is encoded.
func RangeAggregation(name, field string, ranges ...AggregationRange) Aggregation {
	list := make([]numberRange, len(ranges))
	for i, r := range ranges {
		list[i] = numberRange{key: r.Key, from: optional(r.From), to: optional(r.To)}
	}
	return Aggregation{kind: aggregationRange, name: name, field: field, ranges: list}
}

// numberRange is an encoded AggregationRange.
type numberRange struct {
	key      string
	from, to scalar
}

// TermsOption is an optional setting of TermsAggregation.
type TermsOption interface{ applyToTerms(a *Aggregation) }

// HistogramOption is an optional setting of HistogramAggregation.
type HistogramOption interface{ applyToHistogram(a *Aggregation) }

// BucketOption is an optional setting of both TermsAggregation and
// HistogramAggregation.
type BucketOption interface {
	TermsOption
	HistogramOption
}

type (
	bucketOption    func(a *Aggregation)
	termsOption     func(a *Aggregation)
	histogramOption func(a *Aggregation)
)

func (o bucketOption) applyToTerms(a *Aggregation)        { o(a) }
func (o bucketOption) applyToHistogram(a *Aggregation)    { o(a) }
func (o termsOption) applyToTerms(a *Aggregation)         { o(a) }
func (o histogramOption) applyToHistogram(a *Aggregation) { o(a) }

// WithNested runs another aggregation for each bucket. Read the result with
// Bucket.Nested.
//
// A bucket has only one nested aggregation; a second WithNested is an error
// when the criteria is encoded. For several values of one field use
// StatsAggregation, otherwise add another aggregation to the criteria.
//
// A FilterAggregation cannot be nested here and is an error when the criteria is
// encoded: Shopware would also apply its filters to the buckets. Put it around
// this aggregation, or add a second aggregation without the filter to the
// criteria if you need both numbers.
//
// The names "key", "count", "result", "extensions" and "apiAlias" are an error
// too, because Shopware uses them in the bucket.
func WithNested(nested Aggregation) BucketOption {
	return bucketOption(func(a *Aggregation) { a.nested = append(a.nested, nested) })
}

// WithSorting sorts the buckets by "_count", the number of records in a bucket,
// or by the field of the aggregation. For another field Shopware takes the value
// of any record in the bucket. CountSort does not work here and is an error when
// the criteria is encoded.
//
// Shopware cannot sort by the nested result. For the ten customers with the
// highest revenue, leave out WithLimit and sort the buckets in Go.
//
// If the nested aggregation has buckets too or is an EntityAggregation, Shopware
// sorts the pairs of an outer and an inner bucket, so the first bucket is not
// always the largest. Sort the result in Go then.
func WithSorting(sorting Sorting) BucketOption {
	return bucketOption(func(a *Aggregation) { a.sorting = &sorting })
}

// WithLimit sets the maximum number of buckets. It must be at least 1. If the
// nested aggregation has buckets too or is an EntityAggregation, Shopware limits
// the number of pairs of an outer and an inner bucket.
func WithLimit(limit int) TermsOption {
	return termsOption(func(a *Aggregation) { a.limit = &limit })
}

// WithFormat sets the format of the bucket keys, in the notation of the PHP
// function date, for example "Y-m". Shopware formats the earliest date in the
// bucket, so do not use a format that is more exact than the interval: with
// IntervalMonth, "Y-m-d" is the day of the first record.
func WithFormat(format string) HistogramOption {
	return histogramOption(func(a *Aggregation) { a.format = format })
}

// WithTimeZone sets the time zone in which the intervals start, for example
// "Europe/Berlin". The default is UTC. Up to Shopware 6.7 a shop ignores it
// unless SHOPWARE_DBAL_TIMEZONE_SUPPORT_ENABLED is set.
func WithTimeZone(timeZone string) HistogramOption {
	return histogramOption(func(a *Aggregation) { a.timeZone = timeZone })
}

// MarshalJSON writes the aggregation as Shopware expects it.
func (a Aggregation) MarshalJSON() ([]byte, error) { return marshal(a) }

func (a Aggregation) payload(path string) (map[string]any, error) {
	if a.kind == "" {
		return nil, invalid(path, "empty Aggregation, create it with a function such as dal.SumAggregation")
	}

	body := map[string]any{keyType: a.kind, "name": a.name}
	if a.kind != aggregationFilter {
		body["field"] = a.field
	}

	var err error
	switch a.kind {
	case aggregationEntity:
		body["definition"] = a.entity
	case aggregationRange:
		body["ranges"], err = a.rangeList(path + "/ranges")
	case aggregationFilter:
		if len(a.filters) == 0 {
			return nil, invalid(path+"/filter", "filter aggregation %q without filters", a.name)
		}
		body["filter"], err = payloads(path+"/filter", a.filters)
	case aggregationTerms:
		if a.limit != nil {
			if *a.limit < 1 {
				return nil, invalid(path+"/limit", "the limit must be at least 1, got %d", *a.limit)
			}
			body["limit"] = *a.limit
		}
	case aggregationHistogram:
		if !a.interval.valid() {
			return nil, invalid(path+"/interval", "unknown interval %q, use a constant such as dal.IntervalDay", a.interval)
		}
		body["interval"] = a.interval
		if a.format != "" {
			body["format"] = a.format
		}
		if a.timeZone != "" {
			body["timeZone"] = a.timeZone
		}
	}
	if err != nil {
		return nil, err
	}
	if err = a.addOptions(body, path); err != nil {
		return nil, err
	}
	return body, nil
}

// addOptions adds the sorting and the nested aggregation.
func (a Aggregation) addOptions(body map[string]any, path string) error {
	if a.sorting != nil {
		if a.sorting.count {
			// Shopware would sort by the field itself.
			return invalid(path+"/sort", "CountSort does not work in an aggregation, use dal.Sort(\"_count\", ...)")
		}
		sorting, err := a.sorting.payload(path + "/sort")
		if err != nil {
			return err
		}
		body["sort"] = sorting
	}

	if len(a.nested) == 0 {
		return nil
	}
	if len(a.nested) > 1 {
		return invalid(path+"/aggregation", "aggregation %q has %d nested aggregations, only one is possible", a.name, len(a.nested))
	}
	nested, err := a.nested[0].payload(path + "/aggregation")
	if err != nil {
		return err
	}
	if a.hasBuckets() {
		if inner := a.nested[0]; inner.kind == aggregationFilter {
			// Shopware would add the filters to the whole query.
			return invalid(path+"/aggregation", "the filters of %q would also remove records from the buckets of %q, "+
				"put the filter aggregation around %q", inner.name, a.name, a.name)
		}
		if name := a.nested[0].name; isBucketField(name) {
			return invalid(path+"/aggregation", "the name %q is a field of the bucket, use another name", name)
		}
		for inner := a.nested; len(inner) > 0; inner = inner[0].nested {
			if inner[0].hasBuckets() && inner[0].name == a.name {
				// Shopware would mix up the keys of the inner and outer buckets.
				return invalid(path+"/aggregation", "the name %q is used twice", a.name)
			}
		}
	}
	body["aggregation"] = nested
	return nil
}

func (a Aggregation) hasBuckets() bool {
	return a.kind == aggregationTerms || a.kind == aggregationHistogram
}

func (a Aggregation) rangeList(path string) ([]map[string]any, error) {
	if len(a.ranges) == 0 {
		return nil, invalid(path, "range aggregation %q without ranges", a.name)
	}

	list := make([]map[string]any, len(a.ranges))
	keys := map[string]bool{}
	for i, r := range a.ranges {
		rangePath := path + "/" + strconv.Itoa(i)
		if !r.from.isSet() && !r.to.isSet() {
			return nil, invalid(rangePath, "range without bounds")
		}
		if keys[r.key] {
			return nil, invalid(rangePath, "the key %q is used twice", r.key)
		}

		body := map[string]any{}
		if r.key != "" {
			keys[r.key] = true
			body["key"] = r.key
		}
		for _, bound := range []struct {
			key   string
			value scalar
		}{{"from", r.from}, {"to", r.to}} {
			if !bound.value.isSet() {
				continue
			}
			raw, err := bound.value.encode(rangePath + "/" + bound.key)
			if err != nil {
				return nil, err
			}
			if raw[0] != '-' && (raw[0] < '0' || raw[0] > '9') {
				// Shopware would convert it to 0.
				return nil, invalid(rangePath+"/"+bound.key, "the bound must be a number, got %s", raw)
			}
			body[bound.key] = raw
		}
		list[i] = body
	}
	return list, nil
}

// resultName is the name Shopware returns the result under: for a filter
// aggregation that of the nested aggregation.
func (a Aggregation) resultName() string {
	if a.kind == aggregationFilter {
		return a.nested[0].resultName()
	}
	return a.name
}

// checkNames reports aggregations that would overwrite each other. Shopware
// keeps only the last aggregation with a name and only the last result with a
// name.
func checkNames(path string, aggregations []Aggregation) error {
	names, results := map[string]bool{}, map[string]bool{}
	for i, a := range aggregations {
		if names[a.name] {
			return invalid(path+"/"+strconv.Itoa(i), "the name %q is used twice", a.name)
		}
		if results[a.resultName()] {
			return invalid(path+"/"+strconv.Itoa(i), "the result name %q is used twice", a.resultName())
		}
		names[a.name], results[a.resultName()] = true, true
	}
	return nil
}
