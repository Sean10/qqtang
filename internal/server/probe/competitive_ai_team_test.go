package probe

import (
	"io"
	"net"
	"os"
	"testing"
	"time"

	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
)

func TestAISteadyOpeningAndClassicOption(t *testing.T) {
	base := battleengine.PolicyFunc(func(o battleengine.Observation, legal []battleengine.Action) (battleengine.Action, error) {
		for _, a := range legal {
			if a.PlaceBomb {
				return a, nil
			}
		}
		return legal[0], nil
	})
	for _, strategy := range []string{"", "casual", "beginner", "normal", "expert", "classic"} {
		cfg := CompetitiveAIConfig{Difficulty: strategy}
		roster := []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 20001, RoleID: 2, TeamID: 2, Source: match.CompetitiveParticipantVirtualAI}}
		live, err := cfg.newLiveCompetitiveAIRuntime(7, testCompetitiveAIMap(2), game.GameBeginData{GameID: 1}, roster, false, base)
		if err != nil {
			t.Fatal(err)
		}
		snapshot := live.runtime.EngineSnapshot()
		view, err := snapshot.Observation(20001)
		if err != nil {
			t.Fatal(err)
		}
		legal, err := snapshot.LegalActions(20001)
		if err != nil {
			t.Fatal(err)
		}
		p := competitiveAILivePolicy(cfg.actorPolicy(base, nil, 20001), 1, 0).(battleengine.SnapshotPolicy)
		action, err := p.ChooseActionWithSnapshot(snapshot, view, legal)
		if err != nil || action.PlaceBomb != (strategy == "classic") {
			t.Fatalf("%q at opening: %+v %v", strategy, action, err)
		}
	}
}

func TestCasualPlacementStartsRetreatOrSkipsDeadEnd(t *testing.T) {
	const id = 20001
	base := battleengine.PolicyFunc(func(o battleengine.Observation, legal []battleengine.Action) (battleengine.Action, error) {
		return battleengine.Action{PlayerID: id, PlaceBomb: true}, nil
	})
	for _, sealed := range []bool{false, true} {
		entry := testCompetitiveAIMap(2)
		entry.SpawnGroupA = []mapdata.CompetitiveCell{{Row: 0, Col: 0}}
		entry.SpawnGroupB = []mapdata.CompetitiveCell{{Row: 1, Col: 3}}
		if sealed {
			for i := 1; i < 7; i++ {
				entry.Battlefield.Cells[i].Collision = mapdata.CompetitiveCellSolid
			}
		}
		roster := []match.CompetitiveParticipant{
			{PlayerID: 1, RoleID: 1, TeamID: 1},
			{PlayerID: id, RoleID: 2, TeamID: 2, Source: match.CompetitiveParticipantVirtualAI},
		}
		cfg := CompetitiveAIConfig{Difficulty: "casual"}
		live, err := cfg.newLiveCompetitiveAIRuntime(7, entry, game.GameBeginData{GameID: 1}, roster, false, base)
		if err != nil {
			t.Fatal(err)
		}
		snapshot := live.runtime.EngineSnapshot()
		view, err := snapshot.Observation(id)
		if err != nil {
			t.Fatal(err)
		}
		view.ClockMS = 6000
		legal, err := snapshot.LegalActions(id)
		if err != nil {
			t.Fatal(err)
		}
		chosen, err := cfg.livePolicy(base, nil, id, 25, 0).(battleengine.SnapshotPolicy).ChooseActionWithSnapshot(snapshot, view, legal)
		if err != nil || chosen.PlaceBomb == sealed || !sealed && chosen.Move == battleengine.DirectionNone {
			t.Errorf("sealed=%t placement %+v err=%v", sealed, chosen, err)
		}
	}
}

func TestCasualDecisionRateAndBombSpacing(t *testing.T) {
	decisions := 0
	base := battleengine.PolicyFunc(func(o battleengine.Observation, legal []battleengine.Action) (battleengine.Action, error) {
		decisions++
		return battleengine.Action{PlayerID: o.PlayerID, Move: battleengine.DirectionRight, PlaceBomb: true}, nil
	})
	legal := []battleengine.Action{{PlayerID: 20001}, {PlayerID: 20001, Move: battleengine.DirectionRight}, {PlayerID: 20001, Move: battleengine.DirectionRight, PlaceBomb: true}}
	cfg := CompetitiveAIConfig{}
	preset := cfg.preset()
	if preset.DecisionMS != 500 || preset.ID != "casual" {
		t.Fatal(preset)
	}
	p := cfg.livePolicy(base, nil, 20001, 25, 0)
	pulses := 0
	for tick := 0; tick < 150; tick++ {
		list := legal
		if tick%25 != 0 {
			list = legal[:1]
		}
		step, err := p.ChooseAction(battleengine.Observation{PlayerID: 20001, ClockMS: 5000 + uint32(tick)*20}, list)
		if err != nil {
			t.Fatal(err)
		}
		if step.PlaceBomb {
			pulses++
		}
	}
	if decisions != 6 || pulses != 2 {
		t.Fatalf("three seconds produced %d decisions and %d bombs", decisions, pulses)
	}
}

func TestAILoadTimeDoesNotCreateOpeningBombs(t *testing.T) {
	start := time.Unix(1, 0)
	live := &liveCompetitiveAIRuntime{nativeGameStartedAt: start, worldTick: 20 * time.Millisecond}
	// Observed on field 105: the first playable client event was at
	// 3006 ms while the wall clock already read 7160 ms.
	if got := live.targetElapsedMSLocked(start.Add(7160 * time.Millisecond)); got != battleengine.NativeRoundStartClockMS {
		t.Fatalf("unseen scene advanced to %d during loading", got)
	}
	live.observeAuthorityClockLocked(3006, start.Add(7160*time.Millisecond))
	if got := live.targetElapsedMSLocked(start.Add(7280 * time.Millisecond)); got != 3120 {
		t.Fatalf("playable scene clock %d", got)
	}
}

func TestAITimeoutPreservesPlayableSecondsDuringMapLoad(t *testing.T) {
	start := time.Unix(1, 0)
	live := &liveCompetitiveAIRuntime{nativeGameStartedAt: start, worldTick: 20 * time.Millisecond}
	deadline := start.Add(180 * time.Second)
	check := func(want time.Duration) {
		t.Helper()
		if got := live.remainingSceneTime(180_000, deadline); got != want {
			t.Fatalf("remaining scene time = %v, want %v", got, want)
		}
	}
	check(0) // No peer clock. Preserve the existing disconnect deadline.
	live.noteRouteRefreshLocked(start.Add(7420 * time.Millisecond))
	check(7420 * time.Millisecond)
	live.observeAuthorityClockLocked(3000, start.Add(11260*time.Millisecond))
	check(8260 * time.Millisecond)
	live.observeAuthorityClockLocked(3500, deadline)
	check(competitiveAIPeerWait)
	live.observeAuthorityClockLocked(180_000, deadline)
	check(0)
}

func TestAIIdleStartUsesOnePostLoadCountdown(t *testing.T) {
	start := time.Unix(1, 0)
	live := &liveCompetitiveAIRuntime{nativeGameStartedAt: start, worldTick: 20 * time.Millisecond}
	live.noteRouteRefreshLocked(start.Add(30 * time.Millisecond))
	live.noteRouteRefreshLocked(start.Add(5794 * time.Millisecond))
	live.noteRouteRefreshLocked(start.Add(8794 * time.Millisecond))
	if got := live.targetElapsedMSLocked(start.Add(8894 * time.Millisecond)); got != 3100 {
		t.Fatalf("idle start reset or rushed through loading: %d", got)
	}
}

func newSculptureTestRuntime(t *testing.T) *liveCompetitiveAIRuntime {
	t.Helper()
	entry := testCompetitiveAIMap(2)
	entry.NativeRule, entry.Rule = 6, mapdata.CompetitiveRuleSculpture
	entry.ObjectiveCells = []mapdata.CompetitiveCell{{Row: 0, Col: 0}, {Row: 1, Col: 3}}
	roster := []match.CompetitiveParticipant{
		{PlayerID: 1, RoleID: 1, TeamID: 1},
		{PlayerID: 20001, RoleID: 2, TeamID: 2, Source: match.CompetitiveParticipantVirtualAI},
	}
	still := battleengine.PolicyFunc(func(o battleengine.Observation, legal []battleengine.Action) (battleengine.Action, error) {
		return battleengine.Action{PlayerID: o.PlayerID}, nil
	})
	live, err := newLiveCompetitiveAIRuntime(7, entry, game.GameBeginData{GameID: 1}, roster, false, still, 100)
	if err != nil {
		t.Fatal(err)
	}
	return live
}

func TestFragmentPickupSlowsCarrierAndBlocksBubbleUntilReleased(t *testing.T) {
	live := newSculptureTestRuntime(t)
	before, _ := live.runtime.EngineSnapshot().NativeEffectiveSpeedRate(20001, battleengine.DirectionRight)
	live.confirmObjectiveLocked(&Server{logWriter: io.Discard}, true, game.BunActionEvent{PlayerID: 20001, ClientTime: 4200, BunID: 2, BunTeamID: 12, PosX: 20, PosY: 20})
	now := live.runtime.EngineSnapshot()
	after, _ := now.NativeEffectiveSpeedRate(20001, battleengine.DirectionRight)
	actions, err := now.LegalActions(20001)
	if before <= after || after != 1 || err != nil || live.objectives[20001].carry != 12 {
		t.Fatalf("fragment speed %d -> %d, err=%v", before, after, err)
	}
	for _, a := range actions {
		if a.PlaceBomb {
			t.Fatal("hero carrier could place a bubble")
		}
	}
}

func TestObjectiveTransportKeepsCarryUntilAnAuthoritativeUpdate(t *testing.T) {
	live := newSculptureTestRuntime(t)
	s := &Server{logWriter: io.Discard, competitiveAIRuntime: map[uint32]*liveCompetitiveAIRuntime{live.gameID: live}}
	const id = 20001
	bot, _ := actorByID(live.runtime.EngineSnapshot().Actors(), id)
	cell := bot.Position.Cell()
	goal := live.objectives[id]
	goal.home = battleengine.Cell{Row: 1, Col: 1}
	if cell == goal.home {
		goal.home = battleengine.Cell{}
	}
	pick := game.BunActionEvent{PlayerID: id, ClientTime: 3200, BunID: 2, BunTeamID: 12, PosX: uint16(bot.Position.X), PosY: uint16(bot.Position.Y)}
	s.confirmAIObjective(live.gameID, true, pick)
	goal.dropAt = &cell
	// With no peer route a failed transmission must not turn into a local grant.
	live.projectObjectives(s, live.runtime.EngineSnapshot())
	if goal.carry != 12 || goal.attempts != 1 {
		t.Fatal("unconfirmed drop changed carry state")
	}
	s.confirmAIObjective(live.gameID+1, false, game.BunActionEvent{ClientTime: 3300, PlayerID: id})
	if goal.carry != 12 {
		t.Fatal("another game cleared a carrier")
	}
	if err := live.acceptNativeEliminationLocked(id, 1, nil); err != nil {
		t.Fatal(err)
	}
	if goal.carry != 0 {
		t.Fatal("elimination retained the fragment")
	}
	s.recordAIRespawn(live.gameID, game.PlayerReliveEvent{PlayerID: id, Row: 240, Col: 240})
	s.recordAIRespawn(live.gameID, game.PlayerReliveEvent{PlayerID: id, Row: 1, Col: 2})
	s.recordAIRespawn(live.gameID, game.PlayerReliveEvent{PlayerID: id, Row: 0, Col: 0})
	s.recordAIRespawn(live.gameID+1, game.PlayerReliveEvent{PlayerID: id, Row: 0, Col: 0})
	revived, _ := actorByID(live.runtime.EngineSnapshot().Actors(), id)
	if revived.State != battleengine.ActorActive || revived.CarryingObjective || revived.Position.Cell() != (battleengine.Cell{Row: 1, Col: 2}) {
		t.Fatalf("duplicate respawn changed the new life %+v", revived)
	}
}

func TestFragmentDropNeedsRefereeAndNeverSettlesAMatch(t *testing.T) {
	_, owner, guest, battle := newSculptureDamageTestServer(t)
	id := guest.Profile.PlayerID
	if _, _, err := battle.RecordSculptureAction(true, id, 100, 20, 20, 2, 12); err != nil {
		t.Fatal(err)
	}
	use := game.WorldUseItemEvent{PlayerID: id, ClientTime: 170, ItemID: 66, PosX: 60, PosY: 20}
	body, err := use.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	check := func(from uint16, schema uint32, want int, rejected bool) {
		t.Helper()
		ps, settle, err := normalizeCompetitiveObjectiveFastPackages([]game.GameplayDataPackage{{
			PlayerID: from, GameID: 1, MessageIndexes: []uint32{1}, Messages: []game.BattleMessageData{{DataID: schema, Data: body}},
		}}, battle)
		if len(ps) != want || settle != nil || (err != nil) != rejected {
			t.Fatalf("sender %d schema %x forwarded %d, settlement=%v, err=%v", from, schema, len(ps), settle, err)
		}
	}
	check(id, game.RequestUseItem, 1, false)
	check(id, game.NotifyPlayerUseItem, 0, true)
	check(owner.Profile.PlayerID, game.NotifyPlayerUseItem, 1, false)
	check(owner.Profile.PlayerID, game.NotifyPlayerUseItem, 0, false)
}

func TestTemporaryDropRestoresAbilitiesAndPutsFragmentOnGround(t *testing.T) {
	live := newSculptureTestRuntime(t)
	s := &Server{logWriter: io.Discard}
	for _, id := range []uint16{1, 20001} {
		pick := game.BunActionEvent{PlayerID: id, ClientTime: 4200, BunID: 2, BunTeamID: 12, PosX: 20, PosY: 20}
		live.confirmObjectiveLocked(s, true, pick)
		use := game.WorldUseItemEvent{PlayerID: id, ClientTime: 5100, ItemID: 66, PosX: 62, PosY: 21}
		wrong := use
		wrong.ItemID = 65
		live.confirmFragmentDropLocked(s, wrong)
		if live.objectives[id].carry != 12 {
			t.Fatal("another item released carrier")
		}
		wrong = use
		wrong.PosX = 4096
		live.confirmFragmentDropLocked(s, wrong)
		if live.objectives[id].carry != 12 {
			t.Fatal("out of bounds drop")
		}
		live.confirmFragmentDropLocked(s, use)
		live.confirmFragmentDropLocked(s, use)
		item := battleengine.Pickup{SceneID: 161, Cell: battleengine.Cell{Col: 1}, State: battleengine.PickupAvailable}
		scene := live.runtime.EngineSnapshot()
		if !snapshotHasAvailablePickup(scene, item) || live.objectives[id].carry != 0 {
			t.Fatalf("missing ground fragment after player %d put it down", id)
		}
		rate, _ := scene.NativeEffectiveSpeedRate(id, battleengine.DirectionRight)
		actions, err := scene.LegalActions(id)
		bombs := false
		for _, a := range actions {
			bombs = bombs || a.PlaceBomb
		}
		if err != nil || rate < 2 || !bombs {
			t.Fatalf("carrier did not recover %v %d %v", err, rate, bombs)
		}
		pick.PosX, pick.ClientTime = 61, 5700
		live.confirmObjectiveLocked(s, true, pick)
		live.confirmFragmentDropLocked(s, use)
		if live.objectives[id].carry != 12 || snapshotHasAvailablePickup(live.runtime.EngineSnapshot(), item) {
			t.Fatal("stale drop duplicated re-collected fragment")
		}
	}
}

func TestSculptureRejectRetiresOnlyTheMatchingPredictedItem(t *testing.T) {
	live := newSculptureTestRuntime(t)
	bot, _ := actorByID(live.runtime.EngineSnapshot().Actors(), 20001)
	item := battleengine.Pickup{SceneID: 3, Cell: bot.Position.Cell(), State: battleengine.PickupAvailable}
	if err := live.runtime.AcceptNativePickupDispatch(3000, []battleengine.Pickup{item}); err != nil {
		t.Fatal(err)
	}
	for tick := 0; tick < 200 && !snapshotHasAvailablePickup(live.runtime.EngineSnapshot(), item); tick++ {
		if _, err := live.runtime.Step(nil); err != nil {
			t.Fatal(err)
		}
	}
	key := liveCompetitiveAIPickupRequestKey{playerID: 20001, sceneID: item.SceneID, row: item.Cell.Row, col: item.Cell.Col}
	live.pickupRequests[key] = liveCompetitiveAIPickupRequest{timeMS: 3200, position: bot.Position, state: competitiveAIPickupPending, attempts: 1}
	live.takeRejectedPickupRequest(2, 3200, bot.Position)
	if !snapshotHasAvailablePickup(live.runtime.EngineSnapshot(), item) {
		t.Fatal("unrelated response removed item")
	}
	live.takeRejectedPickupRequest(3, 3200, bot.Position)
	if snapshotHasAvailablePickup(live.runtime.EngineSnapshot(), item) {
		t.Fatal("bots still chase a pickup the referee rejected")
	}
	after, _ := actorByID(live.runtime.EngineSnapshot().Actors(), 20001)
	if bot.SpeedRate != after.SpeedRate {
		t.Fatal("rejection granted a speed boost")
	}
}

func TestAITeamRespawnRestoresMovementOnlyOnce(t *testing.T) {
	m := testCompetitiveAIMap(2)
	m.NativeRule, m.Rule = 4, mapdata.CompetitiveRuleWrestle
	roster := []match.CompetitiveParticipant{
		{PlayerID: 1, RoleID: 1, TeamID: 1},
		{PlayerID: 20001, RoleID: 2, TeamID: 2, Source: match.CompetitiveParticipantVirtualAI},
	}
	still := battleengine.PolicyFunc(func(o battleengine.Observation, legal []battleengine.Action) (battleengine.Action, error) {
		return legal[0], nil
	})
	live, err := newLiveCompetitiveAIRuntime(7, m, game.GameBeginData{GameID: 99}, roster, false, still, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.acceptNativeEliminationLocked(20001, 1, []battleengine.Pickup{}); err != nil {
		t.Fatal(err)
	}
	if live.runtime.EngineSnapshot().Terminal().Ended {
		t.Fatal("temporary elimination ended the match")
	}
	if _, err := live.runtime.AcceptNativeRespawn(20001, battleengine.Cell{Row: 6, Col: 5}); err == nil {
		t.Fatal("out-of-grid respawn")
	}
	if changed, err := live.runtime.AcceptNativeRespawn(20001, battleengine.Cell{Row: 1, Col: 3}); err != nil || !changed {
		t.Fatalf("respawn: %v %v", changed, err)
	}
	if changed, err := live.runtime.AcceptNativeRespawn(20001, battleengine.Cell{}); err != nil || changed {
		t.Fatal("repeat respawn teleported a live actor")
	}
	a, _ := actorByID(live.runtime.EngineSnapshot().Actors(), 20001)
	if a.State != battleengine.ActorActive || a.Position.Cell() != (battleengine.Cell{Row: 1, Col: 3}) {
		t.Fatalf("bad respawn %+v", a)
	}
	if _, err := live.runtime.StepWithTrace(nil); err != nil {
		t.Fatal(err)
	}
}

func TestCarrierIsSlowAndCannotPlaceBomb(t *testing.T) {
	m := testCompetitiveAIMap(2)
	m.NativeRule, m.Rule = 3, mapdata.CompetitiveRuleBun
	m.ObjectiveCells = []mapdata.CompetitiveCell{{Row: 0, Col: 0}, {Row: 0, Col: 2}}
	roster := []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 20001, RoleID: 2, TeamID: 2, Source: match.CompetitiveParticipantVirtualAI}}
	still := battleengine.PolicyFunc(func(o battleengine.Observation, legal []battleengine.Action) (battleengine.Action, error) {
		return legal[0], nil
	})
	live, err := newLiveCompetitiveAIRuntime(7, m, game.GameBeginData{GameID: 99}, roster, false, still, 100)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{logWriter: io.Discard}
	old, _ := live.runtime.EngineSnapshot().NativeEffectiveSpeedRate(20001, battleengine.DirectionRight)
	test := func(speed byte, canPlace bool) {
		t.Helper()
		view := live.runtime.EngineSnapshot()
		rate, ok := view.NativeEffectiveSpeedRate(20001, battleengine.DirectionRight)
		actions, e := view.LegalActions(20001)
		hasBomb := false
		for _, a := range actions {
			hasBomb = hasBomb || a.PlaceBomb
		}
		if !ok || rate != speed || e != nil || hasBomb != canPlace {
			t.Fatalf("speed=%d canPlace=%t, want %d/%t; %v", rate, hasBomb, speed, canPlace, e)
		}
	}
	test(old, true)
	v := game.BunActionEvent{PlayerID: 20001, ClientTime: 3100, BunTeamID: 1}
	live.confirmObjectiveLocked(server, true, v)
	test(1, false)
	other, _ := live.runtime.EngineSnapshot().NativeEffectiveSpeedRate(1, battleengine.DirectionRight)
	if other == 1 {
		t.Fatal("human speed overwritten")
	}
	v.ClientTime = 4200
	live.confirmObjectiveLocked(server, false, v)
	test(old, true)
	v.ClientTime = 5100
	live.confirmObjectiveLocked(server, true, v)
	if err := live.acceptNativeEliminationLocked(20001, 1, []battleengine.Pickup{}); err != nil {
		t.Fatal(err)
	}
	if _, err := live.runtime.AcceptNativeRespawn(20001, battleengine.Cell{Row: 1, Col: 3}); err != nil {
		t.Fatal(err)
	}
	test(old, true)
	if live.objectives[20001].carry != 0 {
		t.Fatal("still carrying after death")
	}
}

func teamAICatalog(t *testing.T) *mapdata.Catalog {
	t.Helper()
	root := os.Getenv("QQTANG_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("requires installed client maps")
	}
	cat, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	return cat
}
func TestAIReadyOpponentReturnsAfterLastHumanOpponentLeaves(t *testing.T) {
	catalog := teamAICatalog(t)
	for _, mode := range []string{"kick", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			log, err := capture.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			server := &Server{mapCatalog: catalog, logWriter: io.Discard, capture: log, liveSessions: make(map[net.Conn]*connectionSession)}
			server.config.CompetitiveAI.Enabled = true
			player := func(id uint16) *connectionSession {
				uin := uint32(1000000) + uint32(id)
				p := &connectionSession{worldUIN: uin, Profile: game.DefaultPlayerProfile()}
				p.Profile.PlayerID = id
				p.setUIN(uin)
				if err := server.worldState().EnterLobby(uin, p.Profile); err != nil {
					t.Fatal(err)
				}
				conn, reader := net.Pipe()
				t.Cleanup(func() { conn.Close(); reader.Close() })
				go io.Copy(io.Discard, reader)
				p.connection = conn
				server.liveSessions[conn] = p
				return p
			}
			owner, other := player(1), player(2)
			created, err := server.worldState().CreateRoom(owner.UIN, owner.Profile, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(1001), GameType: roomstate.GameTypeCompetitiveNoItem}, roomstate.Properties{})
			if err != nil {
				t.Fatal(err)
			}
			owner.setRoomID(created.RoomID)
			owner.liveAICard.Store(true)
			if _, err = server.worldState().JoinRoom(other.UIN, other.Profile, created.RoomID, other.Profile.GameInfo.RoleID, 2); err != nil {
				t.Fatal(err)
			}
			other.setRoomID(created.RoomID)
			req := kickOffRequestPacket(t, owner, other)
			owner.notePacket(req)
			server.syncTeamPreview(created.RoomID)
			if len(owner.teamPreview.players) != 0 {
				t.Fatal("preview hid a human opponent")
			}
			if mode == "kick" {
				r := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, owner, "owner", req)
				if r.postResponse == nil {
					t.Fatalf("kick failed: %s", r.result)
				}
				r.postResponse()
			} else {
				server.handleConnectionDeparture(other, "guest")
			}
			if len(owner.teamPreview.players) != 1 {
				t.Fatalf("opponent was not restored after %s", mode)
			}
			server.clearTeamPreview(created.RoomID)
			if len(owner.teamPreview.players) != 0 {
				t.Fatal("preview survived removal")
			}
		})
	}
}

func TestReadyOpponentsStayOutOfRoomPopulation(t *testing.T) {
	server := &Server{mapCatalog: teamAICatalog(t)}
	snapshot := testCompetitiveAISnapshot(true, 8)
	snapshot.Phase = roomstate.PhasePreparing
	snapshot.OwnerID = 1
	snapshot.Settings.GameType = roomstate.GameTypeCompetitiveNoItem
	snapshot.Settings.Map = roomstate.FixedMapSelection(801)
	snapshot.Members = []roomstate.Member{{PlayerID: 1, SeatID: 1, RoleID: 6, TeamID: 1}}
	view, err := server.readyOpponents(snapshot)
	if err != nil || len(view) != 1 || view[0].TeamID == 1 || view[0].SeatID == 1 || len(snapshot.Members) != 1 {
		t.Fatalf("solo preview %+v %v", view, err)
	}
	snapshot.LockedSeats[view[0].SeatID-1] = true
	snapshot.Members = append(snapshot.Members, roomstate.Member{PlayerID: 2, SeatID: 2, TeamID: 1, RoleID: 7})
	pair, err := server.readyOpponents(snapshot)
	if err != nil || len(pair) != 2 || pair[0].TeamID != pair[1].TeamID || pair[0].TeamID == 1 {
		t.Fatalf("pair preview %+v %v", pair, err)
	}
	for _, bot := range pair {
		if snapshot.LockedSeats[bot.SeatID-1] || bot.SeatID <= 2 {
			t.Fatal("preview overwrote a human or locked seat")
		}
	}
	snapshot.Members[1].TeamID = 2
	if view, err := server.readyOpponents(snapshot); err != nil || len(view) != 0 {
		t.Fatal("preview survived a human opponent")
	}
	snapshot.Members = snapshot.Members[:1]
	snapshot.Settings.Map = roomstate.FixedMapSelection(105)
	if view, err := server.readyOpponents(snapshot); err != nil || len(view) != 0 {
		t.Fatal("unexpected preview on ordinary map")
	}
}

func TestSculptureHiddenFragmentsMatchNativeReveals(t *testing.T) {
	catalog := teamAICatalog(t)
	m, ok := catalog.CompetitiveMap(1201)
	if !ok {
		t.Fatal("missing installed hero map")
	}
	// Two observed rounds used different material types and pickup orders.
	for _, tc := range []struct {
		seed  uint32
		cells []battleengine.Cell
	}{
		{1840503550, []battleengine.Cell{{Row: 0, Col: 0}, {Row: 2, Col: 10}, {Row: 0, Col: 4}, {Row: 1, Col: 7}, {Row: 0, Col: 10}, {Row: 0, Col: 12}, {Row: 1, Col: 5}}},
		{2384497457, []battleengine.Cell{{Row: 0, Col: 0}, {Row: 0, Col: 14}, {Row: 1, Col: 1}, {Row: 1, Col: 7}, {Row: 0, Col: 8}, {Row: 0, Col: 2}, {Row: 0, Col: 6}}},
	} {
		items := []mapdata.CompetitiveWallItem{{SceneID: 1, Quantity: 6}, {SceneID: 2, Quantity: 6}, {SceneID: 3, Quantity: 6}}
		items = append(items, m.CompetitiveObjectiveSceneItems(4, tc.seed)...)
		pickups, err := battleengine.HiddenPickupsFromCompetitiveWallItems(m, tc.seed, items)
		if err != nil {
			t.Fatal(err)
		}
		fragments := 0
		for _, p := range pickups {
			if battleengine.IsSculptureFragment(p.SceneID) {
				if p.Cell != tc.cells[fragments] || p.State != battleengine.PickupHidden {
					t.Fatalf("seed %d hidden fragment %d %+v", tc.seed, fragments, p)
				}
				fragments++
			} else if p.Cell.Row < 3 {
				t.Fatalf("regular item at a fragment pedestal %+v", p)
			}
		}
		if fragments != 7 {
			t.Fatalf("missing fragments seed=%d count=%d", tc.seed, fragments)
		}
	}
}

func TestInstalledTeamAIMatchRuntime(t *testing.T) {
	catalog := teamAICatalog(t)
	server := &Server{mapCatalog: catalog}
	policy := battleengine.PolicyFunc(func(o battleengine.Observation, legal []battleengine.Action) (battleengine.Action, error) {
		return battleengine.Action{PlayerID: o.PlayerID, Move: battleengine.DirectionNone}, nil
	})
	for _, id := range catalog.AllCompetitiveIDs() {
		m, ok := catalog.CompetitiveMap(id)
		if !ok || !competitiveTeamMap(m) {
			continue
		}
		humans := []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 6, TeamID: 1}}
		fill, err := planCompetitiveAIFill(testCompetitiveAISnapshot(true, 8), m, humans, 42)
		if err != nil {
			t.Fatal(err)
		}
		all := append(humans, fill.Participants...)
		data, err := server.newCompetitiveGameData(&connectionSession{CurrentGameID: id}, m, roomstate.CompetitiveFieldNoItem, 1, all, false)
		if err != nil {
			t.Fatal(err)
		}
		live, err := newLiveCompetitiveAIRuntime(7, m, data, all, true, policy, 100)
		if err != nil {
			t.Errorf("map %d: %v", id, err)
			continue
		}
		if _, err := live.runtime.StepWithTraceConcurrentPolicies(nil); err != nil {
			t.Errorf("map %d: %v", id, err)
		}
	}
}
func TestAIHumanTeamsAndOpenSeatsOnInstalledMaps(t *testing.T) {
	catalog := teamAICatalog(t)
	counts := map[uint32]int{}
	for _, id := range catalog.AllCompetitiveIDs() {
		m, ok := catalog.CompetitiveMap(id)
		if !ok || m.RequiredItemField != 0 || (m.NativeRule != 3 && m.NativeRule != 4 && m.NativeRule != 6) {
			continue
		}
		counts[m.NativeRule]++
		if !competitiveMapAllowsControlCardAdmission(m) || !competitiveMapSupportsAIFill(m) {
			t.Fatalf("map %d, rule %s: no AI admission", id, m.Rule)
		}
		for _, free := range []bool{false, true} {
			for _, open := range []byte{2, 5, 8} {
				snapshot := testCompetitiveAISnapshot(free, open)
				snapshot.Settings.Map = roomstate.FixedMapSelection(id)
				capacity := min(int(open), int(m.PlayerLimit)) / 2 * 2
				for _, n := range []int{1, 2} {
					humans := []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 6, TeamID: 3}, {PlayerID: 2, RoleID: 9, TeamID: 3}}[:n]
					fill, err := planCompetitiveAIFill(snapshot, m, humans, 22)
					if err != nil {
						t.Fatalf("map %d: %v", id, err)
					}
					if n > capacity/2 {
						if len(fill.Participants) > 0 {
							t.Fatalf("overfull human team on %d", id)
						}
						continue
					}
					teams := map[byte]int{3: n}
					for _, p := range fill.Participants {
						teams[p.TeamID]++
					}
					if len(teams) != 2 || teams[3] != capacity/2 || len(fill.Participants)+n != capacity {
						t.Fatalf("map %d open=%d free=%t humans=%d teams=%v", id, open, free, n, teams)
					}
				}
				mixed := []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 6, TeamID: 3}, {PlayerID: 2, RoleID: 9, TeamID: 5}}
				if plan, err := planCompetitiveAIFill(snapshot, m, mixed, 11); err != nil || len(plan.Participants) != 0 {
					t.Fatalf("map %d changed a human-vs-human room", id)
				}
			}
		}
	}
	if counts[3] == 0 || counts[4] == 0 || counts[6] == 0 {
		t.Fatal(counts)
	}
	t.Logf("installed team maps %v", counts)
}
