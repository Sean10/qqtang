package gm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestModeAndHonorUpdate(t *testing.T) {
	p := game.DefaultPlayerProfile()
	var u updateAccountRequest
	if err := json.Unmarshal([]byte(`{"honor":321,"mode_points":[1250,200000,95000],"points":1000,"adventure_points":573}`), &u); err != nil {
		t.Fatal(err)
	}
	if err := applyAccountUpdate(&p, u); err != nil {
		t.Fatal(err)
	}
	if p.Honor != 321 || len(p.PatternPoints) != 3 || p.PatternPoints[0].PatternLevel != 2 || p.PatternPoints[1].PatternLevel != 7 ||
		p.PatternPoints[2].PatternLevel != 5 || p.GameInfo.Degree != 2 || p.GameInfo.ExtPoint != 573 {
		t.Fatalf("GM update failed %+v", p)
	}
	if err := applyAccountUpdate(&p, updateAccountRequest{}); err != nil || p.Honor != 321 || p.PatternPoints[0].PatternPoint != 750 {
		t.Fatal("partial update reset unrelated progress")
	}
	var bad updateAccountRequest
	if err := json.Unmarshal([]byte(`{"mode_points":[1,2,200001]}`), &bad); err != nil {
		t.Fatal(err)
	}
	if err := applyAccountUpdate(&p, bad); err == nil {
		t.Fatal("accepted out-of-range points")
	}
}

func TestGMModeControlsAndSavedProgress(t *testing.T) {
	root := t.TempDir()
	store, err := persistence.OpenPlayerStore(filepath.Join(root, "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	if err := store.Save(context.Background(), 3, profile); err != nil {
		t.Fatal(err)
	}
	catalog, _ := equipment.NewCatalog(nil)
	gm, err := New(store, nil, catalog, root, func(uint32) game.PlayerProfile { return profile })
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(gm.Handler())
	defer web.Close()
	for path, labels := range map[string][]string{
		"":                 {"profile-honor", "profile-modes", "mode-progress.js"},
		"mode-progress.js": {"包子", "比武", "英雄"},
		"app.js":           {"mode_points", "profile-honor", "mode_levels"},
		"api/progression":  {"mode_levels", "50000", "200000"},
	} {
		r, e := web.Client().Get(web.URL + "/gm/" + path)
		if e != nil {
			t.Fatal(e)
		}
		text := readBody(t, r)
		for _, label := range labels {
			if !strings.Contains(text, label) {
				t.Errorf("missing %s in %s", label, path)
			}
		}
	}
	url := web.URL + "/gm/api/accounts/3"
	for _, input := range []struct {
		body   string
		status int
	}{
		{`{"honor":500,"mode_points":[1250,200000,95000],"points":1000,"adventure_points":573}`, 200},
		{`{"honor":1234,"mode_points":[1,2,-1]}`, 400},
		{`{"honor":1234,"mode_points":[1,2,200001]}`, 400},
		{`{"mode_points":[3]}`, 400},
		{`{"money":9000}`, 200},
	} {
		r := requestJSON(t, web.Client(), http.MethodPut, url, input.body)
		if r.StatusCode != input.status {
			t.Errorf("%s status %d: %s", input.body, r.StatusCode, readBody(t, r))
		} else {
			r.Body.Close()
		}
	}
	r, err := web.Client().Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var detail accountDetail
	if err = json.NewDecoder(r.Body).Decode(&detail); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(detail.ModePoints, []uint32{1250, 200000, 95000}) || detail.Profile.Honor != 500 ||
		detail.Profile.GameInfo.Degree != 2 || detail.Profile.GameInfo.Money != 9000 || detail.Profile.GameInfo.ExtPoint != 573 {
		t.Fatalf("incorrect persisted GM state %+v", detail)
	}
}
