package application

import (
	"fmt"
	"math"

	"qqtang/internal/protocol/game"
)

// The multiplier is applied to earned experience after ordinary equipment,
// pet and outcome bonuses. The same charge also covers a mode win.
type ScoreCard struct {
	ID         uint16
	Multiplier uint32
	Quantity   uint32
}

func ActiveScoreCard(inventory []game.ItemInfo) ScoreCard {
	best := ScoreCard{Multiplier: 1}
	for _, item := range inventory {
		if !item.Active() || item.ItemStatus == game.ItemStatusCollected {
			continue
		}
		var factor uint32
		switch item.ItemID {
		case 30100:
			factor = 10
		case 30101:
			factor = 100
		case 30102:
			factor = 1000
		default:
			continue
		}
		if factor > best.Multiplier {
			best = ScoreCard{ID: item.ItemID, Multiplier: factor, Quantity: item.NumOfItem}
		}
	}
	return best
}

func (card ScoreCard) Scale(earned uint32) uint32 {
	return uint32(min(uint64(earned)*uint64(card.Multiplier), math.MaxUint32))
}

func (card ScoreCard) consume(profile *game.PlayerProfile, change *game.ProgressionChange, modeGrew bool) error {
	if card.ID == 0 || (change.AppliedPoints == 0 && !modeGrew) {
		return nil
	}
	if err := profile.SetPermanentInventoryItem(card.ID, card.Quantity-1); err != nil {
		return fmt.Errorf("consume score card: %w", err)
	}
	change.UsedScoreCard = card.ID
	return nil
}
