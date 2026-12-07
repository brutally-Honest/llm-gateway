package main

import (
	"testing"
)

// 053 F10: a tag-style build version (v1.2.3) is printed with no leading v, the form
// install shows: by --version, in /metrics' build info and in the startup log line.
func TestVersionShownWithoutLeadingV(t *testing.T) {
	old := version
	version = "v9.8.7-test"
	t.Cleanup(func() { version = old })

	for _, arg := range []string{"--version", "-version", "version"} {
		if code, out := runPlain(t, arg); code != exitOK || out != "gateway 9.8.7-test\n" {
			t.Errorf("%s: exit %d, %q", arg, code, out)
		}
	}

	g, url := metricsGateway(t, t.TempDir(), jsonUpstream(t))
	if got, _ := g.waitLine("gateway started")["version"].(string); got != "9.8.7-test" {
		t.Errorf("startup log version %q", got)
	}
	fams := scrape(t, url+"/metrics")
	if !hasSeries(fams, "gateway_build_info", map[string]string{"version": "9.8.7-test"}) {
		t.Errorf("no gateway_build_info{version=9.8.7-test}")
	}
}
