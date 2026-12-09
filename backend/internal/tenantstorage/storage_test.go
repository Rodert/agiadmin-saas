package tenantstorage

import (
	"context"
	"errors"
	"testing"
)

func TestMaskSecretNeverEchoes(t *testing.T) {
	cases := map[string]string{
		"":                        "",
		"short":                   "****",
		"12345678":                "****",
		"AKIAIOSFODNN7EXAMPLE":    "AKIA****LE",
		"  AKIAIOSFODNN7EXAMPLE ": "AKIA****LE",
	}
	for in, want := range cases {
		if got := MaskSecret(in); got != want {
			t.Errorf("MaskSecret(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListRequiresAuditedAdmin(t *testing.T) {
	svc := &Service{}
	if _, err := svc.List(context.Background(), Query{}); !errors.Is(err, ErrInput) {
		t.Fatalf("err = %v, want ErrInput", err)
	}
	if _, err := svc.List(context.Background(), Query{AdminID: 1, PageSize: 201}); !errors.Is(err, ErrInput) {
		t.Fatalf("err = %v, want ErrInput", err)
	}
}
