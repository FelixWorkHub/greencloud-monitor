package web

import (
	"errors"
	"net/http"

	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/store"
	"greencloud-monitor/internal/syslog"
	"greencloud-monitor/internal/version"
)

type generalSettingsResponse struct {
	Settings   model.GeneralSettings `json:"settings"`
	AppVersion string                `json:"app_version"`
}

func (s *Server) handleGetGeneral(w http.ResponseWriter, r *http.Request) {
	g, err := s.st.LoadGeneralSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot load general settings")
		return
	}
	writeJSON(w, http.StatusOK, generalSettingsResponse{Settings: g, AppVersion: version.Short()})
}

func (s *Server) handlePutGeneral(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > maxBodyBytes {
		writeDecodeError(w, &http.MaxBytesError{Limit: maxBodyBytes})
		return
	}
	var in model.GeneralSettings
	if err := decodeJSON(w, r, &in); err != nil {
		writeDecodeError(w, err)
		return
	}
	g, err := s.st.SaveGeneralSettings(r.Context(), in, s.now().UnixMilli())
	if errors.Is(err, store.ErrInvalidGeneralSettings) {
		writeError(w, http.StatusBadRequest, "invalid general settings")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save general settings")
		return
	}
	s.log.Info(r.Context(), model.LogModSystem, "已更新通用设置", syslog.BuildDetailV1(
		"system.general_updated", "settings", "", "", "", map[string]any{},
	))
	writeJSON(w, http.StatusOK, generalSettingsResponse{Settings: g, AppVersion: version.Short()})
}
