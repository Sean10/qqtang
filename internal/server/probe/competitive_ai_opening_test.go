package probe

import (
	"os"
	"testing"

	"qqtang/internal/game/battleai"
	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
)

// Compare the first ten playable seconds under identical spawns, roles,
// random seeds, model and CPU budget. No player database or network traffic.
func TestSeededAIOpenings(t *testing.T) {
	if os.Getenv("QQT_TEST_AI_OPENINGS") == "" {
		t.Skip("opt in with QQT_TEST_AI_OPENINGS and local model/asset paths")
	}
	cat := teamAICatalog(t)
	policy, err := battleai.LoadDeploymentPolicy(battleai.DeploymentPolicyConfig{
		ModelPath: os.Getenv("QQTANG_TEST_ONNX_MODEL"), MetadataPath: os.Getenv("QQTANG_TEST_ONNX_METADATA"),
		SharedLibraryPath: os.Getenv("QQTANG_TEST_ONNX_RUNTIME"), IntraOpThreads: 1, InterOpThreads: 1,
		ActorPolicyConfig: battleai.ActorPolicyConfig{DecisionMS: 100, DangerHorizonMS: 3500},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer policy.Closer.Close()
	factory := policy.Policy.(interface {
		NewSeededActorPolicy(uint64) battleengine.Policy
	})
	for _, difficulty := range []string{"classic", "casual", "beginner", "normal", "expert"} {
		for _, id := range []uint32{1, 105, 801, 1201} {
			entry, ok := cat.CompetitiveMap(id)
			if !ok {
				t.Fatalf("missing map %d", id)
			}
			totals := [4]int{}
			for i := range 4 {
				v := simulateOpening(t, entry, uint32(1451+i*113), CompetitiveAIConfig{Difficulty: difficulty}, factory.NewSeededActorPolicy)
				for k := range totals {
					totals[k] += v[k]
				}
			}
			t.Logf("level=%s map=%d bots=%d bombs=%d selfHits=%d totalHits=%d", difficulty, id, totals[0], totals[1], totals[2], totals[3])
			if totals[1] == 0 {
				t.Errorf("%s map %d has no active placements", difficulty, id)
			}
			if difficulty == "casual" && totals[2] > totals[0]/8 {
				t.Errorf("casual map %d: %d opening self-hits in %d starts", id, totals[2], totals[0])
			}
		}
	}
}

func simulateOpening(t *testing.T, entry mapdata.CompetitiveMap, seed uint32, cfg CompetitiveAIConfig, newPolicy func(uint64) battleengine.Policy) [4]int {
	t.Helper()
	n := int(entry.PlayerLimit)
	members := make([]battleengine.NativeRuntimeParticipant, 0, n)
	policies := make(map[uint16]battleengine.Policy)
	phases := cfg.preset().DecisionMS / 20
	for i := range n {
		id := uint16(i + 20001)
		team := byte(i + 1)
		if entry.SupportsTeamAI() {
			team = byte(i/(n/2) + 1)
		}
		members = append(members, battleengine.NativeRuntimeParticipant{PlayerID: id, TeamID: team, RoleID: uint16(i + 1), Source: battleengine.ParticipantVirtualAI})
		model := newPolicy(competitiveAISampleSeed(1, seed, seed+7, id))
		var goal objectiveDecision
		if entry.Rule == mapdata.CompetitiveRuleBun {
			enemy := 3 - team
			base := entry.ObjectiveCells[enemy-1]
			g := &teamObjective{rule: entry.Rule, away: battleengine.Cell{Row: int16(base.Row) + 1, Col: int16(base.Col) + 1}}
			goal = g.choose
		} else if entry.Rule == mapdata.CompetitiveRuleSculpture {
			goal = (&teamObjective{rule: entry.Rule}).choose
		}
		policies[id] = cfg.livePolicy(model, goal, id, phases, competitiveAIDecisionPhase(1, seed, seed+7, id, phases))
	}
	r, err := battleengine.NewRuntimeFromCompetitiveMap(entry, battleengine.CompetitiveRuntimeOptions{SpawnSeed: seed, ItemSeed: seed + 7, SpawnMode: battleengine.NativeSpawnModeForMap(entry, true), TickMS: 20, TrapDurationMS: 6000, Participants: members, Policies: policies})
	if err != nil {
		t.Fatal(err)
	}
	count := [4]int{n}
	for range 500 {
		trace, err := r.StepWithTrace(nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range trace.Events {
			switch e.Kind {
			case battleengine.EventBombPlaced:
				count[1]++
			case battleengine.EventActorTrapped:
				if e.TargetID == e.PlayerID {
					count[2]++
				}
				count[3]++
			case battleengine.EventMatchEnded:
				return count
			}
		}
	}
	return count
}
