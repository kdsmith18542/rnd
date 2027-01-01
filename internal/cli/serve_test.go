package cli

import (
	"bytes"
	"net"
	"strings"
	"testing"

	"github.com/kdsmith18542/rnd/internal/server"
)

func TestAnnounce(t *testing.T) {
	for name, tc := range map[string]struct {
		host, ip string
		noAuth   bool
		base     string
		want     []string
		not      []string
	}{
		"local":          {"127.0.0.1", "127.0.0.1", false, "http://127.0.0.1:8765", []string{"listening on http://127.0.0.1:8765\n", "open http://127.0.0.1:8765/#code="}, []string{"WARNING"}},
		"localhost name": {"localhost", "127.0.0.1", false, "http://localhost:8765", []string{"open http://localhost:8765/#code="}, []string{"WARNING"}},
		"all":            {"0.0.0.0", "0.0.0.0", false, "http://127.0.0.1:8765", []string{"every network interface", "WARNING", "replace 127.0.0.1"}, nil},
		"all, no host":   {"", "::", false, "http://127.0.0.1:8765", []string{"every network interface", "WARNING"}, nil},
		"one address":    {"192.168.1.20", "192.168.1.20", false, "http://192.168.1.20:8765", []string{"listening on http://192.168.1.20:8765\n", "WARNING"}, []string{"replace 127.0.0.1"}},
		"no auth":        {"0.0.0.0", "0.0.0.0", true, "http://127.0.0.1:8765", []string{"DISABLED", "use your provider keys"}, []string{"#code="}},
	} {
		var out bytes.Buffer
		app := &server.App{NoAuth: tc.noAuth}
		if base := announce(&out, app, tc.host, &net.TCPAddr{IP: net.ParseIP(tc.ip), Port: 8765}); base != tc.base {
			t.Errorf("%s: base = %q, want %q", name, base, tc.base)
		}
		for _, w := range tc.want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("%s: output lacks %q:\n%s", name, w, out.String())
			}
		}
		for _, n := range tc.not {
			if strings.Contains(out.String(), n) {
				t.Errorf("%s: output has %q:\n%s", name, n, out.String())
			}
		}
	}
}
