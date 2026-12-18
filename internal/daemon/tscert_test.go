package daemon

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// tsCertPEM is a certificate for name ending at notAfter, then its key, as
// `tailscale cert --cert-file - --key-file -` prints them.
func tsCertPEM(t *testing.T, name string, notAfter time.Time) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    notAfter.Add(-90 * 24 * time.Hour),
		NotAfter:     notAfter,
		DNSNames:     []string{name},
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})...)
}

// fakeTailscale answers Tailscale's status with certDomains, and its
// certificate with out (or err), until the test ends.
func fakeTailscale(t *testing.T, certDomains []string, out []byte, err error) *[]string {
	t.Helper()
	oldStatus, oldCert := askTailscaleStatus, askTailscaleCert
	t.Cleanup(func() { askTailscaleStatus, askTailscaleCert = oldStatus, oldCert })
	var asked []string
	askTailscaleStatus = func(context.Context) (*tailscaleStatus, error) {
		return &tailscaleStatus{BackendState: "Running", Self: &tailscalePeer{DNSName: "mac.example.ts.net."}, CertDomains: certDomains, cli: "/bin/tailscale"}, nil
	}
	askTailscaleCert = func(_ context.Context, path, domain string) ([]byte, error) {
		asked = append(asked, path+" "+domain)
		return out, err
	}
	return &asked
}

// Tailscale's certificate is fetched for this computer's own name, and only
// when the tailnet gives out certificates; a wrong or expired one isn't used.
func TestFetchTailscaleCert(t *testing.T) {
	good := tsCertPEM(t, "mac.example.ts.net", time.Now().Add(60*24*time.Hour))
	asked := fakeTailscale(t, []string{"mac.example.ts.net"}, good, nil)
	domain, c, err := fetchTailscaleCert(t.Context())
	if err != nil || domain != "mac.example.ts.net" || c == nil || c.Leaf == nil {
		t.Fatalf("%q %v %v", domain, c, err)
	}
	if len(*asked) != 1 || (*asked)[0] != "/bin/tailscale mac.example.ts.net" {
		t.Fatalf("asked %q", *asked)
	}

	// HTTPS certificates off, or only for some other name: none, no error.
	for _, domains := range [][]string{nil, {"other.example.ts.net"}} {
		fakeTailscale(t, domains, good, nil)
		if domain, c, err := fetchTailscaleCert(t.Context()); domain != "" || c != nil || err != nil {
			t.Fatalf("%v: %q %v %v", domains, domain, c, err)
		}
	}

	for name, out := range map[string][]byte{
		"expired":    tsCertPEM(t, "mac.example.ts.net", time.Now().Add(-time.Hour)),
		"wrong name": tsCertPEM(t, "elsewhere.example.ts.net", time.Now().Add(time.Hour)),
		"garbage":    []byte("nope"),
	} {
		fakeTailscale(t, []string{"mac.example.ts.net"}, out, nil)
		if _, c, err := fetchTailscaleCert(t.Context()); c != nil || err == nil {
			t.Fatalf("%s: used", name)
		}
	}
}

// A caller asking for the Tailscale name gets Tailscale's certificate;
// every other (paired devices, connecting by address) gets Hammock's own.
func TestRemoteCertBySNI(t *testing.T) {
	own, _, err := loadOrCreateCert(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out := tsCertPEM(t, "mac.example.ts.net", time.Now().Add(time.Hour))
	ts, err := tls.X509KeyPair(out, out)
	if err != nil {
		t.Fatal(err)
	}
	var s tsCertStore
	s.set("mac.example.ts.net", &ts)

	served := func(serverName string) []byte {
		t.Helper()
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()
		srv := tls.Server(a, &tls.Config{GetCertificate: s.certFor(own), MinVersion: tls.VersionTLS13})
		go func() { _ = srv.Handshake() }()
		cl := tls.Client(b, &tls.Config{ServerName: serverName, InsecureSkipVerify: true}) //nolint:gosec // looking at what's served
		if err := cl.Handshake(); err != nil {
			t.Fatal(err)
		}
		return cl.ConnectionState().PeerCertificates[0].Raw
	}
	if got := served("Mac.Example.ts.net"); string(got) != string(ts.Certificate[0]) {
		t.Fatal("the Tailscale name didn't get Tailscale's certificate")
	}
	for _, name := range []string{"", "100.64.0.2", "mac.local", "other.example.ts.net"} {
		if got := served(name); string(got) != string(own.Certificate[0]) {
			t.Fatalf("%q didn't get Hammock's own certificate", name)
		}
	}
	// Expired: Hammock's own again, and no Tailscale URL given out.
	s.cert.Leaf.NotAfter = time.Now().Add(-time.Second)
	if got := served("mac.example.ts.net"); string(got) != string(own.Certificate[0]) {
		t.Fatal("an expired Tailscale certificate was served")
	}
	if s.name() != "" {
		t.Fatal("an expired certificate's name is given out")
	}
}

// While Tailscale's certificate is served, a webhook's first URL is at the
// Tailscale name.
func TestWebhookURLAtTailscaleName(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	work := t.TempDir()
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	c := dial(t, dir)
	id := eventSchedule(t, c, work, &pb.EventTrigger{Kind: &pb.EventTrigger_Webhook{Webhook: &pb.WebhookTrigger{}}})
	urls := func() []string {
		return call(t, c, &pb.ClientMessage{Msg: &pb.ClientMessage_ScheduleWebhook{ScheduleWebhook: &pb.ScheduleWebhook{ScheduleId: id}}}).GetScheduleWebhookReply().Urls
	}
	out := tsCertPEM(t, "mac.example.ts.net", time.Now().Add(time.Hour))
	ts, err := tls.X509KeyPair(out, out)
	if err != nil {
		t.Fatal(err)
	}
	d.tsCert.set("mac.example.ts.net", &ts)
	for _, u := range urls() { // (remote access is off: no URL at the name)
		if strings.Contains(u, "ts.net") {
			t.Fatalf("given out with remote access off: %q", u)
		}
	}
	d.mu.Lock()
	d.remote.on = true
	d.mu.Unlock()
	want := "https://mac.example.ts.net:" + strconv.Itoa(remotePort()) + "/hook/"
	if u := urls(); len(u) == 0 || !strings.HasPrefix(u[0], want) {
		t.Fatalf("urls %q", u)
	}
}
