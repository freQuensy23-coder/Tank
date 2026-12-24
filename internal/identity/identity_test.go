package identity_test

import (
	"os"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/identity"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func registry(t *testing.T, files map[string][]byte) (*identity.Registry, error) {
	t.Helper()
	gen, err := config.NewTestGeneration(testkit.Generation(t).Settings(), files, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	return identity.New(identity.Deps{Gen: gen})
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

func optional(v any) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

func texts(v any) []string { return record.Strings(record.Record{"v": v}, "v") }

func TestParity_registry_identities(t *testing.T) {
	raw, err := os.ReadFile("../toolargs/testdata/config/registry.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := registry(t, map[string][]byte{"registry.yaml": raw})
	if err != nil {
		t.Fatal(err)
	}
	with := func(run func(args []any) (any, error)) func(golden.Case) (any, error) {
		return func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			return run(args)
		}
	}
	golden.Run(t, "testdata/golden/identity.jsonl.gz", map[string]func(golden.Case) (any, error){
		"entity": with(func(a []any) (any, error) { return r.ResolveEntity(text(a[0]), text(a[1]), text(a[2])), nil }),
		"token":  with(func(a []any) (any, error) { return r.ResolveToken(a[0], text(a[1])), nil }),
		"tokens": with(func(a []any) (any, error) {
			values, _ := a[0].([]any)
			return r.ResolveTokens(values, text(a[1])), nil
		}),
		"identities": with(func(a []any) (any, error) { return r.NameIdentities(text(a[0])), nil }),
		"key_for": with(func(a []any) (any, error) {
			if key, found := r.RegistryKeyFor(text(a[0]), text(a[1])); found {
				return key, nil
			}
			return nil, nil
		}),
		"named_entity": with(func(a []any) (any, error) {
			return r.EntityIdentity(optional(a[0]), optional(a[1]), text(a[2]))
		}),
		"named_tokens": with(func(a []any) (any, error) {
			return r.TokenIdentities(texts(a[0]), texts(a[1]), text(a[2]))
		}),
	}, golden.CompareOptions{})
}

func TestNewNeedsTheRegistry(t *testing.T) {
	if _, err := registry(t, map[string][]byte{}); err == nil {
		t.Error("a configuration without a registry was accepted")
	}
}
