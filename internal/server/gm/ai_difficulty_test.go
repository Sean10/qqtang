package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"qqtang/internal/server/application"
	"testing"
)

func TestAIDifficultyChangesNextMatchAndPersists(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "practice.sqlite")
	levels, err := application.OpenAISettings(path, "")
	if err != nil {
		t.Fatal(err)
	}
	api := &Server{aiSettings: levels}
	web := httptest.NewServer(api.Handler())
	defer web.Close()
	url := web.URL + "/gm/api/ai"
	old := levels.Current()
	if old.ID != "casual" || old.DecisionMS != 500 || old.BombGapMS < 1500 {
		t.Fatalf("default: %+v", old)
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"level":"impossible"}`, 400}, {`{"level":"normal","other":1}`, 400},
		{`{"level":"normal"}`, 200}, {`{"level":""}`, 400},
	} {
		r := requestJSON(t, web.Client(), "PUT", url, tc.body)
		if r.StatusCode != tc.status {
			t.Errorf("%s: %d", tc.body, r.StatusCode)
		}
		r.Body.Close()
	}
	if old.ID != "casual" || levels.Current().ID != "normal" {
		t.Fatal("incorrect snapshot")
	}
	loaded, err := application.OpenAISettings(path, "expert")
	if err != nil || loaded.Current().ID != "normal" {
		t.Fatalf("restart: %v", err)
	}
	resp, err := web.Client().Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var data struct {
		Level   string                 `json:"level"`
		Presets []application.AIPreset `json:"presets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil || len(data.Presets) != 5 || data.Level != "normal" {
		t.Fatalf("read: %+v %v", data, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("level request touched player database")
	}
	req, _ := http.NewRequest("PUT", url, nil)
	req.Header.Set("Origin", "https://invalid.example")
	r, err := web.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("cross origin request status=%d", r.StatusCode)
	}
}

func TestAIDifficultyDisabledAndReadOnlyMethods(t *testing.T) {
	for _, tc := range []struct {
		enabled bool
		method  string
		status  int
	}{
		{false, http.MethodGet, http.StatusOK},
		{false, http.MethodPut, http.StatusConflict},
		{true, http.MethodDelete, http.StatusMethodNotAllowed},
	} {
		s := &Server{}
		if tc.enabled {
			levels, err := application.OpenAISettings(":memory:", "casual")
			if err != nil {
				t.Fatal(err)
			}
			if err = WithAISettings(levels)(s); err != nil {
				t.Fatal(err)
			}
		}
		writer := httptest.NewRecorder()
		s.handleAI(writer, httptest.NewRequest(tc.method, "/gm/api/ai", nil))
		if writer.Code != tc.status || writer.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("enabled=%t %s status=%d", tc.enabled, tc.method, writer.Code)
		}
	}
}

func TestAIDifficultyRejectsMalformedFileAndFailedWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "practice.sqlite")
	if _, err := application.OpenAISettings(path, "wild"); err == nil {
		t.Fatal("invalid default")
	}
	levels, err := application.OpenAISettings(path, "expert")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path+".ai.json", []byte("malformed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := application.OpenAISettings(path, ""); err == nil {
		t.Fatal("invalid file")
	}
	if err = os.Rename(dir, dir+"-moved"); err != nil {
		t.Fatal(err)
	}
	defer os.Rename(dir+"-moved", dir)
	if err = levels.Set("beginner"); err == nil || levels.Current().ID != "expert" {
		t.Fatal("failed write changed live setting")
	}
}
