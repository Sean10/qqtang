package application

import (
	"reflect"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestModeSettlementOnlyCountsWinForSelectedRule(t *testing.T) {
	for _, test := range []struct {
		rule   uint32
		result game.GameResultCode
		want   []uint32
	}{
		{3, game.GameResultWin, []uint32{500, 199999, 123}},
		{4, game.GameResultWin, []uint32{499, 200000, 123}},
		{6, game.GameResultWin, []uint32{499, 199999, 124}},
		{3, game.GameResultLoss, []uint32{499, 199999, 123}},
		{4, game.GameResultDraw, []uint32{499, 199999, 123}},
		{1, game.GameResultWin, []uint32{499, 199999, 123}},
	} {
		profile := game.DefaultPlayerProfile()
		profile.PatternPoints, _ = game.NewModeProgress([]uint32{499, 199999, 123})
		updated, _, err := ProjectCompetitiveSettlement(profile, CompetitiveSettlement{NativeRule: test.rule, Result: test.result, Points: 50})
		if err != nil || !reflect.DeepEqual(game.ModeTotals(updated.PatternPoints), test.want) || updated.GameInfo.Point != 50 ||
			!reflect.DeepEqual(game.ModeTotals(profile.PatternPoints), []uint32{499, 199999, 123}) {
			t.Fatalf("rule %d, outcome %d got %+v: %v", test.rule, test.result, updated.PatternPoints, err)
		}
	}
}
