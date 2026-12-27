package application

import (
	"math"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestScoreCardRoundsAfterAllCompetitiveBonuses(t *testing.T) {
	for i, rule := range []uint32{3, 4, 6} {
		for slot, mult := range []uint32{10, 100, 1000} {
			p := game.DefaultPlayerProfile()
			p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(uint16(30100+slot), 2)}
			got, delta, err := ProjectCompetitiveSettlement(p, CompetitiveSettlement{NativeRule: rule, Result: game.GameResultWin, Points: 90, Bonus: ScoreBonus{Percent: 36, Multiplier: 2}})
			want := []uint32{0, 0, 0}
			want[i] = 272 * mult / 100
			if err != nil || delta.AppliedPoints != 24480*mult/100 || !reflect.DeepEqual(game.ModeTotals(got.PatternPoints), want) || got.Inventory[0].NumOfItem != 1 || got.GameInfo.WinNum != 1 {
				t.Fatalf("rule %d x%d earned %d modes %v err %v", rule, mult, delta.AppliedPoints, game.ModeTotals(got.PatternPoints), err)
			}
		}
	}
}

func TestScoreCardAdventureRoundsOnlyAfterPetAndCard(t *testing.T) {
	for i, want := range []uint32{142, 1428, 14280} {
		p := game.DefaultPlayerProfile()
		p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(uint16(30100+i), 1)}
		// 15 courage on a loss earns 10.5 before applying pet and card.
		award := AdventureSettlement{Result: game.GameResultLoss, AdventurePoints: 11, CourageTenths: 105, Bonus: ScoreBonus{Percent: 36}}
		got, delta, err := ProjectAdventureSettlement(p, award)
		if err != nil || delta.AppliedPoints != want || got.GameInfo.ExtPoint != want || len(got.Inventory) != 0 {
			t.Fatalf("card %d earned %d want %d, err %v", i, delta.AppliedPoints, want, err)
		}
	}
}

func TestScoreCardModifiersRespectCapsAndUnboostedRounding(t *testing.T) {
	p := game.DefaultPlayerProfile()
	award := CompetitiveSettlement{NativeRule: 3, Result: game.GameResultWin, Points: 90, Bonus: ScoreBonus{Percent: 36, Multiplier: 2}}
	plain, delta, err := ProjectCompetitiveSettlement(p, award)
	if err != nil || delta.AppliedPoints != 244 || game.ModeTotals(plain.PatternPoints)[0] != 1 {
		t.Fatalf("no card: %+v %v", delta, err)
	}
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(30102, 1)}
	p.GameInfo.Point = game.MaxPlayerExperience - 3
	p.PatternPoints, _ = game.NewModeProgress([]uint32{199999, 11, 0})
	award.Points = math.MaxUint32
	award.Bonus = ScoreBonus{Multiplier: 4, Percent: math.MaxUint32}
	got, delta, err := ProjectCompetitiveSettlement(p, award)
	if err != nil || delta.AppliedPoints != 3 || delta.EarnedPoints != math.MaxUint32 || game.ModeTotals(got.PatternPoints)[0] != 200000 || len(got.Inventory) != 0 {
		t.Fatalf("capped: %+v %v", delta, err)
	}
}

func TestOneScoreCardPerSettlement(t *testing.T) {
	for index, factor := range []uint32{10, 100, 1000} {
		profile := game.DefaultPlayerProfile()
		profile.PatternPoints, _ = game.NewModeProgress([]uint32{100, 499, 750})
		profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(uint16(30100+index), 2)}
		competitive, change, err := ProjectCompetitiveSettlement(profile, CompetitiveSettlement{NativeRule: 4, Result: game.GameResultWin, Points: 250, MoneyReward: 60})
		if err != nil || competitive.GameInfo.Point != 250*factor || !reflect.DeepEqual(game.ModeTotals(competitive.PatternPoints), []uint32{100, 499 + factor, 750}) ||
			competitive.Inventory[0].NumOfItem != 1 || change.AppliedPoints != 250*factor || competitive.GameInfo.ExtPoint != 0 {
			t.Fatalf("x%d competitive %+v, %v", factor, competitive, err)
		}
		adventure, change, err := ProjectAdventureSettlement(competitive, AdventureSettlement{Result: game.GameResultWin, AdventurePoints: 75})
		if err != nil || change.AppliedPoints != 75*factor || adventure.GameInfo.ExtPoint != 75*factor || len(adventure.Inventory) != 0 ||
			adventure.GameInfo.Point != 250*factor || !reflect.DeepEqual(adventure.PatternPoints, competitive.PatternPoints) {
			t.Fatalf("x%d adventure %+v, %v", factor, adventure, err)
		}
		if profile.Inventory[0].NumOfItem != 2 || competitive.Inventory[0].NumOfItem != 1 {
			t.Fatal("input mutated")
		}
	}
}

func TestCardsHighestFirstAndCabinet(t *testing.T) {
	p := game.DefaultPlayerProfile()
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(30100, 1), game.NewPermanentItemInfo(30102, 1), game.NewPermanentItemInfo(30101, 1)}
	p.Inventory[1].ItemStatus = game.ItemStatusCollected
	got, _, err := ProjectCompetitiveSettlement(p, CompetitiveSettlement{Result: game.GameResultLoss, NativeRule: 3, Points: 10})
	if err != nil || got.GameInfo.Point != 1000 || len(got.Inventory) != 2 || got.Inventory[0].ItemID != 30100 || got.Inventory[1].ItemID != 30102 || len(got.PatternPoints) != 0 {
		t.Fatalf("cabinet %+v %v", got, err)
	}
	p.Inventory[1].ItemStatus = 0
	got, _, err = ProjectCompetitiveSettlement(p, CompetitiveSettlement{Result: game.GameResultDraw, NativeRule: 6, Points: 20})
	if err != nil || got.GameInfo.Point != 20000 || len(got.Inventory) != 2 || got.Inventory[1].ItemID != 30101 || len(got.PatternPoints) != 0 {
		t.Fatalf("highest %+v %v", got, err)
	}
}

func TestCardLimitsZeroAwardsAndNoDoubleDebit(t *testing.T) {
	p := game.DefaultPlayerProfile()
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(30102, 1)}
	p.GameInfo.Money = 0
	empty, _, err := ProjectAdventureSettlement(p, AdventureSettlement{Result: game.GameResultLoss})
	if err != nil || len(empty.Inventory) != 1 {
		t.Fatal("zero reward consumed a card")
	}
	capped, _, err := ProjectCompetitiveSettlement(p, CompetitiveSettlement{Result: game.GameResultWin, NativeRule: 6, Points: math.MaxUint32, MoneyReward: 61})
	if err != nil || capped.GameInfo.Point != game.MaxPlayerExperience || capped.GameInfo.Money != 61 || len(capped.Inventory) != 0 || game.ModeTotals(capped.PatternPoints)[2] != 1000 {
		t.Fatalf("overflow or double debit %+v, %v", capped, err)
	}
	p.GameInfo.Point = game.MaxPlayerExperience
	p.GameInfo.ExtPoint = game.MaxAdventureExperience
	capped, _, err = ProjectCompetitiveSettlement(p, CompetitiveSettlement{Result: game.GameResultWin, NativeRule: 1, Points: 50})
	if err != nil || len(capped.Inventory) != 1 {
		t.Fatal("wasted card at competitive cap")
	}
	capped, _, err = ProjectAdventureSettlement(p, AdventureSettlement{Result: game.GameResultWin, AdventurePoints: 500})
	if err != nil || len(capped.Inventory) != 1 {
		t.Fatal("wasted card at adventure cap")
	}
	p.PatternPoints, _ = game.NewModeProgress([]uint32{199999, 0, 0})
	capped, _, err = ProjectCompetitiveSettlement(p, CompetitiveSettlement{Result: game.GameResultWin, NativeRule: 3, Points: 50})
	if err != nil || len(capped.Inventory) != 0 || game.ModeTotals(capped.PatternPoints)[0] != 200000 {
		t.Fatal("mode-only growth at cap")
	}
}

func TestScoreCardsAreTransactionalAcrossPlayers(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "cards.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	catalog, err := equipment.NewCatalog(nil)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewPlayerService(store, catalog)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	p := game.DefaultPlayerProfile()
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(30101, 2)}
	if err = store.Save(ctx, 101, p); err != nil {
		t.Fatal(err)
	}
	a := CompetitiveSettlementRequest{UIN: 101, Settlement: CompetitiveSettlement{NativeRule: 4, Result: game.GameResultWin, Points: 60}}
	b := CompetitiveSettlementRequest{UIN: 102, Settlement: CompetitiveSettlement{NativeRule: 4, Result: game.GameResultLoss, Points: 10}}
	if _, err = svc.ApplyCompetitiveSettlements(ctx, []CompetitiveSettlementRequest{a, b}); err == nil {
		t.Fatal("missing peer accepted")
	}
	check, err := store.Load(ctx, 101)
	if err != nil || len(check.Inventory) != 1 || check.Inventory[0].NumOfItem != 2 || check.GameInfo.Point != 0 {
		t.Fatal("failed settlement debited the player")
	}
	p.PlayerID = 2
	p.Inventory = nil
	if err = store.Save(ctx, 102, p); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.ApplyCompetitiveSettlements(ctx, []CompetitiveSettlementRequest{a, b}); err != nil {
		t.Fatal(err)
	}
	check, err = store.Load(ctx, 101)
	if err != nil || len(check.Inventory) != 1 || check.Inventory[0].NumOfItem != 1 || check.GameInfo.Point != 6000 || game.ModeTotals(check.PatternPoints)[1] != 100 {
		t.Fatalf("bad competitive result %+v %v", check, err)
	}
	if _, _, err = svc.ApplyAdventureSettlement(ctx, 101, check, AdventureSettlement{Result: game.GameResultLoss, AdventurePoints: 75}); err != nil {
		t.Fatal(err)
	}
	check, err = store.Load(ctx, 101)
	if err != nil || len(check.Inventory) != 0 || check.GameInfo.Point != 6000 || check.GameInfo.ExtPoint != 7500 {
		t.Fatalf("bad adventure persistence %+v %v", check, err)
	}
	peer, err := store.Load(ctx, 102)
	if err != nil || peer.GameInfo.Point != 10 || game.ModeTotals(peer.PatternPoints)[1] != 0 {
		t.Fatalf("peer received the other player's multiplier: %+v", peer)
	}
}
