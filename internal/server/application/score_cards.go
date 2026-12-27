package application

import (
	"fmt"
	"math"

	"qqtang/internal/protocol/game"
)

// One charge covers both experience and the mode award for this round.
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

// Percent combines eligible equipment and pet bonuses. Multiplier includes
// the win bonus and the pet's already resolved chance roll, never the card.
type ScoreBonus struct {
	Percent    uint32
	Multiplier uint32
}

func (b ScoreBonus) apply(base uint32, card ScoreCard, tenths uint64) uint32 {
	factor := uint64(max(1, b.Multiplier))
	value := uint64(base)
	if card.Multiplier > 1 {
		// All remaining factors are positive and >= 1. Saturating before
		// multiplying by Percent keeps the intermediates within uint64.
		value = uint64(card.Scale(base))
		if tenths != 0 {
			// Both outcome rates (1.5 and 0.7) have exact tenths and all
			// cards are multiples of ten.
			scaled := min(tenths, uint64(math.MaxUint32)) * uint64(card.Multiplier/10)
			value = min(scaled, math.MaxUint32)
		}
		value = min(value*factor, math.MaxUint32)
		factor = 1
	}
	// Without a card retain the original integer percentage before doubles.
	value = min(value+value*uint64(b.Percent)/100, math.MaxUint32)
	return uint32(min(value*factor, math.MaxUint32))
}

func (s CompetitiveSettlement) Earned(card ScoreCard) uint32 {
	return s.Bonus.apply(s.Points, card, 0)
}

func (s AdventureSettlement) Earned(card ScoreCard) uint32 {
	return s.Bonus.apply(s.AdventurePoints, card, s.CourageTenths)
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
