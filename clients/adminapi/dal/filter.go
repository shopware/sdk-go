package dal

import (
	"encoding/json"
	"slices"
	"strconv"
)

const (
	filterEqualsAny = "equalsAny"
	filterEqualsAll = "equalsAll"
	filterRange     = "range"
	filterMulti     = "multi"
	filterNot       = "not"
)

// Operator says how the filters of a group are combined.
type Operator string

// Operators for Multi.
const (
	OperatorAnd Operator = "AND"
	OperatorOr  Operator = "OR"
)

// Scalar is a single value: a string, a bool or a number.
type Scalar interface {
	~string | ~bool |
		~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 |
		~float32 | ~float64
}

// Filter is one condition of a search. Create it with a function of this
// package, such as Equals, Range or And. The zero value is an error when the
// criteria is encoded.
//
// A field of an associated entity is written with dots, for example
// "manufacturer.name". The association does not have to be added to the
// criteria for that.
type Filter struct {
	kind     string
	field    string
	value    scalar
	values   []scalar
	bounds   bounds
	operator Operator
	filters  []Filter
}

// Equals matches records whose field has the value. A nil value matches
// records without a value.
//
// The value is a string, a bool, a number or a time.Time (see "Dates" in the
// package documentation), or a pointer to one, which is read right away. A nil
// pointer is an error when the criteria is encoded: add the filter only if the
// value is set. For a list of values use EqualsAny.
func Equals(field string, value any) Filter {
	return Filter{kind: "equals", field: field, value: newScalar(value)}
}

// EqualsAny matches records whose field has one of the values:
//
//	dal.EqualsAny("id", ids...)
//
// Without values it is an error when the criteria is encoded, so an empty
// selection never matches something else than intended.
func EqualsAny[V Scalar](field string, values ...V) Filter {
	return Filter{kind: filterEqualsAny, field: field, values: newScalars(values)}
}

// EqualsAll matches records that have every one of the values. It is meant for
// lists of associated entities, for example products with both properties:
//
//	dal.EqualsAll("properties.id", redID, largeID)
//
// Without values it is an error when the criteria is encoded.
func EqualsAll[V Scalar](field string, values ...V) Filter {
	return Filter{kind: filterEqualsAll, field: field, values: newScalars(values)}
}

// Contains matches records whose field contains the text.
func Contains(field, value string) Filter {
	return Filter{kind: "contains", field: field, value: newScalar(value)}
}

// Prefix matches records whose field starts with the text.
func Prefix(field, value string) Filter {
	return Filter{kind: "prefix", field: field, value: newScalar(value)}
}

// Suffix matches records whose field ends with the text.
func Suffix(field, value string) Filter {
	return Filter{kind: "suffix", field: field, value: newScalar(value)}
}

// RangeParams are the bounds of a Range filter. A bound is a number, a string
// or a time.Time (see "Dates" in the package documentation), or a pointer to
// one, which Range reads right away. A bound that is left out is not set; 0 is a
// bound, and a nil pointer is an error when the criteria is encoded.
type RangeParams struct {
	GT  any // greater than
	GTE any // greater than or equal
	LT  any // less than
	LTE any // less than or equal
}

// bounds are the encoded RangeParams.
type bounds struct{ gt, gte, lt, lte scalar }

// Range matches records whose field is inside the bounds:
//
//	dal.Range("stock", dal.RangeParams{GTE: 1, LT: 100})
//
// It is an error when the criteria is encoded if no bound is set, or if both
// GT and GTE or both LT and LTE are set: Shopware would ignore the second.
func Range(field string, params RangeParams) Filter {
	return Filter{kind: filterRange, field: field, bounds: bounds{
		gt:  optional(params.GT),
		gte: optional(params.GTE),
		lt:  optional(params.LT),
		lte: optional(params.LTE),
	}}
}

// Multi combines filters with an operator. And and Or are short forms.
//
// A group without filters is an error when the criteria is encoded: for
// Shopware it is no condition, so it would match every record.
func Multi(operator Operator, filters ...Filter) Filter {
	return Filter{kind: filterMulti, operator: operator, filters: slices.Clone(filters)}
}

// Not matches records that the filter does not match. Use And or Or to exclude
// a combination:
//
//	dal.Not(a)             // not a
//	dal.Not(dal.Or(a, b))  // neither a nor b
//	dal.Not(dal.And(a, b)) // not both, but one of them is possible
//
// Records without a value in the field match Not(Equals(...)). They do not match
// Not with Contains, Prefix, Suffix or Range, and before Shopware 6.7.11.0 also
// not with EqualsAny. To always include them, say so:
//
//	dal.Or(
//		dal.Equals("manufacturerId", nil),
//		dal.Not(dal.EqualsAny("manufacturerId", ids...)),
//	)
func Not(filter Filter) Filter {
	if filter.kind == filterMulti {
		// Shopware combines the filters of a "not" itself.
		filter.kind = filterNot
		return filter
	}
	return Filter{kind: filterNot, operator: OperatorAnd, filters: []Filter{filter}}
}

// And matches records for which all filters are true. Without filters it is an
// error, like Multi.
func And(filters ...Filter) Filter { return Multi(OperatorAnd, filters...) }

// Or matches records for which at least one filter is true. Without filters it
// is an error, like Multi.
func Or(filters ...Filter) Filter { return Multi(OperatorOr, filters...) }

// MarshalJSON writes the filter as Shopware expects it.
func (f Filter) MarshalJSON() ([]byte, error) { return marshal(f) }

func (f Filter) payload(path string) (map[string]any, error) {
	switch f.kind {
	case "":
		return nil, invalid(path, "empty Filter, create it with a function such as dal.Equals")
	case filterMulti, filterNot:
		queries, err := f.queries(path)
		if err != nil {
			return nil, err
		}
		return map[string]any{keyType: f.kind, "operator": f.operator, "queries": queries}, nil
	}

	body := map[string]any{keyType: f.kind, "field": f.field}
	var err error
	switch f.kind {
	case filterEqualsAny, filterEqualsAll:
		body["value"], err = f.list(path)
	case filterRange:
		body["parameters"], err = f.parameters(path)
	default:
		body["value"], err = f.value.encode(path + "/value")
	}
	if err != nil {
		return nil, err
	}
	return body, nil
}

func (f Filter) queries(path string) ([]map[string]any, error) {
	if f.operator != OperatorAnd && f.operator != OperatorOr {
		return nil, invalid(path, "unknown operator %q, use dal.OperatorAnd or dal.OperatorOr", f.operator)
	}
	if len(f.filters) == 0 {
		return nil, invalid(path, "group without filters, it would match every record")
	}
	return payloads(path+"/queries", f.filters)
}

func (f Filter) list(path string) ([]json.RawMessage, error) {
	if len(f.values) == 0 {
		return nil, invalid(path, "%s filter on %q without values", f.kind, f.field)
	}
	list := make([]json.RawMessage, len(f.values))
	for i, value := range f.values {
		raw, err := value.encode(path + "/value/" + strconv.Itoa(i))
		if err != nil {
			return nil, err
		}
		list[i] = raw
	}
	return list, nil
}

func (f Filter) parameters(path string) (map[string]json.RawMessage, error) {
	b := f.bounds
	switch {
	case !b.gt.isSet() && !b.gte.isSet() && !b.lt.isSet() && !b.lte.isSet():
		return nil, invalid(path, "range filter on %q without bounds", f.field)
	case b.gt.isSet() && b.gte.isSet():
		return nil, invalid(path, "range filter on %q with both GT and GTE", f.field)
	case b.lt.isSet() && b.lte.isSet():
		return nil, invalid(path, "range filter on %q with both LT and LTE", f.field)
	}

	parameters := map[string]json.RawMessage{}
	for _, bound := range []struct {
		key   string
		value scalar
	}{{"gt", b.gt}, {"gte", b.gte}, {"lt", b.lt}, {"lte", b.lte}} {
		if !bound.value.isSet() {
			continue
		}
		raw, err := bound.value.encode(path + "/parameters/" + bound.key)
		if err != nil {
			return nil, err
		}
		parameters[bound.key] = raw
	}
	return parameters, nil
}

// newScalars encodes the values one by one. A []uint8 would otherwise be encoded
// as base64 text instead of a list.
func newScalars[V Scalar](values []V) []scalar {
	list := make([]scalar, len(values))
	for i, value := range values {
		list[i] = newScalar(value)
	}
	return list
}
