package probe

import (
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func rewardFixture(t *testing.T, cards uint32) (*Server, *connectionSession) {
	t.Helper()
	ctx := t.Context()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "scores.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	entries := []itemcatalog.Entry{
		{ID: 121, Name: "VIP卡", Description: "获胜奖励积分加倍。"},
		{ID: 3913, Name: "积分糖泡", Categories: []string{"bomb"}, Description: "所获积分增加5%。"},
		{ID: 27021, Kind: "pet-skill-book", Description: "增加所获得的积分6%。"},
	}
	eq, err := equipment.NewCatalog(entries)
	if err != nil {
		t.Fatal(err)
	}
	const uin = 1000001
	p := game.DefaultPlayerProfile()
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(121, 1), game.NewPermanentItemInfo(3913, 1), game.NewPermanentItemInfo(28001, 1), game.NewPermanentItemInfo(27021, 1)}
	if cards > 0 {
		p.Inventory = append(p.Inventory, game.NewPermanentItemInfo(30102, cards))
	}
	if err = store.Save(ctx, uin, p); err != nil {
		t.Fatal(err)
	}
	pet, _, err := store.AdoptPetFromInventory(ctx, uin, 28001, 25001, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.LearnPetSkillFromInventory(ctx, uin, pet.PetID, 27021, 51, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetPetActive(ctx, uin, pet.PetID, true); err != nil {
		t.Fatal(err)
	}
	profile, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	s := &connectionSession{CurrentGameID: 1}
	s.replaceProfile(profile)
	s.setUIN(uin)
	s.setSelectedRoleID(6)
	s.setRoomID(7)
	srv := &Server{playerStore: store, logWriter: io.Discard, equipmentCatalog: eq, itemEffectCatalog: itemeffect.NewCatalog(itemeffect.Discover(entries)),
		petInnateRulesByType: map[uint32][]itemeffect.Rule{25001: itemeffect.NativePetTalentRules("积分之光30% 勇气之光36%")},
		petSkillItemByID:     map[byte]uint16{51: 27021}, liveSessions: map[net.Conn]*connectionSession{nil: s}}
	return srv, s
}

func TestStackedScoreCardPanelMatchesDurableProfile(t *testing.T) {
	server, s := rewardFixture(t, 3)
	data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{
		{PlayerID: s.Profile.PlayerID, Result: game.GameResultWin, Point: 90, Fields: []game.GameResultField{{Count: 4, Score: 40}, {}, {Score: 50}}}, {PlayerID: 20001, Result: game.GameResultLoss, Point: 10}}}
	total := uint32(0)
	for index, want := range []uint32{244800, 253800, 244800} {
		if index == 1 {
			if err := server.playerStore.ApplyEquipmentChanges(t.Context(), s.UIN, []equipment.Change{{RoleID: 6, Slot: equipment.SlotBubble, ItemID: 3913, Equipped: true}}); err != nil {
				t.Fatal(err)
			}
		}
		if index == 2 {
			s.setSelectedRoleID(7)
		}
		view := server.cardDisplay(7, s.CurrentGameID, data)
		r := view.Results[0]
		if r.Point != want || r.TotalFieldScore() != want || r.Fields[0].Count != 4 || data.Results[0].Point != 90 || data.Results[0].Fields[0].Score != 40 || view.Results[1].Point != 10 {
			t.Errorf("round %d display %+v, want %d", index, r, want)
		}
		if err := server.commitCompetitiveSettlement(s, competitiveSettlementCommit{Result: game.GameResultWin, Points: 90}); err != nil {
			t.Fatal(err)
		}
		total += want
		stored, err := server.playerStore.Load(t.Context(), s.UIN)
		if err != nil || stored.GameInfo.Point != total || s.Profile.GameInfo.Point != total || stored.GameInfo.WinNum != uint32(index+1) {
			t.Errorf("round %d stored=%d session=%d want %d err=%v", index, stored.GameInfo.Point, s.Profile.GameInfo.Point, total, err)
		}
	}
}

func TestStackedScoreCardRoomAndRelogin(t *testing.T) {
	server, s := rewardFixture(t, 3)
	server.mapCatalog = teamAICatalog(t)
	wantModes := []uint32{0, 0, 0}
	for i, mapID := range []uint32{801, 1001, 1201} {
		s.CurrentMapID = mapID
		base := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{
			{PlayerID: s.Profile.PlayerID, Result: game.GameResultWin, Point: 90, Fields: []game.GameResultField{{Count: 4, Score: 40}, {}, {Score: 50}}},
		}}
		shown := server.cardDisplay(7, s.CurrentGameID, base)
		body, err := shown.MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		over, err := game.ParseGameOverData(body)
		if err != nil {
			t.Fatal(err)
		}
		r := over.Results[0]
		if r.Point != 244800 || r.TotalFieldScore() != r.Point || r.Fields[0].Count != 4 || r.Fields[0].Score != 108800 || r.Fields[2].Score != 136000 {
			t.Fatalf("wire result %+v", r)
		}
		award, err := competitiveSettlementForPlayer(base, s.Profile.PlayerID)
		if err != nil {
			t.Fatal(err)
		}
		item, err := server.prepareCompetitiveRoomSettlement(s, award)
		if err != nil {
			t.Fatal(err)
		}
		batch := []preparedCompetitiveRoomSettlement{item}
		if err = server.persistCompetitiveRoomSettlements(batch); err != nil {
			t.Fatal(err)
		}
		server.applyCompetitiveRoomSettlementProfiles(batch, nil)
		loaded, err := server.playerStore.Load(t.Context(), s.UIN)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := game.BuildLocalLoginPayload(s.UIN, loaded.ToClientLoginConfig())
		if err != nil {
			t.Fatal(err)
		}
		login, err := game.ParseLoginResponseNetwork(payload)
		if err != nil {
			t.Fatal(err)
		}
		wantModes[i] = 2720
		if !slices.Equal(game.ModeTotals(login.Patterns), wantModes) || login.Patterns[i].PatternLevel != 3 || login.Patterns[i].PatternPoint != 720 ||
			login.GameInfo.Point != uint32(i+1)*244800 || login.GameInfo.Degree != game.CompetitiveRankForPoints(login.GameInfo.Point).Degree ||
			application.ActiveScoreCard(login.Items).Quantity != uint32(2-i) {
			t.Fatalf("relogin %d points=%d modes=%v card=%+v", i, login.GameInfo.Point, game.ModeTotals(login.Patterns), application.ActiveScoreCard(login.Items))
		}
	}
	if s.liveScoreProfile.Load() != nil {
		t.Fatal("stale boost after last charge")
	}
}

func TestStackedScoreCardPetDoubleAndWinOnlyRewards(t *testing.T) {
	server, s := rewardFixture(t, 3)
	server.mapCatalog = teamAICatalog(t)
	server.petInnateRulesByType[25001] = itemeffect.NativePetTalentRules("积分之光30% 积分闪耀100%")
	s.CurrentMapID = 801
	for _, tc := range []struct {
		result     game.GameResultCode
		base, want uint32
	}{{game.GameResultWin, 90, 489600}, {game.GameResultLoss, 10, 27200}, {game.GameResultDraw, 20, 54400}} {
		start := s.Profile.GameInfo.Point
		r := game.GameResultData{PlayerID: s.Profile.PlayerID, Result: tc.result, Point: tc.base}
		data := game.GameOverData{GameMode: game.SettlementGameModeCompetitive, Results: []game.GameResultData{r}}
		for range 2 {
			preview := server.cardDisplay(7, s.CurrentGameID, data).Results[0]
			if preview.Point != tc.want || preview.TotalFieldScore() != tc.want {
				t.Fatalf("outcome %d preview %+v, want %d", tc.result, preview, tc.want)
			}
		}
		if err := server.commitCompetitiveSettlement(s, competitiveSettlementCommit{Result: tc.result, Points: tc.base}); err != nil {
			t.Fatal(err)
		}
		modes := game.ModeTotals(s.Profile.PatternPoints)
		if s.Profile.GameInfo.Point-start != tc.want || !slices.Equal(modes, []uint32{5440, 0, 0}) {
			t.Fatalf("outcome %d delta %d, modes %v", tc.result, s.Profile.GameInfo.Point-start, modes)
		}
	}
}

func startScoreCardMatch(t *testing.T, srv *Server, s *connectionSession, cfg ListenerConfig) {
	t.Helper()
	srv.mapCatalog = teamAICatalog(t)
	s.CurrentGameID = 0
	s.setRoomID(0)
	const gameType = roomstate.GameTypeCompetitiveNoItem
	if err := srv.createSessionRoom(s, 7, byte(gameType)); err != nil {
		t.Fatal(err)
	}
	state, err := srv.sessionRoom(s)
	if err != nil {
		t.Fatal(err)
	}
	settings := roomstate.MatchSettings{Map: roomstate.FixedMapSelection(212), GameType: gameType}
	if _, err = state.UpdateMatchSettings(s.Profile.PlayerID, settings); err != nil {
		t.Fatal(err)
	}
	for i := uint16(2); i <= 5; i++ {
		member := roomstate.Member{PlayerID: i, RoleID: 8, TeamID: byte(i), Ready: true}
		if _, err = srv.worldState().AttachMember(s.RoomID, member); err != nil {
			t.Fatal(err)
		}
	}
	payload := binary.BigEndian.AppendUint32(nil, s.UIN)
	payload = binary.BigEndian.AppendUint32(payload, 1)
	packet := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, s.UIN, payload)
	start := srv.handleMatchStartMessage(cfg, s, "test", "local", "remote", packet)
	if !start.handled || len(start.followUp) == 0 || s.CurrentMapID != 212 {
		t.Fatalf("start %s map %d", start.result, s.CurrentMapID)
	}
}

func TestStackedScoreCardDispatchToRoom(t *testing.T) {
	srv, s := rewardFixture(t, 1)
	cfg := ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true, QQTGameEventRelay: true}}
	startScoreCardMatch(t, srv, s, cfg)
	var result gameEventMessageResult
	for i := uint16(2); i <= 5; i++ {
		interaction := game.PlayerInteractionEvent{PlayerID: s.Profile.PlayerID, DestinationPlayerID: i, ClientTime: uint32(i), PosX: 10, PosY: 20}
		body, err := (game.PlayerKilledEvent{PlayerInteractionEvent: interaction}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		payload, err := game.MarshalGameEventPayload(s.UIN, uint32(i), game.NotifyPlayerKilled, body)
		if err != nil {
			t.Fatal(err)
		}
		packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, 1, s.UIN, payload)
		result = srv.handleGameEventMessage(cfg, s, "test", "local", "remote", packet)
		if !result.handled || result.completeCompetitiveAfterSend != (i == 5) {
			t.Fatalf("kill %d result %s complete=%v", i, result.result, result.completeCompetitiveAfterSend)
		}
	}
	shown := scoreCardResult(t, result.startFollowUp)
	commit := result.competitiveRoomSettlement
	if shown.Point != 244800 || shown.Fields[0].Count != 4 || shown.Fields[0].Score != 108800 || shown.Fields[2].Score != 136000 || commit == nil || commit.GameOver.Results[0].Point != 90 {
		t.Fatalf("GAME_OVER %+v", shown)
	}
	if err := srv.completeCompetitiveRoomMatch(s, "test", *commit); err != nil {
		t.Fatal(err)
	}
	stored, err := srv.playerStore.Load(t.Context(), s.UIN)
	state, active := srv.worldState().Room(s.RoomID)
	if err != nil || stored.GameInfo.Point != shown.Point || application.ActiveScoreCard(stored.Inventory).ID != 0 || !active || state.Snapshot().Phase != roomstate.PhasePreparing {
		t.Fatalf("stored total %d or room state mismatch, err=%v", stored.GameInfo.Point, err)
	}
}

func scoreCardResult(t *testing.T, data []byte) game.GameResultData {
	t.Helper()
	packet, err := game.InspectLocalPacket(data)
	if err != nil {
		t.Fatal(err)
	}
	event, err := game.ParseNotifyGameEventPayload(packet.Payload)
	if err != nil {
		t.Fatal(err)
	}
	over, err := game.ParseGameOverData(event.Body)
	if err != nil {
		t.Fatal(err)
	}
	return over.Results[0]
}

func finishScoreCardDraw(t *testing.T, path string, srv *Server, s *connectionSession, cfg ListenerConfig) []byte {
	t.Helper()
	if path == "timeout" {
		srv.completeCompetitiveTimeoutOnRoomActor(competitiveTimeoutSchedule{RoomID: s.RoomID, GameID: s.CurrentGameID, ResultTimeMS: 180000})
		return nil
	}
	battle, err := srv.competitiveBattle(s.CurrentGameID)
	if err != nil {
		t.Fatal(err)
	}
	resolution, err := battle.ConcludeTimeout()
	if err != nil {
		t.Fatal(err)
	}
	data := competitiveGameOverData(180000, resolution)
	switch path {
	case "ai":
		runtime := &liveCompetitiveAIRuntime{roomID: s.RoomID, gameID: s.CurrentGameID}
		srv.completeCompetitiveAIConclusionOnRoomActor(runtime, data, battle, resolution)
		return nil
	case "fast":
		srv.competitiveFastSettlementAfterUnlock(s, "test", s.RoomID, &competitiveRoomSettlementCommit{GameOver: data, Battle: battle})()
		return nil
	}
	// On the client-originated path the server adds the draw points.
	for i := range data.Results {
		data.Results[i].Point = 0
		data.Results[i].Fields = nil
	}
	body, err := data.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := game.MarshalGameEventPayload(s.UIN, 1, game.NotifyGameOverEvent, body)
	if err != nil {
		t.Fatal(err)
	}
	request := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, 1, s.UIN, payload)
	r := srv.handleGameEventMessage(cfg, s, "test", "local", "remote", request)
	if r.competitiveRoomSettlement == nil {
		t.Fatalf("missing client settlement %s", r.result)
	}
	if err = srv.completeCompetitiveRoomMatch(s, "test", *r.competitiveRoomSettlement); err != nil {
		t.Fatal(err)
	}
	return r.followUp
}

func TestStackedScoreCardDrawNotifications(t *testing.T) {
	for _, path := range []string{"ai", "timeout", "fast", "client"} {
		t.Run(path, func(t *testing.T) {
			server, s := rewardFixture(t, 1)
			cfg := ListenerConfig{Response: ResponseConfig{QQTStartGameSuccess: true, QQTGameBegin: true, QQTGameEventRelay: true}}
			startScoreCardMatch(t, server, s, cfg)
			writer, err := capture.Open(filepath.Join(t.TempDir(), "match.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			server.capture = writer
			left, right := net.Pipe()
			defer left.Close()
			defer right.Close()
			s.connection = left
			server.liveSessions = map[net.Conn]*connectionSession{left: s}
			s.notePacket(testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xffff, 1, s.UIN))
			if err = right.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
				t.Fatal(err)
			}
			// Drain follow-up inventory, currency and room notifications too.
			replies := readChatPackets(right, 16)
			packet := finishScoreCardDraw(t, path, server, s, cfg)
			if packet == nil {
				msg := <-replies
				if msg.err != nil {
					t.Fatal(msg.err)
				}
				packet = msg.packet
			}
			shown := scoreCardResult(t, packet)
			stored, err := server.playerStore.Load(t.Context(), s.UIN)
			if err != nil || shown.Point != 27200 || shown.TotalFieldScore() != 27200 || stored.GameInfo.Point != shown.Point || application.ActiveScoreCard(stored.Inventory).ID != 0 {
				t.Fatalf("draw %+v vs %d, err=%v", shown, stored.GameInfo.Point, err)
			}
		})
	}
}

func TestStackedScoreCardPanelMatchesCappedDelta(t *testing.T) {
	server, s := rewardFixture(t, 1)
	p := s.Profile
	p.GameInfo.Point = game.MaxPlayerExperience - 3
	s.replaceProfile(p)
	r := game.GameResultData{PlayerID: p.PlayerID, Result: game.GameResultWin, Point: 90, Fields: []game.GameResultField{{Count: 4, Score: 40}, {}, {Score: 50}}}
	view, err := server.cardRow(s, r, game.SettlementGameModeCompetitive, 20)
	if err != nil || view.Point != 3 || view.TotalFieldScore() != 3 || r.Fields[2].Score != 50 {
		t.Fatalf("capped display %+v err=%v", view, err)
	}
	p.GameInfo.Point = 0
	s.replaceProfile(p)
	view, err = server.cardRow(s, r, game.SettlementGameModeCompetitive, 20)
	if err != nil || view.Point != 299200 || view.TotalFieldScore() != 299200 {
		t.Fatalf("scene bonus %+v err=%v", view, err)
	}
}

func TestStackedScoreCardAdventurePreservesFractions(t *testing.T) {
	server, s := rewardFixture(t, 2)
	for i, tc := range []struct {
		outcome game.GameResultCode
		want    uint32
	}{{game.GameResultWin, 30600}, {game.GameResultLoss, 14280}} {
		data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{PlayerID: s.Profile.PlayerID, Result: tc.outcome, Fields: []game.GameResultField{{Count: 2, Score: 10}, {}, {Score: 5}}}}}
		applyAdventureOutcomeCourageMultiplier(&data)
		body, err := server.cardDisplay(7, s.CurrentGameID, data).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		over, err := game.ParseGameOverData(body)
		if err != nil {
			t.Fatal(err)
		}
		r := over.Results[0]
		if r.UnscaledCourage != nil || r.TotalFieldScore() != tc.want || r.Fields[0].Count != 2 || r.Fields[0].Score != tc.want*2/3 || r.Fields[2].Score != tc.want/3 {
			t.Errorf("%d adventure panel %+v want total %d in a 2:1 ratio", i, r.Fields, tc.want)
		}
		raw, err := adventureSettlementForPlayer(data, s.Profile.PlayerID)
		if err != nil {
			t.Fatal(err)
		}
		start := s.Profile.GameInfo.ExtPoint
		if err = server.commitAdventureSettlement(s, raw); err != nil {
			t.Fatal(err)
		}
		p, err := server.playerStore.Load(t.Context(), s.UIN)
		if err != nil || p.GameInfo.ExtPoint-start != tc.want || s.Profile.GameInfo.ExtPoint != p.GameInfo.ExtPoint {
			t.Errorf("%d adventure delta %d want %d err=%v", i, p.GameInfo.ExtPoint-start, tc.want, err)
		}
	}
}
