package install

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/identity"
)

// Spec 053 #11: doctor runs the same identity check the claude function runs, against the
// config's API address and the token file the install recorded.
func TestDoctorIdentityPasses(t *testing.T) {
	f := installed(t)
	r := results(f)["identity"]
	if r.Level != Pass || !strings.Contains(r.Detail, "127.0.0.1:7197 proved its identity") {
		t.Fatalf("%+v", r)
	}
	st, err := readState(paths(f.env, testClient()).State)
	if err != nil || st.Token == "" {
		t.Fatalf("state %+v %v", st, err)
	}
	if len(f.identityCalls) != 1 || f.identityCalls[0] != "http://127.0.0.1:7197 "+st.Token {
		t.Fatalf("calls %q", f.identityCalls)
	}
}

// Each reason the check gives is shown as it is, as a fail with a fix.
func TestDoctorIdentityFailures(t *testing.T) {
	for _, why := range []error{
		identity.NotAnswering, identity.TokenMissing, identity.TokenReadable, identity.WrongAnswer,
		identity.NoGatewayToken, identity.Reason("identity check failed (status 404)"),
	} {
		t.Run(why.Error(), func(t *testing.T) {
			f := installed(t)
			f.identityErr = why
			r := results(f)["identity"]
			if r.Level != Fail || r.Detail != why.Error() || r.Fix == "" || r.Link != anchor("identity") {
				t.Fatalf("%+v", r)
			}
			if errors.Is(why, identity.NotAnswering) && !strings.Contains(r.Fix, "systemctl --user restart") {
				t.Fatalf("a gateway that does not answer should get the start hint: %q", r.Fix)
			}
			// 053 F6: a refused token or a wrong answer is fixed by a restart, which writes
			// a fresh private token; any other reason keeps the install fix.
			restart := "restart the gateway (systemctl --user restart llm-gateway.service); it writes a fresh private token"
			switch {
			case errors.Is(why, identity.NotAnswering):
			case freshTokenFixes(why):
				if r.Fix != restart {
					t.Fatalf("fix %q, want %q", r.Fix, restart)
				}
			case !strings.Contains(r.Fix, "gateway install"):
				t.Fatalf("fix %q", r.Fix)
			}
			f.out.Reset()
			if code := Doctor(f.env, testClient(), DoctorOptions{}); code == ExitOK {
				t.Fatal("a failed identity check exits 0")
			}
		})
	}
}

// An install from before the token (no token in the state) is a warn, and no check runs.
func TestDoctorIdentityNoTokenInState(t *testing.T) {
	f := installed(t)
	p := paths(f.env, testClient())
	data, err := os.ReadFile(p.State)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	delete(m, "token")
	data, _ = json.Marshal(m)
	if err := os.WriteFile(p.State, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f.identityErr = identity.NotAnswering // would fail if it ran
	r := results(f)["identity"]
	if r.Level != Warn || r.Fix != "run gateway install" || len(f.identityCalls) != 0 {
		t.Fatalf("%+v calls %q", r, f.identityCalls)
	}
}

// 053 F6: a refused folder is not fixed by a restart (the gateway cannot write a token
// into it either), so it keeps the install fix.
func TestDoctorIdentityRefusedFolderKeepsInstallFix(t *testing.T) {
	f := installed(t)
	f.identityErr = identity.FolderWritable
	if r := results(f)["identity"]; strings.Contains(r.Fix, "fresh private token") {
		t.Fatalf("a refused folder got the restart fix: %q", r.Fix)
	}
}
