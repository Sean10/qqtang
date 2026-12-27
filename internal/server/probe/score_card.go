package probe

import (
	"fmt"
	"slices"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

// Scale a copy for the results panel. Persistence receives the original award,
// then applies the card to the final amount after equipment and pet bonuses.
func (server *Server) cardDisplay(roomID uint16, base game.GameOverData) game.GameOverData {
	var shown game.GameOverData
	for _, s := range server.liveRoomRoutingSessions(roomID) {
		boost := application.ScoreCard{Multiplier: s.liveScoreMultiplier.Load()}
		if boost.Multiplier <= 1 {
			continue
		}
		for i, r := range base.Results {
			if r.PlayerID != uint16(s.livePlayerID.Load()) {
				continue
			}
			if shown.Results == nil {
				shown = base
				shown.Results = slices.Clone(base.Results)
			}
			r.Point = boost.Scale(r.Point)
			r.Fields = slices.Clone(r.Fields)
			for j, field := range r.Fields {
				r.Fields[j].Score = boost.Scale(field.Score)
			}
			shown.Results[i] = r
		}
	}
	if shown.Results == nil {
		return base
	}
	return shown
}

// Send the remaining absolute stack, including zero on the last charge.
func (server *Server) refreshScoreCard(s *connectionSession, profile game.PlayerProfile, id uint16) {
	if id == 0 || s.connection == nil {
		return
	}
	packet := s.packetTemplate()
	if len(packet) == 0 {
		return
	}
	remaining := currentQuantityOrZero(profile.Inventory, id)
	changed := []game.ItemInfo{game.NewPermanentItemInfo(id, remaining)}
	if !server.writeSettlementInventoryRefresh(s.connection, s, s.connectionID, s.localAddress, s.remoteAddress, packet, changed, nil, "score_card") {
		server.log(logEvent{Level: "warn", Event: "score_card_refresh_failed", AccountID: fmt.Sprint(s.UIN)})
	}
}
