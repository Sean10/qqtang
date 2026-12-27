package gm

import (
	"net/http"
	"qqtang/internal/server/application"
)

func WithAISettings(settings *application.AISettings) Option {
	return func(s *Server) error { s.aiSettings = settings; return nil }
}
func (s *Server) handleAI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.aiSettings == nil {
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]bool{"enabled": false})
		} else {
			writeError(w, http.StatusConflict, "服务器没有启用 AI")
		}
		return
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var input struct {
			Level string `json:"level"`
		}
		if !decodeJSONBody(w, r, &input) {
			return
		}
		if _, ok := application.AIPresetByID(input.Level); !ok {
			writeError(w, http.StatusBadRequest, "请选择有效的 AI 难度")
			return
		}
		if err := s.aiSettings.Set(input.Level); err != nil {
			writeError(w, http.StatusInternalServerError, "难度未保存，请检查服务端存档目录权限")
			return
		}
	default:
		writeMethodNotAllowed(w, http.MethodGet, http.MethodPut)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "level": s.aiSettings.Current().ID, "presets": application.AIPresets()})
}
