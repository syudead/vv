package httpapi

import (
	"net/http"
	"testing"

	"github.com/syudead/vv/internal/httpapi/gen"
)

// assertTalliesMatchListTotals checks each tally against the total the list gives for its filter alone.
func assertTalliesMatchListTotals(t *testing.T, get func(target string) gen.TagList, tallies gen.TagTallies) {
	t.Helper()
	for _, tc := range []struct {
		query string
		got   int
	}{
		{"tentative=true", tallies.Tentative},
		{"kind=none", tallies.NoKind},
		{"unused=true", tallies.Unused},
	} {
		if total := get("/api/tags?limit=1&" + tc.query).Total; tc.got != total {
			t.Errorf("tally for %s = %d, want the list's total %d", tc.query, tc.got, total)
		}
	}
}

func TestTagTalliesEqualTheLocalListTotals(t *testing.T) {
	f := newGuestFixture(t, true)
	// The fixture's tag is used without a kind; 猫 is unused with a kind; 仮 is tentative on c without a kind.
	cat := tagOn(t, f, "猫")
	kindOn(t, f, "動物", cat.ID)
	f.addTentativeTag(t, "c", "仮")

	tallies := decode[gen.TagTallies](t, f.ownerRequest(http.MethodGet, "/api/tags/tallies", ""))
	if want := (gen.TagTallies{Tentative: 1, NoKind: 2, Unused: 1}); tallies != want {
		t.Errorf("tallies = %+v, want %+v", tallies, want)
	}
	assertTalliesMatchListTotals(t, func(target string) gen.TagList {
		return decode[gen.TagList](t, f.ownerRequest(http.MethodGet, target, ""))
	}, tallies)
}
