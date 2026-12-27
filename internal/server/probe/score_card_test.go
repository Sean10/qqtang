package probe

import (
	"io"
	"net"
	"os"
	"reflect"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

func TestScoreCardModeWinSurvivesDepartureAfterConclusion(t *testing.T) {
	root := os.Getenv("QQTANG_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("requires local map metadata")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{mapCatalog: catalog, logWriter: io.Discard}
	for index, id := range []uint32{801, 1001, 1201} {
		p := game.DefaultPlayerProfile()
		p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(30101, 2)}
		s := &connectionSession{UIN: 1000001, Profile: p, CurrentMapID: id}
		win := competitiveSettlementCommit{Result: game.GameResultWin, Points: 60}
		server.finishCompetitiveDeparture(s, "test", 9, 20, competitiveDepartureTransition{DepartingSettlement: &win})
		want := []uint32{0, 0, 0}
		want[index] = 100
		got := game.ModeTotals(s.Profile.PatternPoints)
		if !reflect.DeepEqual(got, want) || s.Profile.GameInfo.Point != 6000 ||
			len(s.Profile.Inventory) != 1 || s.Profile.Inventory[0].NumOfItem != 1 {
			t.Errorf("map %d, totals %v, points %d, inventory %+v", id, got, s.Profile.GameInfo.Point, s.Profile.Inventory)
		}
	}
}

func TestCardViewKeepsSettlementUnscaled(t *testing.T) {
	p := game.DefaultPlayerProfile()
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(30101, 2)}
	actor := &connectionSession{UIN: 3}
	actor.liveUIN.Store(3)
	actor.setRoomID(12)
	actor.replaceProfile(p)
	server := &Server{liveSessions: map[net.Conn]*connectionSession{nil: actor}}
	base := game.GameOverData{Results: []game.GameResultData{
		{PlayerID: 1, Point: 60, Fields: []game.GameResultField{{Count: 1, Score: 10}, {Score: 50}}},
		{PlayerID: 2, Point: 10},
	}}
	seen := server.cardDisplay(12, 1, base)
	if seen.Results[0].Point != 6000 || seen.Results[0].TotalFieldScore() != 6000 || seen.Results[0].Fields[0].Count != 1 || seen.Results[1].Point != 10 {
		t.Fatalf("bad display %+v", seen)
	}
	if base.Results[0].Point != 60 || base.Results[0].TotalFieldScore() != 60 {
		t.Fatal("display changed original award")
	}
	if !reflect.DeepEqual(base, server.cardDisplay(13, 1, base)) {
		t.Fatal("unrelated room changed")
	}
	actor.replaceProfile(game.DefaultPlayerProfile())
	if !reflect.DeepEqual(base, server.cardDisplay(12, 1, base)) {
		t.Fatal("obsolete multiplier")
	}
}

func TestScoreCardStacksWithOtherRewards(t *testing.T) {
	p := game.DefaultPlayerProfile()
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(30100, 1)}
	effects := finalizeCompetitivePointEffects(competitivePointEffects{BasePoints: 100, EquipmentPercent: 5, PetPercent: 15, PetDoubleApplied: true, WinMultiplier: 2})
	p, change, err := application.ProjectCompetitiveSettlement(p, application.CompetitiveSettlement{NativeRule: 3, Points: effects.BasePoints, Bonus: effects.bonus(), Result: game.GameResultWin})
	if err != nil || change.AppliedPoints != 4800 || len(p.Inventory) != 0 || game.ModeTotals(p.PatternPoints)[0] != 48 || change.UsedScoreCard != 30100 {
		t.Fatalf("multiplier stacking: %+v %v", change, err)
	}
}

func TestScoreCardAbsoluteStackRefreshAfterCommit(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	const uin uint32 = 1000001
	s := newChatSession(uin, 1, 1, 9, left, testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xffff, 1, uin))
	server := newChatTestServer(t, map[net.Conn]*connectionSession{left: s})
	for _, count := range []uint32{5, 0} {
		p := game.DefaultPlayerProfile()
		if count != 0 {
			p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(30100, count)}
		}
		replies := readChatPacket(right)
		server.refreshScoreCard(s, p, 30100)
		reply := <-replies
		if reply.err != nil {
			t.Fatal(reply.err)
		}
		frame, err := game.InspectLocalPacket(reply.packet)
		if err != nil {
			t.Fatal(err)
		}
		note, err := game.ParsePlayerItemAddNotification(frame.Payload)
		if err != nil || len(note.Items) != 1 || note.Items[0].ItemID != 30100 || note.Items[0].NumOfItem != count {
			t.Fatalf("quantity %d, notification %+v %v", count, note, err)
		}
	}
}
