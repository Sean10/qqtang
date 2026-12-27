package probe

import (
	"fmt"
	"slices"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

// cardDisplay only changes the outgoing packet. Never use a scaled row as
// input to the settlement transaction, or spend a charge on packet delivery.
func (server *Server) cardDisplay(roomID uint16, gameID uint32, base game.GameOverData) game.GameOverData {
	var shown game.GameOverData
	var rewards map[uint16]match.CompetitiveSceneRewards
	for _, s := range server.liveRoomRoutingSessions(roomID) {
		profile := s.liveScoreProfile.Load()
		if profile == nil {
			continue
		}
		if rewards == nil && base.GameMode == game.SettlementGameModeCompetitive {
			if battle, err := server.competitiveBattle(gameID); err == nil {
				rewards = battle.SceneRewards()
			}
		}
		// Packet builders can already hold the sender's lock. Never lock a
		// different session or read a mutable inventory through that session.
		view := &connectionSession{Profile: *profile, UIN: s.liveUIN.Load(), SelectedRoleID: byte(s.liveRoleID.Load()), CurrentGameID: gameID}
		for i, r := range base.Results {
			if r.PlayerID != profile.PlayerID {
				continue
			}
			row, err := server.cardRow(view, r, base.GameMode, rewards[r.PlayerID].Experience)
			if err != nil {
				server.log(logEvent{Level: "warn", Event: "score_card_preview_failed", RoomID: fmt.Sprint(roomID), ErrorContext: err.Error()})
				continue
			}
			if shown.Results == nil {
				shown = base
				shown.Results = slices.Clone(base.Results)
			}
			shown.Results[i] = row
		}
	}
	if shown.Results == nil {
		return base
	}
	return shown
}

func (server *Server) cardRow(view *connectionSession, r game.GameResultData, mode game.SettlementGameMode, sceneXP uint32) (game.GameResultData, error) {
	card := application.ActiveScoreCard(view.Profile.Inventory)
	var change game.ProgressionChange
	if mode == game.SettlementGameModeAdventure {
		item, err := server.prepareAdventureRoomSettlement(view, adventureAwardForResult(r))
		if err != nil {
			return r, err
		}
		_, change = game.ApplyAdventureExperience(view.Profile.GameInfo, item.award().Earned(card))
		if len(r.UnscaledCourage) > 0 {
			r.Fields = slices.Clone(r.UnscaledCourage)
		} else {
			r.Fields = slices.Clone(r.Fields)
		}
	} else {
		r.Fields = slices.Clone(r.Fields)
		points := saturatingAddUint32(r.Point, sceneXP)
		item, err := server.prepareCompetitiveRoomSettlement(view, competitiveSettlementCommit{Result: r.Result, Points: points})
		if err != nil {
			return r, err
		}
		_, change = game.ApplyCompetitiveExperience(view.Profile.GameInfo, item.award().Earned(card))
		if sum := r.TotalFieldScore(); sum < points {
			addOutcomeBaseRewardScore(&r, points-sum)
		}
	}
	if mode == game.SettlementGameModeCompetitive || r.Point != 0 {
		r.Point = change.AppliedPoints
	}
	distributeAward(r.Fields, change.AppliedPoints)
	return r, nil
}

// Preserve event counts and the relative weights of the native score rows.
// Assign any indivisible remainder to the largest existing score row.
func distributeAward(fields []game.GameResultField, points uint32) {
	var total uint64
	largest := 0
	for i, field := range fields {
		total += uint64(field.Score)
		if field.Score > fields[largest].Score {
			largest = i
		}
	}
	if total == 0 {
		return
	}
	left := points
	for i, field := range fields {
		fields[i].Score = uint32(uint64(field.Score) * uint64(points) / total)
		left -= fields[i].Score
	}
	fields[largest].Score += left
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
