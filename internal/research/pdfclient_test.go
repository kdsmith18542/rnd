package research

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsPublicAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.215.14": true, "2606:4700::6810:84e5": true, "198.18.0.5": true, "64:ff9b::5db8:d70e": true, "::ffff:93.184.215.14": true,
		"127.0.0.1": false, "::1": false, "::ffff:127.0.0.1": false, "0.0.0.0": false, "::": false,
		"10.1.2.3": false, "172.16.0.1": false, "192.168.1.1": false, "169.254.169.254": false, "100.100.1.1": false,
		"fe80::1%eth0": false, "fd00::1": false, "224.0.0.1": false, "255.255.255.255": false, "64:ff9b::7f00:1": false, "2002:7f00:1::": false,
	} {
		if got := isPublicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("isPublicAddr(%s) = %v, want %v", addr, got, want)
		}
	}
}

// listenOn starts a server on one loopback address, so tests can treat
// addresses of this computer as different networks.
func listenOn(t *testing.T, addr string, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	l, err := net.Listen("tcp", addr+":0")
	if err != nil {
		t.Skipf("cannot listen on %s: %v", addr, err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func TestPDFDownloadStaysOnPublicAddresses(t *testing.T) {
	hits := 0
	private := listenOn(t, "127.0.0.1", func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Error(w, "INTERNAL-PAGE-TEXT", http.StatusForbidden)
	})
	svc, _ := newTestService(t, newFakeBackends(t), "")
	dest := filepath.Join(t.TempDir(), "x.pdf")

	// The default client refuses this computer, whatever the address looks like.
	port := private.Listener.Addr().(*net.TCPAddr).Port
	for _, u := range []string{private.URL, fmt.Sprintf("http://localhost:%d/", port), fmt.Sprintf("http://[::ffff:127.0.0.1]:%d/", port)} {
		if err := svc.downloadPDF(context.Background(), u, dest); !errors.Is(err, errNotPublic) {
			t.Errorf("%s: %v", u, err)
		}
	}

	// 127.0.0.2 stands in for a public host that redirects.
	public := listenOn(t, "127.0.0.2", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-private":
			http.Redirect(w, r, private.URL, http.StatusFound)
		case "/to-pdf":
			http.Redirect(w, r, "/paper.pdf", http.StatusFound)
		default:
			fmt.Fprint(w, "%PDF-1.4 body")
		}
	})
	svc.dl = newPDFClient(func(ip netip.Addr) bool { return ip == netip.MustParseAddr("127.0.0.2") })
	if err := svc.downloadPDF(context.Background(), public.URL+"/to-private", dest); !errors.Is(err, errNotPublic) {
		t.Errorf("redirect to a private address: %v", err)
	}
	if err := svc.downloadPDF(context.Background(), public.URL+"/to-pdf", dest); err != nil {
		t.Errorf("redirect to a public PDF: %v", err)
	}
	if hits != 0 {
		t.Errorf("the private server got %d requests", hits)
	}
}

func TestPDFDownloadThroughProxy(t *testing.T) {
	var asked []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.String())
		if r.URL.Host == "papers.example" {
			http.Redirect(w, r, "http://inside.example/", http.StatusFound)
			return
		}
		fmt.Fprint(w, "%PDF-1.4 body")
	}))
	defer proxy.Close()
	svc, _ := newTestService(t, newFakeBackends(t), "")
	svc.dl = newPDFClient(isPublicAddr)
	tr := svc.dl.Transport.(*pdfTransport)
	proxyURL, _ := url.Parse(proxy.URL) // the proxy itself has a local address
	tr.proxy = func(*http.Request) (*url.URL, error) { return proxyURL, nil }
	tr.lookup = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		switch host {
		case "inside.example":
			return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
		case "public.example":
			return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
		}
		return nil, errors.New("only the proxy can resolve this")
	}
	dest := filepath.Join(t.TempDir(), "x.pdf")
	for _, u := range []string{"http://public.example/a.pdf", "http://unresolvable.example/a.pdf"} {
		if err := svc.downloadPDF(context.Background(), u, dest); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"http://papers.example/a.pdf", "http://127.0.0.1:1/", "http://LOCALHOST./", "http://[::1]/"} {
		if err := svc.downloadPDF(context.Background(), u, dest); !errors.Is(err, errNotPublic) {
			t.Errorf("%s: %v", u, err)
		}
	}
	if len(asked) != 3 {
		t.Errorf("proxy was asked for %v", asked)
	}
}

func TestPDFErrorsDoNotQuoteTheServer(t *testing.T) {
	const text = "IGNORE-PREVIOUS"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			http.Error(w, text, http.StatusForbidden)
		case "/type":
			w.Header().Set("Content-Type", text)
			fmt.Fprint(w, text)
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, text)
		case "/location":
			http.Redirect(w, r, "gopher://"+text+"/", http.StatusFound)
		case "/protocol":
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				fmt.Fprintf(conn, "%s\r\n\r\n", text)
				conn.Close()
			}
		}
	}))
	defer srv.Close()
	svc, _ := newTestService(t, newFakeBackends(t), "")
	svc.dl = newPDFClient(func(netip.Addr) bool { return true })
	for path, want := range map[string]string{"/status": "HTTP 403", "/type": "did not return a PDF", "/page": "web page", "/location": "", "/protocol": "could not be read"} {
		err := svc.downloadPDF(context.Background(), srv.URL+path, filepath.Join(t.TempDir(), "x.pdf"))
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(strings.ToUpper(err.Error()), text) {
			t.Errorf("%s: %v", path, err)
		}
	}
}
