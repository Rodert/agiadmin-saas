package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"agiadmin/backend/internal/moderation"
	"agiadmin/backend/internal/task"
)

type imageSubmission struct {
	IdempotencyKey string          `json:"idempotency_key"`
	Prompt         string          `json:"prompt"`
	Params         json.RawMessage `json:"params"`
	SpecID         int64           `json:"spec_id"`
	RequestedCount int             `json:"requested_count"`
}

func (s *server) submitImage(w http.ResponseWriter, r *http.Request) {
	user, key, err := s.currentOrAPIKeyScope(r, "image")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var body imageSubmission
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 70*1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		s.fail(w, r, task.ErrInput)
		return
	}
	// Results land in the tenant's own bucket; without a complete
	// storage config reject before freezing any points.
	if err := s.requireTenantStorage(r, user.TenantID); err != nil {
		if errors.Is(err, errStorageNotConfigured) {
			reply(w, http.StatusForbidden, map[string]string{
				"error":   "storage_not_configured",
				"message": "本站尚未配置对象存储，无法受理生图；请先在租户后台「对象存储」完成配置",
			})
			return
		}
		s.fail(w, r, err)
		return
	}
	result, err := task.SubmitImage(r.Context(), s.db, task.SubmitImageInput{
		TenantID: user.TenantID, UserID: user.ID, APIKeyID: key.ID, IdempotencyKey: body.IdempotencyKey,
		Prompt: body.Prompt, Params: body.Params, SpecID: body.SpecID, RequestedCount: body.RequestedCount,
	})
	if err != nil {
		var blocked *moderation.BlockedError
		if errors.As(err, &blocked) {
			replyContentBlocked(w, blocked.Result)
			return
		}
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Location", routePrefix(r)+"/v1/tasks/"+result.TaskNo)
	reply(w, http.StatusAccepted, result)
}
