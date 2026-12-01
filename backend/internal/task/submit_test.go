package task

import (
	"encoding/json"
	"testing"
)

func TestValidateInput(t *testing.T) {
	valid := SubmitImageInput{
		TenantID: 1, UserID: 2, IdempotencyKey: "request-123", Prompt: "a red fox",
		Params: []byte(`{"size":"1024x1024"}`), SpecID: 3, RequestedCount: 1,
	}
	tests := []struct {
		name   string
		change func(*SubmitImageInput)
		want   error
	}{
		{name: "valid input", want: nil},
		{name: "tenant required", change: func(in *SubmitImageInput) { in.TenantID = 0 }, want: ErrInput},
		{name: "user required", change: func(in *SubmitImageInput) { in.UserID = 0 }, want: ErrInput},
		{name: "idempotency key minimum", change: func(in *SubmitImageInput) { in.IdempotencyKey = "short" }, want: ErrInput},
		{name: "prompt required", change: func(in *SubmitImageInput) { in.Prompt = "  " }, want: ErrInput},
		{name: "spec required", change: func(in *SubmitImageInput) { in.SpecID = 0 }, want: ErrInput},
		{name: "count minimum", change: func(in *SubmitImageInput) { in.RequestedCount = 0 }, want: ErrInput},
		{name: "count maximum", change: func(in *SubmitImageInput) { in.RequestedCount = 65 }, want: ErrInput},
		{name: "parameters must be valid JSON", change: func(in *SubmitImageInput) { in.Params = []byte(`{"x":`) }, want: ErrInput},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := valid
			if test.change != nil {
				test.change(&input)
			}
			if err := validateInput(&input); err != test.want {
				t.Fatalf("validateInput() error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestNormalizeJSON(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		want  string
		bad   bool
	}{
		{name: "empty object default", input: nil, want: `{}`},
		{name: "whitespace and object keys normalized", input: []byte(` { "b" : 2, "a" : 1 } `), want: `{"a":1,"b":2}`},
		{name: "numeric precision retained", input: []byte(`{"n":1.2300}`), want: `{"n":1.2300}`},
		{name: "trailing JSON rejected", input: []byte(`{} {}`), bad: true},
		{name: "malformed JSON rejected", input: []byte(`{"n":`), bad: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := normalizeJSON(test.input)
			if test.bad {
				if err == nil {
					t.Fatal("normalizeJSON() accepted invalid input")
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeJSON() error = %v", err)
			}
			if string(got) != test.want {
				t.Fatalf("normalizeJSON() = %s, want %s", got, test.want)
			}
			if !json.Valid(got) {
				t.Fatalf("normalized value is invalid JSON: %s", got)
			}
		})
	}
}

func TestValidateInputTrimsSubmissionFields(t *testing.T) {
	input := SubmitImageInput{
		TenantID: 1, UserID: 2, IdempotencyKey: "  request-123  ", Prompt: "  a red fox  ", SpecID: 3, RequestedCount: 1,
	}
	if err := validateInput(&input); err != nil {
		t.Fatalf("validateInput() error = %v", err)
	}
	if input.IdempotencyKey != "request-123" || input.Prompt != "a red fox" {
		t.Fatalf("input fields were not trimmed: %+v", input)
	}
}
