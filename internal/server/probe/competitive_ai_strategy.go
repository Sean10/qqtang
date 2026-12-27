package probe

import (
	"qqtang/internal/game/battleengine"
	"qqtang/internal/server/application"
)

func (cfg CompetitiveAIConfig) preset() application.AIPreset {
	preset, ok := application.AIPresetByID(cfg.Difficulty)
	if !ok {
		preset, _ = application.AIPresetByID("casual")
	}
	if preset.ID == "classic" && cfg.TickMS != 0 {
		preset.DecisionMS = cfg.TickMS
	}
	return preset
}

func (cfg CompetitiveAIConfig) livePolicy(base battleengine.Policy, goal objectiveDecision, id uint16, steps, phase uint32) battleengine.Policy {
	level := cfg.preset()
	return &competitiveAIDecisionCadencePolicy{
		base: cfg.actorPolicy(base, goal, id), steps: steps, initialWait: phase,
		fixedReaction: level.BombGapMS > 0, bombGap: level.BombGapMS,
	}
}

type objectiveDecision func(battleengine.Observation, []battleengine.Action, battleengine.Action) battleengine.Action

type steadyAIPolicy struct {
	base      battleengine.Policy
	objective objectiveDecision
	openUntil uint32
}

func (cfg CompetitiveAIConfig) actorPolicy(base battleengine.Policy, objective objectiveDecision, id uint16) battleengine.Policy {
	if cfg.Difficulty == "classic" && objective == nil {
		return base
	}
	// Stagger the first bubble so allies don't jointly block their spawn exits.
	actor := &steadyAIPolicy{base: base, objective: objective, openUntil: battleengine.NativeRoundStartClockMS + 600 + uint32(id%8)*100}
	return &battleengine.TacticalSafetyPolicy{Base: actor, EngageWithinMS: battleengine.NativeBombFuseMS}
}

// Holding a direction for an entire casual reaction interval can overshoot
// a turn by multiple cells. Release at the next lane without letting the
// actor re-aim or attack again before its next scheduled decision.
func nextLane(o battleengine.Observation, d battleengine.Direction) int32 {
	me, ok := objectiveActor(o)
	if !ok || d == battleengine.DirectionNone {
		return 0
	}
	center := battleengine.PositionAtCellCenter(me.Cell)
	x, mid := me.Position.X, center.X
	if d == battleengine.DirectionUp || d == battleengine.DirectionDown {
		x, mid = me.Position.Y, center.Y
	}
	if d == battleengine.DirectionLeft || d == battleengine.DirectionUp {
		if x <= mid+6 {
			mid -= battleengine.CellSizePixels
		}
	} else if x >= mid-6 {
		mid += battleengine.CellSizePixels
	}
	return mid
}

func reachedLane(o battleengine.Observation, d battleengine.Direction, goal int32) bool {
	me, ok := objectiveActor(o)
	if !ok {
		return true
	}
	switch d {
	case battleengine.DirectionUp:
		return me.Position.Y <= goal+2
	case battleengine.DirectionDown:
		return me.Position.Y >= goal-2
	case battleengine.DirectionLeft:
		return me.Position.X <= goal+2
	case battleengine.DirectionRight:
		return me.Position.X >= goal-2
	}
	return true
}

// The ordinary safety check can turn every physics frame. Slower presets
// must have a way out after holding the first key for a full reaction time.
func placementWithRetreat(e *battleengine.Engine, a battleengine.Action, legal []battleengine.Action, delay uint32) (battleengine.Action, error) {
	timeline, err := e.DangerTimeline(battleengine.NativeBombFuseMS + battleengine.NativeFlameDurationMS)
	if err != nil {
		return battleengine.Action{}, err
	}
	facts, err := e.TacticalConsequencesForPlayerAtDecision(a.PlayerID, timeline, delay)
	if err != nil {
		return battleengine.Action{}, err
	}
	best := a
	best.PlaceBomb = false
	for _, step := range routeMoves {
		dir := step.dir
		if !facts.BombDirectionWholeCellRefugeFound[dir] {
			continue
		}
		candidate := a
		candidate.Move = dir
		if !competitiveAIActionAllowed(legal, candidate) {
			continue
		}
		cost := facts.BombDirectionEarliestRefuge
		if !best.PlaceBomb || cost[dir] < cost[best.Move] || cost[dir] == cost[best.Move] && dir == a.Move {
			best = candidate
		}
	}
	return best, nil
}

// A direction can be legal this frame yet cross a known flame line before
// the next decision. Once outside the wave, wait on the safe tile instead.
func avoidWalkingBackIntoBlast(e *battleengine.Engine, o battleengine.Observation, a battleengine.Action) battleengine.Action {
	if len(o.Bombs) == 0 || a.Move == battleengine.DirectionNone {
		return a
	}
	me, ok := objectiveActor(o)
	if !ok {
		return a
	}
	timeline, err := e.DangerTimeline(battleengine.NativeBombFuseMS + battleengine.NativeFlameDurationMS)
	if err != nil {
		return a
	}
	if _, danger := timeline.ImpactAt(me.Cell); danger {
		return a
	}
	for _, step := range routeMoves {
		if step.dir != a.Move {
			continue
		}
		next := battleengine.Cell{Row: me.Cell.Row + step.dr, Col: me.Cell.Col + step.dc}
		if _, danger := timeline.ImpactAt(next); danger {
			return battleengine.Action{PlayerID: o.PlayerID}
		}
	}
	return a
}

func (p *steadyAIPolicy) ChooseAction(o battleengine.Observation, legal []battleengine.Action) (battleengine.Action, error) {
	return p.ChooseActionWithSnapshot(nil, o, legal)
}
func (p *steadyAIPolicy) ChooseActionWithSnapshot(e *battleengine.Engine, o battleengine.Observation, legal []battleengine.Action) (battleengine.Action, error) {
	var action battleengine.Action
	var err error
	if policy, ok := p.base.(battleengine.SnapshotPolicy); ok && e != nil {
		action, err = policy.ChooseActionWithSnapshot(e, o, legal)
	} else {
		action, err = p.base.ChooseAction(o, legal)
	}
	if err != nil {
		return battleengine.Action{}, err
	}
	if p.objective != nil {
		action = p.objective(o, legal, action)
	}
	if o.ClockMS < p.openUntil && action.PlaceBomb {
		move := action
		move.PlaceBomb = false
		if competitiveAIActionAllowed(legal, move) {
			return move, nil
		}
	}
	return action, nil
}
