package probe

import (
	"fmt"
	"qqtang/internal/game/battleengine"
	"qqtang/internal/protocol/game"
)

func (server *Server) recordAIRespawn(gameID uint32, evt game.PlayerReliveEvent) {
	live := server.competitiveAIRuntimeForGame(gameID)
	if live == nil {
		return
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	live.applyRespawnLocked(server, evt)
}

func (live *liveCompetitiveAIRuntime) applyRespawnLocked(server *Server, evt game.PlayerReliveEvent) {
	if live.stopped() {
		return
	}
	cell := battleengine.Cell{Row: int16(evt.Row), Col: int16(evt.Col)}
	changed, err := live.runtime.AcceptNativeRespawn(evt.PlayerID, cell)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "competitive_ai_respawn_rejected", Result: fmt.Sprintf("game_%d_player_%d", live.gameID, evt.PlayerID), ErrorContext: err.Error()})
		return
	}
	if !changed {
		return
	}
	delete(live.movement, evt.PlayerID)
	live.recordPositionFrameLocked(live.runtime.EngineSnapshot())
	server.log(logEvent{Level: "debug", Event: "competitive_ai_respawn", Result: fmt.Sprintf("game_%d_player_%d_cell_%d_%d", live.gameID, evt.PlayerID, evt.Row, evt.Col)})
}
