package query

import (
	"fmt"
	"math"

	"github.com/bitmagnet-io/bitmagnet/internal/model"
)

const (
	// MaxSearchLimit caps the page size a search request may ask for. An
	// unset limit stays unbounded because internal handlers rely on that;
	// an explicit limit above the cap is normalized down to it.
	MaxSearchLimit uint = 200
	// MaxSearchOffset caps how deep a search may page, bounding the cost of
	// large OFFSET scans.
	MaxSearchOffset uint = 1_000_000
)

type SearchParams struct {
	QueryString       model.NullString
	Limit             model.NullUint
	Page              model.NullUint
	Offset            model.NullUint
	TotalCount        model.NullBool
	HasNextPage       model.NullBool
	Cached            model.NullBool
	AggregationBudget model.NullFloat64
}

// pagination normalizes limit/page/offset into the values applied to the
// query. It fails when the requested offset would exceed MaxSearchOffset or
// when page*limit would overflow, so callers surface a bad request instead of
// running an unbounded scan.
func (s SearchParams) pagination() (limit uint, offset uint, err error) {
	if s.Limit.Valid {
		limit = s.Limit.Uint
		if limit > MaxSearchLimit {
			limit = MaxSearchLimit
		}
	}

	if s.Page.Valid && s.Page.Uint > 0 && limit > 0 {
		if s.Page.Uint-1 > math.MaxUint/limit {
			return 0, 0, fmt.Errorf("pagination offset overflow: page %d with limit %d", s.Page.Uint, limit)
		}
		offset = (s.Page.Uint - 1) * limit
	}

	if s.Offset.Valid {
		if offset > math.MaxUint-s.Offset.Uint {
			return 0, 0, fmt.Errorf("pagination offset overflow: offset %d", s.Offset.Uint)
		}
		offset += s.Offset.Uint
	}

	if offset > MaxSearchOffset {
		return 0, 0, fmt.Errorf("pagination offset %d exceeds the maximum of %d", offset, MaxSearchOffset)
	}

	return limit, offset, nil
}

func (s SearchParams) Option() Option {
	limit, offset, err := s.pagination()
	if err != nil {
		// Surface the failure when the option is applied instead of panicking.
		return func(OptionBuilder) (OptionBuilder, error) {
			return nil, err
		}
	}

	var options []Option
	if s.QueryString.Valid {
		options = append(options, SearchString(s.QueryString.String), OrderByQueryStringRank())
	}

	if s.Limit.Valid {
		options = append(options, Limit(limit))
	}

	if offset > 0 {
		options = append(options, Offset(offset))
	}

	if s.TotalCount.Valid {
		options = append(options, WithTotalCount(s.TotalCount.Bool))
	}

	if s.HasNextPage.Valid {
		options = append(options, WithHasNextPage(s.HasNextPage.Bool))
	}

	if s.Cached.Valid {
		if s.Cached.Bool {
			options = append(options, Cached())
		} else {
			options = append(options, CacheWarm())
		}
	}

	if s.AggregationBudget.Valid {
		options = append(options, WithAggregationBudget(s.AggregationBudget.Float64))
	}

	return Options(options...)
}
