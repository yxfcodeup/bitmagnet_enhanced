package query

import (
	"math"
	"testing"

	"github.com/bitmagnet-io/bitmagnet/internal/model"
	"github.com/stretchr/testify/require"
)

func TestSearchPaginationClampsLimit(t *testing.T) {
	limit, offset, err := SearchParams{Limit: model.NewNullUint(1_000_000)}.pagination()
	require.NoError(t, err)
	require.Equal(t, MaxSearchLimit, limit)
	require.Zero(t, offset)

	limit, _, err = SearchParams{Limit: model.NewNullUint(200)}.pagination()
	require.NoError(t, err)
	require.Equal(t, uint(200), limit, "a limit at the cap is unchanged")

	limit, _, err = SearchParams{Limit: model.NewNullUint(0)}.pagination()
	require.NoError(t, err)
	require.Zero(t, limit, "an explicit zero limit keeps the count-only semantics")

	limit, _, err = SearchParams{}.pagination()
	require.NoError(t, err)
	require.Zero(t, limit, "an unset limit stays unbounded")
}

func TestSearchPaginationOffsetGuards(t *testing.T) {
	_, _, err := SearchParams{
		Page:  model.NewNullUint(math.MaxUint),
		Limit: model.NewNullUint(20),
	}.pagination()
	require.Error(t, err, "page * limit must not overflow")

	_, _, err = SearchParams{Offset: model.NewNullUint(MaxSearchOffset + 1)}.pagination()
	require.Error(t, err, "offset beyond the cap is rejected")

	limit, offset, err := SearchParams{
		Page:   model.NewNullUint(2),
		Limit:  model.NewNullUint(20),
		Offset: model.NewNullUint(5),
	}.pagination()
	require.NoError(t, err)
	require.Equal(t, uint(20), limit)
	require.Equal(t, uint(25), offset, "(page-1)*limit + offset")
}

func TestSearchOptionPropagatesPaginationError(t *testing.T) {
	opt := SearchParams{Offset: model.NewNullUint(MaxSearchOffset + 1)}.Option()
	_, err := opt(nil)
	require.Error(t, err, "an invalid pagination must fail when the option is applied, not panic")
}
