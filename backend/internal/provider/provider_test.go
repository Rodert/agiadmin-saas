package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

type testProvider string

func (p testProvider) Type() string { return string(p) }
func (p testProvider) Generate(context.Context, Request) (Result, error) {
	return Result{UpstreamTaskID: string(p)}, nil
}

func TestRegistrySelectsProviderByType(t *testing.T) {
	registry := NewRegistry(nil, testProvider("first"), testProvider("second"), testProvider("first"))
	provider, ok := registry.Get("first")
	if !ok || provider.Type() != "first" {
		t.Fatalf("Get(first) = %v, %t", provider, ok)
	}
	result, err := provider.Generate(context.Background(), Request{})
	if err != nil || result.UpstreamTaskID != "first" {
		t.Fatalf("first provider result = %+v, %v", result, err)
	}
	if _, ok := registry.Get("missing"); ok {
		t.Fatal("registry found an unregistered provider")
	}
}

func TestDemoProviderReturnsRequestedOutputs(t *testing.T) {
	result, err := NewDemoProvider().Generate(context.Background(), Request{Model: "sample-model", Count: 2})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if result.UpstreamTaskID != "demo-local" || len(result.Outputs) != 2 {
		t.Fatalf("unexpected demo result: %+v", result)
	}
	for index, output := range result.Outputs {
		suffix := fmt.Sprintf("%d", index)
		if output.Key != "demo-"+suffix || output.URL != "demo://sample-model/"+suffix {
			t.Errorf("output %d = %+v", index, output)
		}
	}
	var usage struct {
		Provider string `json:"provider"`
		Count    int    `json:"count"`
	}
	if err := json.Unmarshal(result.Usage, &usage); err != nil {
		t.Fatalf("invalid usage JSON: %v", err)
	}
	if usage.Provider != "demo" || usage.Count != 2 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
}

func TestDemoProviderUsesOneOutputForNonPositiveCount(t *testing.T) {
	for _, count := range []int{0, -1} {
		result, err := NewDemoProvider().Generate(context.Background(), Request{Model: "sample", Count: count})
		if err != nil || len(result.Outputs) != 1 {
			t.Errorf("Generate(count=%d) = %+v, %v", count, result, err)
		}
	}
}
