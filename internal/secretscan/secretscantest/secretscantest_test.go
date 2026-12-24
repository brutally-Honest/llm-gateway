package secretscantest_test

import (
	"reflect"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/secretscan"
	"github.com/brutally-honest/llm-gateway/internal/secretscan/secretscantest"
)

// AC5: each made-up value is found as its own format and no other.
func TestValuesAreFoundAsTheirFormat(t *testing.T) {
	r, err := secretscan.New(secretscan.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range secretscantest.Names() {
		for seed := range uint64(20) {
			if got := r.Find("x " + secretscantest.Value(name, seed) + " y"); !reflect.DeepEqual(got, []string{name}) {
				t.Errorf("%s, seed %d: Find = %q", name, seed, got)
			}
		}
	}
}
