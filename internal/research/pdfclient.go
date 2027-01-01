package research

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// PDF links come from paper records, so they can name any address. The client
// that follows them connects only to public ones.

// errNotPublic means a PDF link leads to an address that is not on the public
// internet.
var errNotPublic = errors.New("the link leads to a local or private network address, which rnd does not open")

// notPublic lists special-purpose ranges that netip has no method for.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // shared address space, also used by VPNs
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b:1::/48"), // NAT64 for private use
	netip.MustParsePrefix("2001::/32"),      // Teredo, embeds IPv4 addresses
	netip.MustParsePrefix("2002::/16"),      // 6to4, embeds IPv4 addresses
	netip.MustParsePrefix("fec0::/10"),      // former site-local range
}

var nat64 = netip.MustParsePrefix("64:ff9b::/96")

func isPublicAddr(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if nat64.Contains(ip) {
		// On IPv6-only networks public IPv4 hosts are reached this way.
		b := ip.As16()
		ip = netip.AddrFrom4([4]byte(b[12:]))
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range notPublic {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// pdfTransport checks where every request goes, redirects included.
type pdfTransport struct {
	allowed func(netip.Addr) bool
	proxy   func(*http.Request) (*url.URL, error)
	direct  *http.Transport
	proxied *http.Transport
	lookup  func(ctx context.Context, network, host string) ([]netip.Addr, error)
}

func newPDFClient(allowed func(netip.Addr) bool) *http.Client {
	t := &pdfTransport{
		allowed: allowed,
		proxy:   http.ProxyFromEnvironment,
		direct:  http.DefaultTransport.(*http.Transport).Clone(),
		proxied: http.DefaultTransport.(*http.Transport).Clone(),
		lookup:  net.DefaultResolver.LookupNetIP,
	}
	// The address is checked after the name is resolved, right before the
	// connection is made, so a name cannot change its answer in between.
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !allowed(ap.Addr()) {
			return errNotPublic
		}
		return nil
	}}
	t.direct.Proxy = nil
	t.direct.DialContext = dialer.DialContext
	t.proxied.Proxy = func(r *http.Request) (*url.URL, error) { return t.proxy(r) }
	return &http.Client{Timeout: 150 * time.Second, Transport: t}
}

func (t *pdfTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	proxy, err := t.proxy(req)
	if err != nil {
		return nil, err
	}
	if proxy == nil {
		return t.direct.RoundTrip(req)
	}
	// The proxy makes the connection, and may itself have a private address. The
	// target is checked by name, and by address where this computer can resolve it.
	if err := t.checkTarget(req.Context(), req.URL.Hostname()); err != nil {
		return nil, err
	}
	return t.proxied.RoundTrip(req)
}

func (t *pdfTransport) checkTarget(ctx context.Context, host string) error {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return errNotPublic
	}
	addrs := []netip.Addr{}
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = append(addrs, ip)
	} else {
		lctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		addrs, _ = t.lookup(lctx, "ip", host) // behind some proxies only the proxy can resolve names
	}
	for _, ip := range addrs {
		if !t.allowed(ip) {
			return errNotPublic
		}
	}
	return nil
}

// fetchProblem describes a failed request without quoting the server, whose
// words would otherwise reach the model through the error.
func fetchProblem(err error) error {
	var dns *net.DNSError
	var op *net.OpError
	var timeout net.Error
	var cert *tls.CertificateVerificationError
	switch {
	case errors.Is(err, errNotPublic):
		return errNotPublic
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.As(err, &timeout) && timeout.Timeout():
		return errors.New("the server did not answer in time")
	case errors.As(err, &cert):
		return errors.New("the server's certificate could not be verified")
	case errors.As(err, &dns):
		return errors.New("the server's name could not be resolved")
	case errors.As(err, &op):
		return fmt.Errorf("the connection failed (%s)", op.Op)
	default:
		return errors.New("the server's answer could not be read")
	}
}
