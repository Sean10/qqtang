package probe

import (
	"container/heap"
	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
	"slices"
)

type goalRoute struct {
	cell  battleengine.Cell
	first battleengine.Direction
	cost  int
	wall  bool
}
type routeQueue []goalRoute

func (q routeQueue) Len() int           { return len(q) }
func (q routeQueue) Less(i, j int) bool { return q[i].cost < q[j].cost }
func (q routeQueue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *routeQueue) Push(x any)        { *q = append(*q, x.(goalRoute)) }
func (q *routeQueue) Pop() any          { n := len(*q) - 1; old := (*q)[n]; *q = (*q)[:n]; return old }

var routeMoves = [...]struct {
	dir    battleengine.Direction
	dr, dc int16
}{
	{battleengine.DirectionUp, -1, 0}, {battleengine.DirectionRight, 0, 1},
	{battleengine.DirectionDown, 1, 0}, {battleengine.DirectionLeft, 0, -1},
}

func (goal *teamObjective) destinations(o battleengine.Observation) []battleengine.Cell {
	if goal.carry != 0 {
		return []battleengine.Cell{goal.home}
	}
	if goal.rule == mapdata.CompetitiveRuleBun {
		if goal.skipUntil[goal.away] > o.ClockMS {
			return nil
		}
		return []battleengine.Cell{goal.away}
	}
	var available []battleengine.Cell
	for _, p := range o.Pickups {
		if p.State == battleengine.PickupAvailable && battleengine.IsSculptureFragment(p.SceneID) && goal.skipUntil[p.Cell] <= o.ClockMS && closestCollector(o, p.Cell) {
			available = append(available, p.Cell)
		}
	}
	return available
}

func closestCollector(o battleengine.Observation, cell battleengine.Cell) bool {
	me, ok := objectiveActor(o)
	if !ok {
		return false
	}
	distance := func(c battleengine.Cell) int {
		dx, dy := int(c.Col-cell.Col), int(c.Row-cell.Row)
		return max(dx, -dx) + max(dy, -dy)
	}
	d := distance(me.Cell)
	for _, a := range o.Actors {
		if a.TeamID != me.TeamID || a.Source != battleengine.ParticipantVirtualAI || a.State != battleengine.ActorActive || a.CarryingObjective {
			continue
		}
		if other := distance(a.Cell); other < d || (other == d && a.PlayerID < me.PlayerID) {
			return false
		}
	}
	return true
}

func (goal *teamObjective) choose(o battleengine.Observation, legal []battleengine.Action, base battleengine.Action) battleengine.Action {
	goal.dropAt = nil
	me, ok := objectiveActor(o)
	if !ok {
		return base
	}
	targets := goal.destinations(o)
	if len(targets) == 0 && goal.rule == mapdata.CompetitiveRuleSculpture {
		// Search public walls until a fragment is exposed. Assign each wall
		// to one teammate without inspecting its hidden contents.
		for i, tile := range o.Grid.Cells {
			if tile.Kind != battleengine.CellBreakable {
				continue
			}
			cell := battleengine.Cell{Row: int16(i / int(o.Grid.Width)), Col: int16(i % int(o.Grid.Width))}
			if closestCollector(o, cell) {
				targets = append(targets, cell)
			}
		}
	}
	if len(targets) == 0 {
		return base
	}
	if goal.carry != 0 {
		base.PlaceBomb = false
	}
	step, ok := routeToObjective(o, me.Cell, targets, goal.carry == 0)
	if !ok {
		if goal.carry != 0 && goal.rule == mapdata.CompetitiveRuleSculpture {
			// Don't put down a fragment just to wait out a passing blast.
			clear := o
			clear.Bombs, clear.Flames = nil, nil
			if _, open := routeToObjective(clear, me.Cell, targets, false); !open {
				goal.dropAt = &me.Cell
				return battleengine.Action{PlayerID: o.PlayerID}
			}
		}
		return base
	}
	action := battleengine.Action{PlayerID: o.PlayerID, Move: step.first}
	if step.wall {
		action.Move = battleengine.DirectionNone
		action.PlaceBomb = true
	} else if step.first != battleengine.DirectionNone {
		// Reach the tile's lane before a right-angle turn. Blindly changing
		// direction at the leading edge leaves actors running into a corner.
		action.Move = centerForTurn(me, step.first)
	}
	if competitiveAIActionAllowed(legal, action) {
		return action
	}
	return base
}

func objectiveActor(o battleengine.Observation) (battleengine.ActorObservation, bool) {
	for _, a := range o.Actors {
		if a.PlayerID == o.PlayerID {
			return a, a.State == battleengine.ActorActive
		}
	}
	return battleengine.ActorObservation{}, false
}

func centerForTurn(a battleengine.ActorObservation, dir battleengine.Direction) battleengine.Direction {
	center := battleengine.PositionAtCellCenter(a.Cell)
	if dir == battleengine.DirectionLeft || dir == battleengine.DirectionRight {
		if a.Position.Y < center.Y-6 {
			return battleengine.DirectionDown
		}
		if a.Position.Y > center.Y+6 {
			return battleengine.DirectionUp
		}
	} else {
		if a.Position.X < center.X-6 {
			return battleengine.DirectionRight
		}
		if a.Position.X > center.X+6 {
			return battleengine.DirectionLeft
		}
	}
	return dir
}

// Only public terrain, revealed fragments and visible bombs influence this
// route. A closed wall costs more than a detour. A carrier cannot open one.
func routeToObjective(o battleengine.Observation, start battleengine.Cell, targets []battleengine.Cell, canBreak bool) (goalRoute, bool) {
	blocked := make(map[battleengine.Cell]bool, len(o.Bombs)+len(o.Flames))
	for _, bomb := range o.Bombs {
		blocked[bomb.Cell] = true
	}
	for _, flame := range o.Flames {
		blocked[flame.Cell] = true
	}
	distances := map[battleengine.Cell]int{start: 0}
	queue := routeQueue{{cell: start}}
	for len(queue) > 0 {
		curr := heap.Pop(&queue).(goalRoute)
		if curr.cost != distances[curr.cell] {
			continue
		}
		if slices.Contains(targets, curr.cell) {
			return curr, true
		}
		prev, _ := o.Grid.Cell(curr.cell)
		for _, move := range routeMoves {
			next := battleengine.Cell{Row: curr.cell.Row + move.dr, Col: curr.cell.Col + move.dc}
			tile, ok := o.Grid.Cell(next)
			if !ok || blocked[next] || tile.Kind == battleengine.CellSolid {
				continue
			}
			wall := tile.Kind == battleengine.CellBreakable
			if wall && !canBreak || !wall && !tile.PlayerPassable(move.dir) || prev.Kind == battleengine.CellOpen && !prev.PlayerExitPassable(move.dir) {
				continue
			}
			cost := curr.cost + 1
			if wall {
				cost += 12
			}
			if best, seen := distances[next]; seen && best <= cost {
				continue
			}
			distances[next] = cost
			node := goalRoute{cell: next, cost: cost, first: curr.first, wall: curr.wall}
			if curr.cell == start {
				node.first = move.dir
				node.wall = wall
			}
			heap.Push(&queue, node)
		}
	}
	return goalRoute{}, false
}
