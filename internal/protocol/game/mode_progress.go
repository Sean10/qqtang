package game

import "fmt"

// The 5.2 player panel uses three positions in order: bun, wrestle, sculpture.
// Each progress bar divides points in the current level by the level span.
var modeRules = [...]uint32{3, 4, 6}
var modeStarts = [...]uint32{0, 500, 2000, 10000, 50000, 100000, 200000}

func ModeLevelStarts() []uint32 {
	return append([]uint32(nil), modeStarts[:]...)
}

func NewModeProgress(totals []uint32) ([]PatternPoint, error) {
	if len(totals) != len(modeRules) {
		return nil, fmt.Errorf("需要依次提供包子、比武、英雄三项累计积分")
	}
	out := make([]PatternPoint, len(modeRules))
	for i, total := range totals {
		last := len(modeStarts) - 1
		if total > modeStarts[last] {
			return nil, fmt.Errorf("模式积分不能超过 %d", modeStarts[last])
		}
		level := 0
		for level < last && total >= modeStarts[level+1] {
			level++
		}
		current, span := uint32(1), uint32(1)
		if level < last {
			current = total - modeStarts[level]
			span = modeStarts[level+1] - modeStarts[level]
		}
		out[i] = PatternPoint{GameMode: PatternGameMode(modeRules[i]), PatternLevel: uint16(level + 1), PatternPoint: current, LevelValue: span}
	}
	return out, nil
}

func ModeTotals(points []PatternPoint) []uint32 {
	result := make([]uint32, len(modeRules))
	for i, p := range points {
		if i >= len(modeRules) || p.PatternLevel == 0 || int(p.PatternLevel) > len(modeStarts) {
			continue
		}
		level := int(p.PatternLevel) - 1
		result[i] = modeStarts[level]
		if level+1 < len(modeStarts) {
			result[i] += min(p.PatternPoint, modeStarts[level+1]-modeStarts[level]-1)
		}
	}
	return result
}

func WithModeWin(points []PatternPoint, rule, reward uint32) ([]PatternPoint, bool) {
	if len(points) != 0 && len(points) != len(modeRules) {
		return points, false
	}
	for i, mode := range modeRules {
		if rule != mode {
			continue
		}
		totals := ModeTotals(points)
		maximum := modeStarts[len(modeStarts)-1]
		if totals[i] >= maximum || reward == 0 {
			return points, false
		}
		totals[i] += min(reward, maximum-totals[i])
		updated, err := NewModeProgress(totals)
		if err != nil {
			return points, false
		}
		return updated, true
	}
	return points, false
}
