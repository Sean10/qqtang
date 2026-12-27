package probe

import (
	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/protocol/game"
	"testing"
)

func TestTeamObjectiveMovesToEnemyThenReturnsHome(t *testing.T) {
	goal := &teamObjective{rule: mapdata.CompetitiveRuleBun, home: battleengine.Cell{Col: 0}, away: battleengine.Cell{Col: 3}, opponent: 2}
	o := battleengine.Observation{PlayerID: 20001, ClockMS: 5000, Grid: battleengine.Grid{Width: 4, Height: 2, Cells: make([]battleengine.Tile, 8)}}
	for i := range o.Grid.Cells {
		o.Grid.Cells[i].Kind = battleengine.CellOpen
	}
	me := battleengine.ActorObservation{PlayerID: o.PlayerID, TeamID: 1, State: battleengine.ActorActive, Cell: battleengine.Cell{Col: 1}, Position: battleengine.Position{X: 60, Y: 20}}
	o.Actors = []battleengine.ActorObservation{me}
	base := battleengine.Action{PlayerID: o.PlayerID, Move: battleengine.DirectionUp}
	legal := []battleengine.Action{{PlayerID: o.PlayerID}, {PlayerID: o.PlayerID, Move: battleengine.DirectionLeft}, {PlayerID: o.PlayerID, Move: battleengine.DirectionRight}, {PlayerID: o.PlayerID, Move: battleengine.DirectionDown}}
	if got := goal.choose(o, legal, base); got.Move != battleengine.DirectionRight {
		t.Fatalf("outbound %+v", got)
	}
	goal.accept(true, game.BunActionEvent{PlayerID: o.PlayerID, ClientTime: 5100, BunTeamID: 2})
	if got := goal.choose(o, legal, base); got.Move != battleengine.DirectionLeft {
		t.Fatalf("return %+v", got)
	}
	goal.accept(false, game.BunActionEvent{PlayerID: o.PlayerID, ClientTime: 7100, BunTeamID: 2})
	goal.accept(true, game.BunActionEvent{PlayerID: o.PlayerID, ClientTime: 5100, BunTeamID: 2})
	if goal.carry != 0 {
		t.Fatal("old acknowledgement resurrected a delivered bun")
	}
	o.Bombs = []battleengine.Bomb{{Cell: battleengine.Cell{Col: 2}}}
	if got := goal.choose(o, legal, base); got.Move != battleengine.DirectionDown {
		t.Fatalf("no detour around bomb %+v", got)
	}
}
func TestCasualNavigationReleasesKeyWhenAligned(t *testing.T) {
	const id = 20001
	base := battleengine.PolicyFunc(func(o battleengine.Observation, legal []battleengine.Action) (battleengine.Action, error) {
		return legal[1], nil
	})
	legal := []battleengine.Action{{PlayerID: id}, {PlayerID: id, Move: battleengine.DirectionRight}}
	p := (CompetitiveAIConfig{Difficulty: "casual"}).livePolicy(base, nil, id, 25, 0)
	o := battleengine.Observation{PlayerID: id, ClockMS: 5000, Actors: []battleengine.ActorObservation{{PlayerID: id, State: battleengine.ActorActive, Position: battleengine.Position{X: 9, Y: 20}}}}
	if a, _ := p.ChooseAction(o, legal); a.Move != battleengine.DirectionRight {
		t.Fatalf("missing approach: %+v", a)
	}
	o.Actors[0].Position.X = 20
	o.ClockMS += 100
	if a, _ := p.ChooseAction(o, legal); a.Move != battleengine.DirectionNone {
		t.Fatalf("continued past lane: %+v", a)
	}
}

func TestSculptureBotsSearchBreakableWallsUntilAFragmentAppears(t *testing.T) {
	goal := &teamObjective{rule: mapdata.CompetitiveRuleSculpture, home: battleengine.Cell{Col: 2}}
	me := battleengine.ActorObservation{PlayerID: 20001, State: battleengine.ActorActive, Source: battleengine.ParticipantVirtualAI, TeamID: 1, Position: battleengine.Position{X: 20, Y: 20}}
	view := battleengine.Observation{PlayerID: me.PlayerID, ClockMS: 6500, Actors: []battleengine.ActorObservation{me}, Grid: battleengine.Grid{Width: 3, Height: 1, Cells: []battleengine.Tile{
		{Kind: battleengine.CellOpen}, {Kind: battleengine.CellBreakable, Durability: 1}, {Kind: battleengine.CellOpen},
	}}}
	wait := battleengine.Action{PlayerID: me.PlayerID}
	dig := battleengine.Action{PlayerID: me.PlayerID, PlaceBomb: true}
	right := battleengine.Action{PlayerID: me.PlayerID, Move: battleengine.DirectionRight}
	legal := []battleengine.Action{wait, dig, right}
	if action := goal.choose(view, legal, wait); action != dig {
		t.Fatalf("did not search breakable walls %+v", action)
	}
	goal.carry = 12
	if action := goal.choose(view, legal, dig); action.PlaceBomb {
		t.Fatalf("carrier tried to open a wall before putting down the fragment %+v", action)
	}
	use, ok := goal.dropRequest(me.PlayerID, view.ClockMS, me.Position)
	body, err := use.MarshalNetworkBinary()
	if !ok || err != nil || use.ItemID != 66 || use.PosX != 20 || use.PosY != 20 || goal.carry != 12 || !fragmentDropRequest(game.RequestUseItem, body) {
		t.Fatalf("blocked carrier failed to request a temporary drop %+v", use)
	}
	if _, again := goal.dropRequest(me.PlayerID, view.ClockMS+20, me.Position); again {
		t.Fatal("drop resent on every world tick")
	}
	view.Grid.Cells[1].Kind = battleengine.CellOpen
	if action := goal.choose(view, legal, wait); action != right {
		t.Fatalf("did not return home %+v", action)
	}
	if _, again := goal.dropRequest(me.PlayerID, view.ClockMS+1000, me.Position); again {
		t.Fatal("open path should cancel drop intent")
	}
}

func TestSculptureObjectiveRequiresVisibleFragment(t *testing.T) {
	goal := &teamObjective{rule: mapdata.CompetitiveRuleSculpture, home: battleengine.Cell{Row: 1, Col: 1}}
	pos := battleengine.Position{X: 60, Y: 20}
	items := []battleengine.Pickup{{SceneID: 161, State: battleengine.PickupHidden, Cell: pos.Cell()}}
	if _, _, ok := goal.request(20001, 5000, pos, items); ok {
		t.Fatal("picked up a hidden fragment")
	}
	items[0].State = battleengine.PickupAvailable
	schema, req, ok := goal.request(20001, 5100, pos, items)
	if !ok || req.BunID != 2 || req.BunTeamID != 12 || schema != game.RequestGetBun || goal.carry != 0 {
		t.Fatalf("bad fragment request %+v", req)
	}
	if _, _, ok := goal.request(20001, 5120, pos, items); ok {
		t.Fatal("unbounded duplicate contact")
	}
	goal.accept(true, req)
	home := battleengine.PositionAtCellCenter(goal.home)
	schema, req, ok = goal.request(20001, 6000, home, items)
	if !ok || schema != game.RequestPutBun || req.BunID != 0 || req.BunTeamID != 12 {
		t.Fatalf("bad home request %+v", req)
	}
	goal.accept(false, req)
	if goal.carry != 0 {
		t.Fatal("still carrying delivered fragment")
	}
}
func TestFragmentContactDoesNotPinWholeTeam(t *testing.T) {
	goal := &teamObjective{rule: mapdata.CompetitiveRuleSculpture}
	pos := battleengine.Position{X: 60, Y: 20}
	items := []battleengine.Pickup{{SceneID: 161, State: battleengine.PickupAvailable, Cell: pos.Cell()}}
	o := battleengine.Observation{PlayerID: 20001, ClockMS: 5000, Pickups: items, Actors: []battleengine.ActorObservation{
		{PlayerID: 20001, TeamID: 1, Source: battleengine.ParticipantVirtualAI, State: battleengine.ActorActive, Cell: battleengine.Cell{Col: 4}},
		{PlayerID: 20002, TeamID: 1, Source: battleengine.ParticipantVirtualAI, State: battleengine.ActorActive, Cell: battleengine.Cell{Col: 2}},
	}}
	if len(goal.destinations(o)) != 0 {
		t.Fatal("distant teammate joined a crowded pickup")
	}
	o.PlayerID = 20002
	if len(goal.destinations(o)) != 1 {
		t.Fatal("closest actor missed pickup")
	}
	attempts := 0
	for tick := uint32(5000); tick < 10000; tick += 20 {
		if _, _, ok := goal.request(20002, tick, pos, items); ok {
			attempts++
		}
	}
	o.ClockMS = 10000
	if attempts > 3 || len(goal.destinations(o)) != 0 {
		t.Fatalf("unconfirmed pickup kept actor for %d requests", attempts)
	}
}
