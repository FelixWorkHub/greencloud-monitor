package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"greencloud-monitor/internal/model"
	"greencloud-monitor/internal/notify"
	"greencloud-monitor/internal/syslog"
)

// Read through the size limit even for malformed JSON. Distinguish omitted
// optional fields from explicit null, which encoding/json otherwise ignores.
func decodeMailRequest(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		return err
	}
	if allowEmpty && len(body) == 0 {
		return nil
	}
	var fields map[string]*json.RawMessage
	if err = json.Unmarshal(body, &fields); err != nil || fields == nil {
		return errors.New("expected one object")
	}
	for key, raw := range fields {
		if raw == nil || key != strings.ToLower(key) || (key == "template" || key == "scenario") && string(*raw) == `""` {
			return errors.New("invalid mail field")
		}
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func writeMailError(w http.ResponseWriter, err error) {
	if errors.Is(err, notify.ErrSettingsStorage) {
		writeError(w, http.StatusInternalServerError, notify.ErrSettingsStorage.Error())
		return
	}
	writeError(w, http.StatusBadRequest, err.Error())
}

func (s *Server) handleGetTemplates(w http.ResponseWriter, r *http.Request) {
	if s.mailer == nil {
		writeError(w, http.StatusServiceUnavailable, "mailer unavailable")
		return
	}
	out, err := s.mailer.TemplateSettings(r.Context())
	if err != nil {
		writeMailError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutTemplates(w http.ResponseWriter, r *http.Request) {
	if s.mailer == nil {
		writeError(w, http.StatusServiceUnavailable, "mailer unavailable")
		return
	}
	var req struct {
		Templates model.NotificationTemplates `json:"templates"`
	}
	if err := decodeMailRequest(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	out, err := s.mailer.SaveTemplates(r.Context(), req.Templates)
	if err != nil {
		writeMailError(w, err)
		return
	}
	s.log.Info(r.Context(), model.LogModNotify, "已更新通知邮件模板", syslog.BuildDetailV1("notify.templates_updated", "settings", "", "", "", nil))
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePreviewTemplate(w http.ResponseWriter, r *http.Request) {
	if s.mailer == nil {
		writeError(w, http.StatusServiceUnavailable, "mailer unavailable")
		return
	}
	var req struct {
		Kind     string                     `json:"kind"`
		Template model.NotificationTemplate `json:"template"`
		Scenario string                     `json:"scenario"`
	}
	if err := decodeMailRequest(w, r, &req, false); err != nil {
		writeDecodeError(w, err)
		return
	}
	out, err := s.mailer.Preview(r.Context(), req.Kind, req.Scenario, req.Template)
	if err != nil {
		writeMailError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
