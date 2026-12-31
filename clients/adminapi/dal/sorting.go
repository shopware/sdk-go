package dal

// Order is the direction of a sorting.
type Order string

// Directions of a sorting.
const (
	ASC  Order = "ASC"
	DESC Order = "DESC"
)

// Sorting is one sort instruction. Create it with Sort, NaturalSort or
// CountSort. The zero value is an error when the criteria is encoded.
type Sorting struct {
	field   string
	order   Order
	natural bool
	count   bool
}

// Sort sorts by a field. In a search with a term or with scoring queries, the
// field "_score" is the relevance of a record.
func Sort(field string, order Order) Sorting {
	return Sorting{field: field, order: order}
}

// NaturalSort sorts texts with numbers the way people do: "item 2" comes
// before "item 10".
func NaturalSort(field string, order Order) Sorting {
	return Sorting{field: field, order: order, natural: true}
}

// CountSort sorts by the number of associated records, for example products by
// the number of their reviews:
//
//	dal.CountSort("productReviews.id", dal.DESC)
func CountSort(field string, order Order) Sorting {
	return Sorting{field: field, order: order, count: true}
}

// MarshalJSON writes the sorting as Shopware expects it.
func (s Sorting) MarshalJSON() ([]byte, error) { return marshal(s) }

func (s Sorting) payload(path string) (map[string]any, error) {
	if s == (Sorting{}) {
		return nil, invalid(path, "empty Sorting, create it with a function such as dal.Sort")
	}
	if s.order != ASC && s.order != DESC {
		// Shopware would sort ascending.
		return nil, invalid(path, "unknown order %q, use dal.ASC or dal.DESC", s.order)
	}

	body := map[string]any{"field": s.field, "order": s.order}
	if s.natural {
		body["naturalSorting"] = true
	}
	if s.count {
		body[keyType] = typeCount
	}
	return body, nil
}
