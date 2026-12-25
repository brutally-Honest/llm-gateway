package netproxy_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/netproxy"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// fakeClaim answers for one user name; hold keeps the answer until it is closed.
type fakeClaim struct {
	session store.SessionIdent
	ok      bool
	hold    chan struct{}
}

func (c fakeClaim) End(done func(store.SessionIdent, bool)) {
	if c.hold == nil {
		done(c.session, c.ok)
		return
	}
	go func() { <-c.hold; done(c.session, c.ok) }()
}

// Spec 065 AC2, AC6: a connection's user name decides its session; without one, or with one
// that leads nowhere, the connection belongs to the one active session, as before. The
// proxy never asks for credentials and refuses nobody.
func TestNetProxy_ClaimDecidesSession(t *testing.T) {
	st := &fakeStore{got: make(chan core.Effect, 16)}
	rec := netproxy.NewRecorder(st, func() (store.SessionIdent, bool) { return session, true }, nil, zap.NewNop())
	p := netproxy.New(rec, zap.NewNop())
	own := store.SessionIdent{Principal: "local", Client: "client-b", Key: "own"}
	hold := make(chan struct{})
	var mu sync.Mutex
	var asked []string
	p.SetClaims(func(user string) netproxy.Claim {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, user)
		switch user {
		case "mine":
			return fakeClaim{session: own, ok: true}
		case "late":
			return fakeClaim{session: own, ok: true, hold: hold}
		case "nowhere":
			return fakeClaim{}
		}
		return nil
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	t.Cleanup(up.Close)
	tls := httptest.NewTLSServer(up.Config.Handler)
	t.Cleanup(tls.Close)
	p.ListenHTTP(ln)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		p.Shutdown(ctx)
		rec.Close(ctx)
	})
	get := func(target, header string, user *url.Userinfo) {
		t.Helper()
		pu := &url.URL{Scheme: "http", Host: ln.Addr().String(), User: user}
		tr := tls.Client().Transport.(*http.Transport).Clone()
		tr.Proxy = http.ProxyURL(pu)
		if header != "" {
			tr.ProxyConnectHeader = http.Header{"Proxy-Authorization": {header}}
		}
		res, err := (&http.Client{Transport: tr}).Get(target)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d", res.StatusCode)
		}
		tr.CloseIdleConnections()
	}
	for _, c := range []struct {
		name, header string
		user         *url.Userinfo
		want         string
	}{
		{"known", "", url.UserPassword("mine", "x"), "own"},
		{"no password", "", url.User("mine"), "own"},
		{"none", "", nil, "s1"},
		{"unknown user", "", url.UserPassword("alice", "pw"), "s1"},
		{"leads nowhere", "", url.UserPassword("nowhere", "x"), "s1"},
		{"another scheme", "Bearer mine", nil, "s1"},
		{"not base64", "Basic %%%", nil, "s1"},
		{"no credentials", "Basic", nil, "s1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			get(tls.URL, c.header, c.user)
			if e := st.next(t); e.SessionKey != c.want || e.Via != "connect" {
				t.Errorf("a tunnel went to %q via %s, want %q", e.SessionKey, e.Via, c.want)
			}
			if c.header != "" {
				return
			}
			get(up.URL, "", c.user)
			if e := st.next(t); e.SessionKey != c.want || e.Via != "http" {
				t.Errorf("a plain request went to %q via %s, want %q", e.SessionKey, e.Via, c.want)
			}
		})
	}
	// AC5: an answer that comes later keeps nothing else waiting.
	get(up.URL, "", url.User("late"))
	get(up.URL, "", nil)
	if e := st.next(t); e.SessionKey != "s1" {
		t.Errorf("the connection after a waiting one went to %q", e.SessionKey)
	}
	close(hold)
	if e := st.next(t); e.SessionKey != "own" {
		t.Errorf("the waiting connection went to %q", e.SessionKey)
	}
	// E7: a connection to the gateway itself is not recorded and nobody is asked.
	mu.Lock()
	asked = nil
	mu.Unlock()
	rec.SkipTargets(up.Listener.Addr().String())
	get(up.URL, "", url.UserPassword("mine", "x"))
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 0 {
		t.Errorf("asked about %q for the gateway's own address", asked)
	}
}
