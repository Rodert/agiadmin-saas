package provider

import (
	"context"
	"encoding/json"
	"fmt"
)

// DemoProvider keeps the local development flow executable without contacting
// an external model service. A real adapter can use the same small contract.
type DemoProvider struct{}

func NewDemoProvider() DemoProvider { return DemoProvider{} }

func (DemoProvider) Type() string { return "demo" }

func (DemoProvider) Generate(_ context.Context, request Request) (Result, error) {
	count := request.Count
	if count < 1 {
		count = 1
	}
	outputs := make([]Output, 0, count)
	for index := 0; index < count; index++ {
		outputs = append(outputs, Output{
			Key: fmt.Sprintf("demo-%d", index),
			URL: fmt.Sprintf("demo://%s/%d", request.Model, index),
		})
	}
	usage, _ := json.Marshal(map[string]any{"provider": "demo", "count": count})
	return Result{UpstreamTaskID: "demo-local", Usage: usage, Outputs: outputs}, nil
}
