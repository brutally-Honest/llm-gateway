package hooks_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/brutally-honest/llm-gateway/internal/hooks"
	"github.com/brutally-honest/llm-gateway/internal/launch"
)

// Spec 065 AC2, AC13: a delivery's launch id reaches OnStored when it has the id's form, and
// no other text does. It is in no stored record and no log line.
func TestHandler_LaunchHeader(t *testing.T) {
	const id = "launch-0123456789abcdef"
	st := &fakeStore{}
	log, buf, _ := logger()
	c := cfg(8, 1, 1<<20, findMapper("c", toolMapper))
	got := make(chan string, 8)
	c.OnStored = func(h hooks.HookStored) { got <- h.Launch }
	s := hooks.NewSink(c, st, log)
	t.Cleanup(func() { closeSink(t, s) })
	r := chi.NewRouter()
	hooks.NewHandler(s, 1024, true).Mount(r)
	for header, want := range map[string]string{id: id, "": "", "launch-1": "", "my secret": "", id + "0": ""} {
		if w := post(r, "127.0.0.1", `{"a":1}`, map[string]string{launch.Header: header}); w.Code != 200 {
			t.Fatalf("status %d", w.Code)
		}
		if g := <-got; g != want {
			t.Errorf("header %q gave %q, want %q", header, g, want)
		}
	}
	all := fmt.Sprintf("%+v", st.records()) + buf.String()
	if strings.Contains(all, id) || strings.Contains(all, "my secret") {
		t.Errorf("the header was kept: %s", all)
	}
}
