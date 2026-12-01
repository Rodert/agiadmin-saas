package httpapi

import (
	"encoding/json"
	"io"
	"net/http"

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
	user, _, err := s.current(r)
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
	result, err := task.SubmitImage(r.Context(), s.db, task.SubmitImageInput{
		TenantID: user.TenantID, UserID: user.ID, IdempotencyKey: body.IdempotencyKey,
		Prompt: body.Prompt, Params: body.Params, SpecID: body.SpecID, RequestedCount: body.RequestedCount,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Location", routePrefix(r)+"/v1/tasks/"+result.TaskNo)
	reply(w, http.StatusAccepted, result)
}
