package probe

import (
	"fmt"
	"slices"
	"sync"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// The desktop checks that there are two ready sides before it sends Start.
// Only the owner's room view needs the minimum matching opposition. The
// underlying room still has real free seats until the game is started.
type teamReadyPreview struct {
	mu      sync.Mutex
	players []competitiveAIRoomProjection
}

func (preview *teamReadyPreview) contains(id uint16, uin uint32) bool {
	preview.mu.Lock()
	defer preview.mu.Unlock()
	for _, p := range preview.players {
		if p.PlayerID == id && p.UIN == uin {
			return true
		}
	}
	return false
}

func (preview *teamReadyPreview) take() []competitiveAIRoomProjection {
	preview.mu.Lock()
	defer preview.mu.Unlock()
	prior := preview.players
	preview.players = nil
	return prior
}

func (server *Server) readyOpponents(room roomstate.Snapshot) ([]competitiveAIRoomProjection, error) {
	if server.mapCatalog == nil || room.Phase != roomstate.PhasePreparing || len(room.Members) == 0 ||
		room.Settings.Map.Kind != roomstate.MapSelectionFixed || room.Settings.GameType != roomstate.GameTypeCompetitiveNoItem {
		return nil, nil
	}
	selected, ok := server.mapCatalog.CompetitiveMap(room.Settings.Map.MapID)
	if !ok || !competitiveTeamMap(selected) {
		return nil, nil
	}
	humans := make([]match.CompetitiveParticipant, 0, len(room.Members))
	for _, m := range room.Members {
		humans = append(humans, match.CompetitiveParticipant{PlayerID: m.PlayerID, RoleID: m.RoleID, TeamID: m.TeamID})
	}
	plan, err := planCompetitiveAIFill(room, selected, humans, 0)
	if err != nil || len(plan.Participants) == 0 {
		return nil, err
	}
	projections, err := buildCompetitiveAIRoomProjections(room, plan.Participants)
	if err != nil {
		return nil, err
	}
	assignCompetitiveAIBubbleCosmetics(projections, server.competitiveAIBubbleCostumes, server.forgeCatalog, selected.ID+uint32(room.RoomID), server.config.CompetitiveAI)
	return projections[len(projections)-len(humans):], nil
}

func (server *Server) clearTeamPreview(roomID uint16) {
	if !server.config.CompetitiveAI.Enabled {
		return
	}
	for _, session := range server.liveRoomRoutingSessions(roomID) {
		server.updateReadyOpponents(session, roomID, nil)
	}
}

func (server *Server) syncTeamPreview(roomID uint16) {
	if !server.config.CompetitiveAI.Enabled || server.mapCatalog == nil {
		return
	}
	state, found := server.worldState().Room(roomID)
	if !found {
		return
	}
	snapshot := state.Snapshot()
	if snapshot.Phase != roomstate.PhasePreparing {
		return
	}
	for _, s := range server.liveRoomRoutingSessions(roomID) {
		if s.routingPlayerID() != snapshot.OwnerID {
			continue
		}
		var players []competitiveAIRoomProjection
		if s.liveAICard.Load() {
			planned, err := server.readyOpponents(snapshot)
			if err != nil {
				server.log(logEvent{Level: "warn", Event: "competitive_ai_preview_rejected", RoomID: fmt.Sprint(roomID), ErrorContext: err.Error()})
			}
			players = planned
		}
		server.updateReadyOpponents(s, roomID, players)
	}
}

func (server *Server) updateReadyOpponents(s *connectionSession, roomID uint16, players []competitiveAIRoomProjection) {
	preview := &s.teamPreview
	preview.mu.Lock()
	defer preview.mu.Unlock()
	if s.liveRoomID.Load() != uint32(roomID) || slices.Equal(preview.players, players) {
		return
	}
	onlyOwner := func(other *connectionSession) bool { return s == other }
	for _, prior := range preview.players {
		leave := game.LeaveRoomNotification{PlayerID: prior.PlayerID, NewRoomOwnerID: s.routingPlayerID()}
		server.broadcastRoomNotificationWhere(roomID, 0, "qqt_ai_preview_leave", onlyOwner, func(recipient []byte) ([]byte, error) {
			return game.BuildLocalLeaveRoomNotification(recipient, roomID, leave)
		})
	}
	preview.players = nil
	for _, bot := range players {
		join, err := bot.enterNotification(roomID)
		if err != nil {
			server.log(logEvent{Level: "warn", Event: "competitive_ai_preview_build_failed", RoomID: fmt.Sprint(roomID), ErrorContext: err.Error()})
			continue
		}
		join.Player.Status = 1
		server.broadcastRoomNotificationWhere(roomID, 0, "qqt_ai_preview_ready", onlyOwner, func(recipient []byte) ([]byte, error) {
			return game.BuildLocalEnterRoomNotification(recipient, join)
		})
		preview.players = append(preview.players, bot)
	}
}
