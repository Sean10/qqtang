package probe

import (
	"fmt"
	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// One actor owns one carry slot. Requests only describe a local contact;
// the elected referee confirms collection and the match owns scoring.
type teamObjective struct {
	rule                 mapdata.CompetitiveRuleKind
	home, away           battleengine.Cell
	opponent, carry      byte
	lastAck, lastRequest uint32
	lastContact          battleengine.Cell
	attempts             byte
	skipUntil            map[battleengine.Cell]uint32
	dropAt               *battleengine.Cell
}

func teamObjectives(entry mapdata.CompetitiveMap, players []match.CompetitiveParticipant) map[uint16]*teamObjective {
	if !competitiveTeamMap(entry) || len(entry.ObjectiveCells) != 2 || len(players) == 0 {
		return nil
	}
	first := players[0].TeamID
	var second byte
	for _, p := range players {
		if p.TeamID != first {
			second = p.TeamID
			break
		}
	}
	if second == 0 {
		return nil
	}
	home := func(i int) battleengine.Cell {
		c := entry.ObjectiveCells[i]
		target := battleengine.Cell{Row: int16(c.Row), Col: int16(c.Col)}
		// Houses occupy three by three tiles. Sculpture entries are single cells.
		if entry.Rule == mapdata.CompetitiveRuleBun {
			target.Row++
			target.Col++
		}
		return target
	}
	result := make(map[uint16]*teamObjective)
	for _, p := range players {
		if p.Source != match.CompetitiveParticipantVirtualAI && entry.Rule != mapdata.CompetitiveRuleSculpture {
			continue
		}
		i, opponent := 0, second
		if p.TeamID != first {
			i, opponent = 1, first
		}
		result[p.PlayerID] = &teamObjective{rule: entry.Rule, home: home(i), away: home(1 - i), opponent: opponent}
	}
	return result
}

func (goal *teamObjective) accept(pickup bool, action game.BunActionEvent) bool {
	if action.ClientTime <= goal.lastAck {
		return false
	}
	goal.lastAck = action.ClientTime
	goal.dropAt = nil
	goal.lastRequest = 0
	goal.attempts = 0
	delete(goal.skipUntil, goal.lastContact)
	goal.carry = 0
	if pickup {
		goal.carry = action.BunTeamID
	}
	return true
}

func (goal *teamObjective) request(id uint16, clock uint32, pos battleengine.Position, items []battleengine.Pickup) (uint16, game.BunActionEvent, bool) {
	cell := pos.Cell()
	action := game.BunActionEvent{PlayerID: id, ClientTime: clock, PosX: uint16(pos.X), PosY: uint16(pos.Y)}
	if goal.skipUntil[cell] > clock && goal.carry == 0 {
		return 0, action, false
	}
	if cell != goal.lastContact {
		goal.attempts = 0
	}
	if goal.lastRequest != 0 && cell == goal.lastContact && clock-goal.lastRequest < 600 {
		return 0, action, false
	}
	schema := uint16(game.RequestGetBun)
	switch {
	case goal.carry != 0:
		if cell != goal.home {
			return 0, action, false
		}
		schema = game.RequestPutBun
		action.BunTeamID = goal.carry
	case goal.rule == mapdata.CompetitiveRuleBun:
		if cell != goal.away {
			return 0, action, false
		}
		action.BunTeamID = goal.opponent
	case goal.rule == mapdata.CompetitiveRuleSculpture:
		for _, item := range items {
			if item.State == battleengine.PickupAvailable && item.Cell == cell && battleengine.IsSculptureFragment(item.SceneID) {
				action.BunID = 2
				action.BunTeamID = 12 + byte(item.SceneID-uint32(sceneelement.SculptureFragment12))
				break
			}
		}
		if action.BunID == 0 {
			return 0, action, false
		}
	default:
		return 0, action, false
	}
	// A pickup can disappear on a peer before the live mirror is updated.
	// Give up on that contact and resume play instead of camping on it.
	if goal.attempts >= 3 && goal.carry == 0 {
		if goal.skipUntil == nil {
			goal.skipUntil = make(map[battleengine.Cell]uint32)
		}
		goal.skipUntil[cell] = clock + 15000
		goal.attempts = 0
		return 0, action, false
	}
	goal.attempts++
	goal.lastContact, goal.lastRequest = cell, clock
	return schema, action, true
}

func fragmentDropRequest(schema uint16, body []byte) bool {
	if schema != game.RequestUseItem {
		return false
	}
	use, err := game.ParseWorldUseItemEvent(game.GameEvent{Schema: schema, Body: body})
	return err == nil && use.ItemID == game.SculptureDropItemID
}

func (goal *teamObjective) dropRequest(id uint16, clock uint32, pos battleengine.Position) (game.WorldUseItemEvent, bool) {
	if goal.rule != mapdata.CompetitiveRuleSculpture || goal.carry == 0 || goal.dropAt == nil || *goal.dropAt != pos.Cell() || pos.Cell() == goal.home {
		return game.WorldUseItemEvent{}, false
	}
	if goal.lastRequest != 0 && clock-goal.lastRequest < 600 || goal.attempts >= 3 {
		return game.WorldUseItemEvent{}, false
	}
	goal.lastContact, goal.lastRequest = pos.Cell(), clock
	goal.attempts++
	return game.WorldUseItemEvent{PlayerID: id, ClientTime: clock, PosX: uint16(pos.X), PosY: uint16(pos.Y), ItemID: game.SculptureDropItemID}, true
}

func (live *liveCompetitiveAIRuntime) projectObjectives(server *Server, scene *battleengine.Engine) {
	if len(live.objectives) == 0 {
		return
	}
	var items []battleengine.Pickup
	for _, actor := range scene.Actors() {
		goal := live.objectives[actor.PlayerID]
		if goal == nil || actor.Source != battleengine.ParticipantVirtualAI || actor.State != battleengine.ActorActive || live.runtime.VirtualActorSuspended(actor.PlayerID) {
			continue
		}
		if use, ok := goal.dropRequest(actor.PlayerID, scene.ElapsedMS(), actor.Position); ok {
			body, err := use.MarshalNetworkBinary()
			if err == nil {
				err = live.sendPeerGameplayEvent(server, actor.PlayerID, use.ClientTime, game.RequestUseItem, use.ClientTime, body)
			}
			if err != nil {
				server.log(logEvent{Level: "warn", Event: "competitive_ai_fragment_drop_failed", ErrorContext: err.Error()})
			}
			continue
		}
		if goal.rule == mapdata.CompetitiveRuleSculpture && items == nil {
			items = scene.Pickups()
		}
		schema, action, ok := goal.request(actor.PlayerID, scene.ElapsedMS(), actor.Position, items)
		if !ok {
			continue
		}
		body, err := action.MarshalNetworkBinary()
		if err == nil {
			err = live.sendPeerGameplayEvent(server, actor.PlayerID, action.ClientTime, schema, action.ClientTime, body)
		}
		event := logEvent{Level: "debug", Event: "competitive_ai_objective_request", Result: fmt.Sprintf("game_%d_player_%d_type_%d_item_%d_cell_%d_%d", live.gameID, actor.PlayerID, schema, action.BunTeamID, goal.lastContact.Row, goal.lastContact.Col)}
		if err != nil {
			event.Level = "warn"
			event.ErrorContext = err.Error()
		}
		server.log(event)
	}
}

func (live *liveCompetitiveAIRuntime) confirmFragmentDropLocked(server *Server, use game.WorldUseItemEvent) {
	goal := live.objectives[use.PlayerID]
	if use.ItemID != game.SculptureDropItemID || goal == nil || goal.rule != mapdata.CompetitiveRuleSculpture || goal.carry < 12 || goal.carry > 15 || use.ClientTime <= goal.lastAck {
		return
	}
	cell := battleengine.Position{X: int32(use.PosX), Y: int32(use.PosY)}.Cell()
	scene := uint32(sceneelement.SculptureFragment12) + uint32(goal.carry-12)
	if !live.runtime.DropFragment(use.PlayerID, scene, cell) {
		return
	}
	goal.accept(false, game.BunActionEvent{ClientTime: use.ClientTime})
	if goal.skipUntil == nil {
		goal.skipUntil = make(map[battleengine.Cell]uint32)
	}
	goal.skipUntil[cell] = use.ClientTime + 2500
	delete(live.movement, use.PlayerID)
	server.log(logEvent{Level: "debug", Event: "competitive_fragment_dropped", Result: fmt.Sprintf("game_%d_player_%d_scene_%d_cell_%d_%d", live.gameID, use.PlayerID, scene, cell.Row, cell.Col)})
}

func (live *liveCompetitiveAIRuntime) confirmObjectiveLocked(server *Server, pickup bool, action game.BunActionEvent) {
	goal := live.objectives[action.PlayerID]
	if goal == nil || !goal.accept(pickup, action) {
		return
	}
	if pickup && action.BunID == 2 && action.BunTeamID >= 12 && action.BunTeamID <= 15 {
		id := uint32(sceneelement.SculptureFragment12) + uint32(action.BunTeamID-12)
		pos := battleengine.Position{X: int32(action.PosX), Y: int32(action.PosY)}
		if _, err := live.runtime.AcceptNativePickup(action.PlayerID, id, pos); err != nil {
			server.log(logEvent{Level: "warn", Event: "competitive_ai_fragment_not_matched", ErrorContext: err.Error()})
		}
	}
	if _, virtual := live.virtualIDs[action.PlayerID]; !virtual {
		return
	}
	if !live.runtime.SetVirtualCarry(action.PlayerID, pickup) {
		goal.carry = 0
		return
	}
	delete(live.movement, action.PlayerID)
	server.log(logEvent{Level: "debug", Event: "competitive_ai_objective_confirmed", Result: fmt.Sprintf("game_%d_player_%d_pickup_%t_item_%d_pos_%d_%d", live.gameID, action.PlayerID, pickup, action.BunTeamID, action.PosX, action.PosY)})
}

func (server *Server) confirmAIObjective(gameID uint32, pickup bool, action game.BunActionEvent) {
	live := server.competitiveAIRuntimeForGame(gameID)
	if live == nil {
		return
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	live.confirmObjectiveLocked(server, pickup, action)
}
