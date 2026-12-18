package daemon

// Tailscale's certificate for this computer's tailnet name. With HTTPS
// certificates on for the tailnet, Tailscale gets each computer a Let's
// Encrypt certificate for its MagicDNS name (mac.tailnet.ts.net). The
// remote listener serves it to a caller that asks for that name (TLS SNI),
// so https://NAME.ts.net:7433/hook/SECRET is trusted by callers that check
// certificates, such as iOS Shortcuts' Get Contents of URL. Every other
// connection gets Hammock's own certificate (loadOrCreateCert): paired
// devices and linked computers connect by address and pin it, so pairing
// doesn't change. Tailscale keeps the certificate and renews it; it's asked
// for again daily, and when the networks listened on change.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// These are variables for tests.
var (
	tsCertEvery = 24 * time.Hour // asked again this often once it's had one
	tsCertRetry = time.Hour      // or this often while it can't

	// askTailscaleCert runs `tailscale cert` for domain with the CLI at
	// path, returning its certificate chain and key, as PEM.
	askTailscaleCert = func(ctx context.Context, path, domain string) ([]byte, error) {
		// (A first certificate is issued while it waits: that can take a while.)
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return tailscaleCLI(ctx, path, "cert", "--cert-file", "-", "--key-file", "-", domain).Output()
	}
)

// tsCertStore is Tailscale's certificate for this computer's name, as last
// fetched. It has its own lock: it's read on every TLS handshake.
type tsCertStore struct {
	mu     sync.Mutex
	domain string
	cert   *tls.Certificate
	failed string // the last failure, logged once
}

// forName is the certificate to serve a caller asking for name: Tailscale's
// when name is its domain and it hasn't expired, else nil.
func (s *tsCertStore) forName(name string) *tls.Certificate {
	name = strings.TrimSuffix(strings.ToLower(name), ".")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cert == nil || name == "" || name != s.domain || !time.Now().Before(s.cert.Leaf.NotAfter) {
		return nil
	}
	return s.cert
}

// name is the domain the certificate is for, while it's good ("" if none).
func (s *tsCertStore) name() string {
	s.mu.Lock()
	d := s.domain
	s.mu.Unlock()
	if s.forName(d) == nil {
		return ""
	}
	return d
}

func (s *tsCertStore) set(domain string, c *tls.Certificate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.domain, s.cert, s.failed = domain, c, ""
}

// certFor is the remote listener's GetCertificate: Tailscale's certificate
// for its name, Hammock's own (own) for everything else.
func (s *tsCertStore) certFor(own tls.Certificate) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if c := s.forName(h.ServerName); c != nil {
			return c, nil
		}
		return &own, nil
	}
}

// certDomain is the domain Tailscale can get this computer a certificate
// for: its own MagicDNS name, if that's one of them. "" when HTTPS
// certificates (or MagicDNS) are off for the tailnet.
func certDomain(st *tailscaleStatus) string {
	if st.Self == nil {
		return ""
	}
	self := strings.TrimSuffix(strings.ToLower(st.Self.DNSName), ".")
	if self != "" && slices.ContainsFunc(st.CertDomains, func(d string) bool { return strings.EqualFold(d, self) }) {
		return self
	}
	return ""
}

// fetchTailscaleCert asks Tailscale for this computer's certificate. A ""
// domain without an error: the tailnet doesn't give out certificates.
func fetchTailscaleCert(ctx context.Context) (string, *tls.Certificate, error) {
	st, err := askTailscaleStatus(ctx)
	if err != nil {
		return "", nil, err
	}
	domain := certDomain(st)
	if domain == "" {
		return "", nil, nil
	}
	out, err := askTailscaleCert(ctx, st.cli, domain)
	if err != nil {
		return domain, nil, fmt.Errorf("tailscale cert %s: %w", domain, err)
	}
	c, err := tls.X509KeyPair(out, out) // (one output, the chain then the key: each takes its own)
	if err != nil {
		return domain, nil, fmt.Errorf("tailscale cert %s: %w", domain, err)
	}
	if c.Leaf == nil {
		if c.Leaf, err = x509.ParseCertificate(c.Certificate[0]); err != nil {
			return domain, nil, fmt.Errorf("tailscale cert %s: %w", domain, err)
		}
	}
	if err := c.Leaf.VerifyHostname(domain); err != nil {
		return domain, nil, fmt.Errorf("tailscale cert %s: %w", domain, err)
	}
	if !time.Now().Before(c.Leaf.NotAfter) {
		return domain, nil, fmt.Errorf("tailscale cert %s: expired %s", domain, c.Leaf.NotAfter.Format(time.DateOnly))
	}
	return domain, &c, nil
}

// watchTailscaleCert keeps Tailscale's certificate while remote access is
// on, asking again every tsCertEvery (tsCertRetry while it can't), and at
// once when kicked (the networks listened on changed).
func (d *Daemon) watchTailscaleCert(stop <-chan struct{}, kick <-chan struct{}) {
	for {
		wait := tsCertRetry
		if d.refreshTailscaleCert(stop) {
			wait = tsCertEvery
		}
		t := time.NewTimer(wait)
		select {
		case <-stop:
			t.Stop()
			return
		case <-kick:
			t.Stop()
		case <-t.C:
		}
	}
}

// refreshTailscaleCert fetches Tailscale's certificate if remote access
// listens on Tailscale, reporting whether it has one now. A failure keeps
// the one it had, until that expires.
func (d *Daemon) refreshTailscaleCert(stop <-chan struct{}) bool {
	d.mu.Lock()
	onTS := slices.ContainsFunc(d.remote.snap.listening(), func(n hostNet) bool { return n.id == netTailscale })
	d.mu.Unlock()
	if !onTS {
		d.tsCert.set("", nil)
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	domain, c, err := fetchTailscaleCert(ctx)
	switch {
	case err != nil:
		s := &d.tsCert
		s.mu.Lock()
		if s.failed != err.Error() && !errors.Is(err, context.Canceled) {
			s.failed = err.Error()
			d.log.Warn("tailscale certificate", "err", err)
		}
		s.mu.Unlock()
		return d.tsCert.name() != ""
	case domain == "":
		d.tsCert.set("", nil)
		return false
	}
	if d.tsCert.name() != domain {
		d.log.Info("serving Tailscale's certificate", "name", domain, "until", c.Leaf.NotAfter.Format(time.DateOnly))
	}
	d.tsCert.set(domain, c)
	return true
}

// kickTailscaleCert asks watchTailscaleCert to look again now. Callers
// hold d.mu.
func (d *Daemon) kickTailscaleCert() {
	select {
	case d.remote.tsCertKick <- struct{}{}:
	default:
	}
}
