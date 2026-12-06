package core_test

import (
	"io"
	"net/http/httptest"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// JoinBodies joins each body once, lets the tees' copies go of their chunks and keeps
// the exchange's reservation: the joined bytes are still what it holds (spec 052 #27).
func TestExchange_JoinBodiesLetsTheTeesGo(t *testing.T) {
	b := core.NewBudget(1 << 10)
	res := core.NewReservation(b)
	tr := core.NewTeeReader(newChunkReader("abcdef"), res, 1<<10)
	_, _ = io.ReadAll(tr)
	tw := core.NewTeeWriter(httptest.NewRecorder(), res, 1<<10)
	_, _ = tw.Write([]byte("xy"))
	_, _ = tw.Write([]byte("z"))
	req, _ := core.SealTeeReader(tr)
	resp := core.SealTeeWriter(tw)
	held := core.ReservationHeld(res)
	if held != 9 {
		t.Fatalf("held = %d before the join, want 9", held)
	}

	ex := core.NewExchangeOn(res, req, resp)
	ex.JoinBodies()

	if got := string(ex.Request.Bytes()) + string(ex.Response.Bytes()); got != "abcdefxyz" {
		t.Errorf("joined bodies = %q, want abcdefxyz", got)
	}
	if got := core.TeeReaderCopied(tr); got != 0 {
		t.Errorf("request tee copy holds %d bytes after the join, want 0", got)
	}
	if got := core.TeeWriterCopied(tw); got != 0 {
		t.Errorf("response tee copy holds %d bytes after the join, want 0", got)
	}
	if got := core.ReservationHeld(res); got != held {
		t.Errorf("reservation holds %d after the join, want %d unchanged", got, held)
	}
	ex.Release()
	if b.InUse() != 0 {
		t.Errorf("InUse = %d after Release, want 0", b.InUse())
	}
}
