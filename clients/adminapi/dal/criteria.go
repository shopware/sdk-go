package dal

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// TotalCountMode says how Shopware counts the records that match a search.
type TotalCountMode string

const (
	// TotalCountNone does not count: the total is the number of records in the
	// response. This is the fastest mode.
	TotalCountNone TotalCountMode = "none"

	// TotalCountExact counts all records that match. It can be slow on large
	// tables.
	TotalCountExact TotalCountMode = "exact"

	// TotalCountNextPages counts only from the requested page on and stops
	// after a few pages. There is a next page if the total is larger than the
	// limit. It is faster than TotalCountExact.
	TotalCountNextPages TotalCountMode = "next-pages"
)

// ScoreQuery is a condition that adds Score to the relevance of the records it
// matches.
type ScoreQuery struct {
	Filter Filter

	// Score is 1 if it is not set.
	Score float64

	// ScoreField is an optional numeric field. The score is multiplied with
	// its value. A record is left out if the result is below the lowest Score
	// of the queries, for example if the field is 0.
	ScoreField string
}

func (q ScoreQuery) payload(path string) (map[string]any, error) {
	filter, err := q.Filter.payload(path + "/query")
	if err != nil {
		return nil, err
	}
	body := map[string]any{"query": filter}
	if q.Score != 0 {
		// Up to 6.6.2.0 a score of 0 would match every record.
		body["score"] = q.Score
	}
	if q.ScoreField != "" {
		body["scoreField"] = q.ScoreField
	}
	return body, nil
}

// Criteria describes a search: which records Shopware returns, in which order,
// and what it loads with them. Everything is optional; an empty criteria
// returns the first records of the entity.
//
// The methods that change a criteria return it, so calls can be chained. A
// mistake is reported when the criteria is encoded, see the package
// documentation.
//
// Do not change a criteria while another goroutine uses it. Use Clone to get
// an independent copy.
//
//nolint:recvcheck // with a pointer receiver on MarshalJSON, a Criteria value would be encoded as {} and match all records
type Criteria struct {
	ids            []string
	idsSet         bool
	page           *int
	limit          *int
	totalCountMode *TotalCountMode
	term           string
	filters        []Filter
	postFilters    []Filter
	queries        []ScoreQuery
	sortings       []Sorting
	aggregations   []Aggregation
	grouping       []string
	fields         []string
	includes       map[string][]string
	excludes       map[string][]string
	associations   map[string]*Criteria

	// association is the quoted name for a criteria returned by GetAssociation.
	association string
}

// NewCriteria returns an empty criteria.
func NewCriteria() *Criteria { return &Criteria{} }

// SetIDs limits the search to the records with these IDs. Shopware then
// ignores the page, the limit and the total count mode and returns all of
// them.
//
// An empty list is an error when the criteria is encoded. Shopware would
// otherwise search all records, for example for an action button that was
// clicked without a selection. Check for that first if you want to show your
// own message.
func (c *Criteria) SetIDs(ids []string) *Criteria {
	c.ids, c.idsSet = slices.Clone(ids), true
	return c
}

// SetPage sets the page to return. The first page is 1. The size of a page is
// the limit, so a later page without SetLimit is an error when the criteria is
// encoded: many versions of Shopware would return the first page again.
//
// Add a sorting that is unique, for example by "id" as the last one. Otherwise
// records can be missing or be on two pages.
func (c *Criteria) SetPage(page int) *Criteria {
	c.page = &page
	return c
}

// SetLimit sets the maximum number of records to return. A shop refuses a
// limit above its own maximum, 500 by default (shopware.api.max_limit).
// Without a limit Shopware uses that maximum.
//
// On an association it limits the associated records of each record. The
// maximum does not apply there.
//
// With SetTerm, AddQuery or CountSort use a limit of at least 2 and take the
// first record: for a limit of 1 Shopware can return any record that matches
// instead of the best one.
func (c *Criteria) SetLimit(limit int) *Criteria {
	c.limit = &limit
	return c
}

// Page returns the page, or 0 if it is not set.
func (c *Criteria) Page() int {
	if c.page == nil {
		return 0
	}
	return *c.page
}

// Limit returns the limit, or 0 if it is not set.
func (c *Criteria) Limit() int {
	if c.limit == nil {
		return 0
	}
	return *c.limit
}

// SetTotalCountMode sets how the matching records are counted. If it is not
// set, Shopware decides: up to 6.7 it does not count, and the total is only the
// number of records in the response. To find out whether there is another page,
// use TotalCountExact or TotalCountNextPages.
func (c *Criteria) SetTotalCountMode(mode TotalCountMode) *Criteria {
	c.totalCountMode = &mode
	return c
}

// SetTerm sets the text for a full-text search. The result is ordered by
// relevance if no sorting is added. An empty text is no condition, so the
// search returns all records.
func (c *Criteria) SetTerm(term string) *Criteria {
	c.term = term
	return c
}

// AddFilter adds conditions. A record must match all of them.
func (c *Criteria) AddFilter(filters ...Filter) *Criteria {
	c.filters = append(c.filters, filters...)
	return c
}

// AddPostFilter adds conditions like AddFilter, but aggregations do not use
// them. That is useful to show how many records other filters would match.
func (c *Criteria) AddPostFilter(filters ...Filter) *Criteria {
	c.postFilters = append(c.postFilters, filters...)
	return c
}

// AddQuery adds conditions that rank the records. A record must match at least
// one of them, and the more it matches, the higher it is in the result.
func (c *Criteria) AddQuery(queries ...ScoreQuery) *Criteria {
	c.queries = append(c.queries, queries...)
	return c
}

// AddSorting adds sortings. The first one counts most.
func (c *Criteria) AddSorting(sortings ...Sorting) *Criteria {
	c.sortings = append(c.sortings, sortings...)
	return c
}

// AddAggregation adds aggregations. Each needs its own name, under which
// AggregationResults returns the result.
func (c *Criteria) AddAggregation(aggregations ...Aggregation) *Criteria {
	c.aggregations = append(c.aggregations, aggregations...)
	return c
}

// AddGrouping returns only one record for each value of the fields.
func (c *Criteria) AddGrouping(fields ...string) *Criteria {
	c.grouping = append(c.grouping, fields...)
	return c
}

// AddFields loads only these fields from the database, which is faster than
// loading the whole entity. A field of an association is written with dots,
// for example "manufacturer.name".
func (c *Criteria) AddFields(fields ...string) *Criteria {
	c.fields = append(c.fields, fields...)
	return c
}

// AddIncludes returns only these fields of an entity. It works for every
// entity in the response, also for associated ones:
//
//	criteria.AddIncludes("product", "id", "name", "manufacturer").
//		AddIncludes("product_manufacturer", "name")
//
// It makes the response smaller, but Shopware still loads the whole entity;
// see AddFields. An entity without fields is an error when the criteria is
// encoded.
func (c *Criteria) AddIncludes(entity string, fields ...string) *Criteria {
	c.includes = appendFields(c.includes, entity, fields)
	return c
}

// AddExcludes leaves these fields of an entity out of the response. It needs
// Shopware 6.7.3.0; older shops ignore it and return the fields. An entity
// without fields is an error when the criteria is encoded.
func (c *Criteria) AddExcludes(entity string, fields ...string) *Criteria {
	c.excludes = appendFields(c.excludes, entity, fields)
	return c
}

// AddAssociation loads associated entities:
//
//	criteria.AddAssociation("orderCustomer", "lineItems.product")
//
// Use dots for several levels: "lineItems.product" loads the line items and
// their products. "lineItems", "product" would be two associations of the
// order. It returns c; use GetAssociation to filter or limit the associated
// entities.
func (c *Criteria) AddAssociation(paths ...string) *Criteria {
	for _, path := range paths {
		c.GetAssociation(path)
	}
	return c
}

// GetAssociation returns the criteria of an association, to filter, sort or
// limit the associated entities. It adds the association if it is missing:
//
//	criteria.GetAssociation("lineItems").
//		SetLimit(10).
//		AddFilter(dal.Equals("type", "product"))
//
// It returns the criteria of the association, not c. Keep c in a variable to
// send it; encoding the criteria of an association on its own is an error.
//
// The filters choose which associated entities are loaded, not which records
// the search returns. For that, add a filter on "lineItems.type" to the
// criteria itself.
func (c *Criteria) GetAssociation(path string) *Criteria {
	current := c
	for name := range strings.SplitSeq(path, ".") {
		next, ok := current.associations[name]
		if !ok {
			next = &Criteria{association: strconv.Quote(name)}
			if current.associations == nil {
				current.associations = map[string]*Criteria{}
			}
			current.associations[name] = next
		}
		current = next
	}
	return current
}

// Clone returns a deep copy: changing the copy never changes c. The copy of a
// nil criteria is an empty criteria.
func (c *Criteria) Clone() *Criteria {
	if c == nil {
		return NewCriteria()
	}

	// Filters, sortings and aggregations cannot be changed after they were
	// created, so copying the lists is enough. The same goes for the pointers:
	// the setters replace them.
	clone := *c
	clone.ids = slices.Clone(c.ids)
	clone.filters = slices.Clone(c.filters)
	clone.postFilters = slices.Clone(c.postFilters)
	clone.queries = slices.Clone(c.queries)
	clone.sortings = slices.Clone(c.sortings)
	clone.aggregations = slices.Clone(c.aggregations)
	clone.grouping = slices.Clone(c.grouping)
	clone.fields = slices.Clone(c.fields)
	clone.includes = cloneFields(c.includes)
	clone.excludes = cloneFields(c.excludes)
	clone.associations = maps.Clone(c.associations)
	for name, association := range clone.associations {
		clone.associations[name] = association.Clone()
	}
	return &clone
}

// MarshalJSON writes the body of a search request. Parts that are not set are
// left out.
//
// encoding/json writes a nil *Criteria as null without calling this method.
func (c Criteria) MarshalJSON() ([]byte, error) {
	if c.association != "" {
		// The end of a chain such as NewCriteria().AddFilter(...).GetAssociation(...).
		return nil, invalid("", "this is the criteria of the association %s, not of the search; "+
			"keep the result of NewCriteria in a variable and send that", c.association)
	}
	return marshal(&c)
}

// UnmarshalJSON always returns an error. A criteria can only be written:
// decoding would lose its content, and an empty criteria matches every record.
// To send a criteria you received as JSON, pass it to client.Post as
// json.RawMessage.
func (c *Criteria) UnmarshalJSON([]byte) error {
	return invalid("", "a Criteria cannot be read from JSON, send the JSON itself as json.RawMessage")
}

func (c *Criteria) payload(path string) (map[string]any, error) {
	body := map[string]any{}

	if c.idsSet {
		if len(c.ids) == 0 {
			return nil, invalid(path+"/ids", "SetIDs was called without IDs, the search would return all records")
		}
		body["ids"] = c.ids
	}
	if c.page != nil {
		if *c.page > 1 && c.limit == nil && !c.idsSet {
			return nil, invalid(path+"/page", "page %d needs a limit, use SetLimit", *c.page)
		}
		body["page"] = *c.page
	}
	if c.limit != nil {
		body["limit"] = *c.limit
	}
	if c.totalCountMode != nil {
		switch mode := *c.totalCountMode; mode {
		case TotalCountNone, TotalCountExact, TotalCountNextPages:
			body["total-count-mode"] = mode
		default:
			// Shopware would not count.
			return nil, invalid(path+"/total-count-mode", "unknown mode %q, use a constant such as dal.TotalCountExact", mode)
		}
	}
	if c.term != "" {
		body["term"] = c.term
	}
	if len(c.grouping) > 0 {
		body["grouping"] = c.grouping
	}
	if len(c.fields) > 0 {
		body["fields"] = c.fields
	}

	err := cmp.Or(
		addParts(body, path, "filter", c.filters),
		addParts(body, path, "post-filter", c.postFilters),
		addParts(body, path, "query", c.queries),
		addParts(body, path, "sort", c.sortings),
		addParts(body, path, "aggregations", c.aggregations),
		checkNames(path+"/aggregations", c.aggregations),
		addFieldLists(body, path, "includes", c.includes),
		addFieldLists(body, path, "excludes", c.excludes),
		c.addAssociations(body, path),
	)
	if err != nil {
		return nil, err
	}
	return body, nil
}

func (c *Criteria) addAssociations(body map[string]any, path string) error {
	if len(c.associations) == 0 {
		return nil
	}
	associations := map[string]any{}
	for name, criteria := range c.associations {
		if name == "" {
			return invalid(path+"/associations", "association path with an empty part, use for example \"lineItems.product\"")
		}
		association, err := criteria.payload(path + "/associations/" + name)
		if err != nil {
			return err
		}
		associations[name] = association
	}
	body["associations"] = associations
	return nil
}

func addParts[E encoder](body map[string]any, path, key string, parts []E) error {
	if len(parts) == 0 {
		return nil
	}
	list, err := payloads(path+"/"+key, parts)
	if err != nil {
		return err
	}
	body[key] = list
	return nil
}

// addFieldLists writes the includes or excludes.
func addFieldLists(body map[string]any, path, key string, fields map[string][]string) error {
	if len(fields) == 0 {
		return nil
	}
	for entity, names := range fields {
		if len(names) == 0 {
			// As includes, Shopware would return the entity without any field.
			return invalid(path+"/"+key+"/"+entity, "no fields given")
		}
	}
	body[key] = fields
	return nil
}

func appendFields(fields map[string][]string, entity string, names []string) map[string][]string {
	if fields == nil {
		fields = map[string][]string{}
	}
	fields[entity] = append(fields[entity], names...)
	return fields
}

func cloneFields(fields map[string][]string) map[string][]string {
	clone := maps.Clone(fields)
	for entity, names := range clone {
		clone[entity] = slices.Clone(names)
	}
	return clone
}
