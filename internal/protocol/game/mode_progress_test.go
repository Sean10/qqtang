package game

import (
	"reflect"
	"testing"
)

func TestModeProgressRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		points        uint32
		level         uint16
		current, span uint32
	}{
		{0, 1, 0, 500}, {499, 1, 499, 500}, {500, 2, 0, 1500}, {1250, 2, 750, 1500},
		{2000, 3, 0, 8000}, {10000, 4, 0, 40000}, {50000, 5, 0, 50000}, {100000, 6, 0, 100000},
		{199999, 6, 99999, 100000}, {200000, 7, 1, 1},
	} {
		values := []uint32{tc.points, 800, 40000}
		p, err := NewModeProgress(values)
		if err != nil || len(p) != 3 || p[0] != (PatternPoint{GameMode: 3, PatternLevel: tc.level, PatternPoint: tc.current, LevelValue: tc.span}) ||
			p[1].GameMode != 4 || p[2].GameMode != 6 || !reflect.DeepEqual(ModeTotals(p), values) {
			t.Fatalf("%v => %+v (%v)", values, p, err)
		}
	}
	for _, bad := range [][]uint32{nil, {}, {1, 2}, {1, 2, 3, 4}, {0, 200001, 0}} {
		if _, err := NewModeProgress(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	if !reflect.DeepEqual(ModeTotals(nil), []uint32{0, 0, 0}) {
		t.Fatal("missing initial scores")
	}
}

func TestModeWinClampsCreditsAndPreservesUnrelatedProfiles(t *testing.T) {
	initial, err := NewModeProgress([]uint32{0, 499, 199999})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		rule, points uint32
		want         []uint32
		changed      bool
	}{
		{3, 1000, []uint32{1000, 499, 199999}, true},
		{4, 10, []uint32{0, 509, 199999}, true},
		{6, 1000, []uint32{0, 499, 200000}, true},
		{3, 0, []uint32{0, 499, 199999}, false},
		{8, 100, []uint32{0, 499, 199999}, false},
	} {
		got, changed := WithModeWin(initial, test.rule, test.points)
		if changed != test.changed || !reflect.DeepEqual(ModeTotals(got), test.want) {
			t.Fatalf("rule %d, score %+v changed=%t", test.rule, got, changed)
		}
	}
	if !reflect.DeepEqual(ModeTotals(initial), []uint32{0, 499, 199999}) {
		t.Fatal("mutated original mode totals")
	}
	maxed, _ := NewModeProgress([]uint32{200000, 200000, 200000})
	if _, changed := WithModeWin(maxed, 4, 10); changed {
		t.Fatal("consumed a card at maximum")
	}
	if got, changed := WithModeWin(initial[:1], 3, 1); changed || !reflect.DeepEqual(got, initial[:1]) {
		t.Fatal("nonstandard record lost")
	}
	if got := ModeTotals([]PatternPoint{{PatternLevel: 9}}); !reflect.DeepEqual(got, []uint32{0, 0, 0}) {
		t.Fatal("bad rank range")
	}
	starts := ModeLevelStarts()
	starts[0] = 100
	if ModeLevelStarts()[0] != 0 {
		t.Fatal("rank table modified")
	}
}
