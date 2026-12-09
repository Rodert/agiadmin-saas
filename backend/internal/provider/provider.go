package provider

import (
	"context"
	"encoding/json"
)

// Request is the provider-neutral part of one model call. Provider adapters
// translate it into their own request format.
type Request struct {
	RequestID string
	Endpoint  string
	SecretRef string
	Model     string
	Prompt    string
	Params    json.RawMessage
	Count     int
}

type Result struct {
	UpstreamTaskID string
	Usage          json.RawMessage
	Outputs        []Output
}

type Output struct {
	Key string
	URL string
}

// Provider is intentionally small. Queue orchestration and billing stay
// outside adapters so a provider can be replaced without changing tasks.
type Provider interface {
	Type() string
	Generate(context.Context, Request) (Result, error)
}

type Registry struct {
	providers map[string]Provider
}

func NewRegistry(items ...Provider) *Registry {
	registry := &Registry{providers: make(map[string]Provider, len(items))}
	for _, item := range items {
		if item != nil && item.Type() != "" {
			registry.providers[item.Type()] = item
		}
	}
	return registry
}

func (r *Registry) Get(providerType string) (Provider, bool) {
	item, ok := r.providers[providerType]
	return item, ok
}
