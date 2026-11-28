package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"portfolio/internal/api"
	"portfolio/internal/geo/setup"
	"portfolio/internal/visits"
)

// issued makes a certificate that signs itself, for the names and good
// between the two moments, and returns the files of the certificate and of
// its key with a pool that trusts it. A name that is an address goes in as
// an address.
func issued(t *testing.T, names []string, from, until time.Time) (certFile, keyFile string, trusts *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	number, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	template := &x509.Certificate{
		SerialNumber: number, Subject: pkix.Name{CommonName: names[0]},
		NotBefore: from, NotAfter: until,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true,
	}
	for _, name := range names {
		if address := net.ParseIP(name); address != nil {
			template.IPAddresses = append(template.IPAddresses, address)
		} else {
			template.DNSNames = append(template.DNSNames, name)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	trusts = x509.NewCertPool()
	trusts.AddCert(leaf)
	return certFile, keyFile, trusts
}

// aroundNow issues a certificate good from an hour ago to a day from now.
func aroundNow(t *testing.T, names ...string) (certFile, keyFile string, trusts *x509.CertPool) {
	t.Helper()
	now := time.Now()
	return issued(t, names, now.Add(-time.Hour), now.Add(24*time.Hour))
}

// visitor returns a browser of sorts for a site over HTTPS: it trusts the
// pool, goes to the machine whatever the name in the address, and does not
// follow where it is sent. It talks HTTP/2 when asked to, and no newer TLS
// than newest when that is not zero.
func visitor(trusts *x509.CertPool, machine string, h2 bool, newest uint16) *http.Client {
	settings := &tls.Config{RootCAs: trusts}
	if newest != 0 {
		settings.MinVersion, settings.MaxVersion = tls.VersionTLS10, newest
	}
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:   settings,
			ForceAttemptHTTP2: h2,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, machine)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       10 * time.Second,
	}
}

// answer is what a server said to one request.
type answer struct {
	status   int
	proto    string
	location string
	header   http.Header
	body     string
}

// visit asks an address with headers in pairs.
func visit(t *testing.T, client *http.Client, address string, headers ...string) answer {
	t.Helper()
	request, err := http.NewRequest("GET", address, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("GET %s: %v", address, err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return answer{response.StatusCode, response.Proto, response.Header.Get("Location"), response.Header, string(body)}
}

// TestPublicSite reads addresses for -site: the ones that are the name of a
// site over HTTPS, written one way, and the ones that are something else.
func TestPublicSite(t *testing.T) {
	for value, want := range map[string]string{
		"https://kemper.test":      "https://kemper.test",
		"https://kemper.test/":     "https://kemper.test",
		"https://Kemper.Test":      "https://kemper.test",
		"https://kemper.test:443":  "https://kemper.test",
		"https://kemper.test:8443": "https://kemper.test:8443",
		"https://localhost:8443/":  "https://localhost:8443",
		"https://[::1]:8443":       "https://[::1]:8443",
		"https://192.0.2.7":        "https://192.0.2.7",
	} {
		got, err := publicSite(value)
		if err != nil || got.String() != want {
			t.Errorf("publicSite(%q) = %v, %v; want %s", value, got, err, want)
		}
	}
	for _, value := range []string{
		"", "kemper.test", "http://kemper.test", "ftp://kemper.test", "https://", "https:kemper.test", "https:///pagina",
		"https://kemper.test/pagina", "https://kemper.test/?de=x", "https://kemper.test?de=x", "https://kemper.test/#topo",
		"https://someone@kemper.test", "https://kemper.test:port", "https://kemper .test",
	} {
		if got, err := publicSite(value); err == nil || !strings.Contains(err.Error(), "-site") {
			t.Errorf("publicSite(%q) = %v, %v; want an error that names -site", value, got, err)
		}
	}
}

// TestSecured reads what the command line says about HTTPS: nothing, which
// is no HTTPS; a certificate that can serve the site, with what the log says
// of it; and all that cannot, each told for what it is.
func TestSecured(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	from, until := now.Add(-time.Hour), now.Add(24*time.Hour)
	cert, key, _ := issued(t, []string{"kemper.test", "www.kemper.test", "192.0.2.7"}, from, until)
	otherCert, otherKey, _ := issued(t, []string{"other.test"}, from, until)

	if got, err := secured("", "", "", now); got != nil || err != nil {
		t.Errorf("nothing about HTTPS: %v, %v", got, err)
	}

	got, err := secured(cert, key, "", now)
	if err != nil {
		t.Fatalf("a certificate and its key: %v", err)
	}
	if strings.Join(got.names, " ") != "kemper.test www.kemper.test 192.0.2.7" || !got.until.Equal(until) || got.site != "" || len(got.certificate.Certificate) != 1 {
		t.Errorf("a certificate and its key: names %v, until %v, site %q", got.names, got.until, got.site)
	}
	if at := got.address("localhost:8443"); at != "https://localhost:8443" {
		t.Errorf("with no -site, the site is said to be at %s", at)
	}
	if settings := got.config(); len(settings.Certificates) != 1 || settings.MinVersion != tls.VersionTLS12 {
		t.Errorf("the settings of TLS: %d certificates, nothing older than %x", len(settings.Certificates), settings.MinVersion)
	}

	for site, want := range map[string][3]string{
		"https://kemper.test":           {"https://kemper.test", "kemper.test", "443"},
		"https://WWW.Kemper.test:443/":  {"https://www.kemper.test", "www.kemper.test", "443"},
		"https://www.kemper.test:8443/": {"https://www.kemper.test:8443", "www.kemper.test", "8443"},
		"https://192.0.2.7":             {"https://192.0.2.7", "192.0.2.7", "443"},
	} {
		got, err := secured(cert, key, site, now)
		if err != nil {
			t.Errorf("-site %s: %v", site, err)
			continue
		}
		if [3]string{got.site, got.name, got.port} != want {
			t.Errorf("-site %s: site %q, name %q, port %q; want %v", site, got.site, got.name, got.port, want)
		}
		if at := got.address("localhost:8443"); at != want[0] {
			t.Errorf("-site %s: the site is said to be at %s", site, at)
		}
	}

	// The last moment the certificate is good at is still good; the next is not.
	if _, err := secured(cert, key, "", until); err != nil {
		t.Errorf("at the last moment of the certificate: %v", err)
	}
	if _, err := secured(cert, key, "", from); err != nil {
		t.Errorf("at the first moment of the certificate: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "none.pem")
	for name, c := range map[string]struct {
		cert, key, site string
		now             time.Time
		says            string
		is              error
	}{
		"-site alone":                    {"", "", "https://kemper.test", now, "-site is the address of a site over HTTPS", nil},
		"a certificate without its key":  {cert, "", "", now, "-tls-cert and -tls-key go together", nil},
		"a key without its certificate":  {"", key, "", now, "-tls-cert and -tls-key go together", nil},
		"a key and a site, no cert":      {"", key, "https://kemper.test", now, "-tls-cert and -tls-key go together", nil},
		"a certificate that is no file":  {missing, key, "", now, "the certificate of -tls-cert with the key of -tls-key", os.ErrNotExist},
		"a key that is no file":          {cert, missing, "", now, "the certificate of -tls-cert with the key of -tls-key", os.ErrNotExist},
		"the key of another certificate": {cert, otherKey, "", now, "the certificate of -tls-cert with the key of -tls-key", nil},
		"the two files changed over":     {key, cert, "", now, "the certificate of -tls-cert with the key of -tls-key", nil},
		"a certificate that ended":       {cert, key, "", until.Add(time.Second), "was good until " + until.UTC().Format("2 January 2006") + ", and no longer is", nil},
		"a certificate yet to start":     {cert, key, "", from.Add(-time.Second), "is good only from " + from.UTC().Format("2 January 2006") + " on", nil},
		"a site it is not for":           {cert, key, "https://loja.kemper.test", now, "is not for the site of -site", nil},
		"another certificate's site":     {otherCert, otherKey, "https://kemper.test", now, "is not for the site of -site", nil},
		"a site without HTTPS":           {cert, key, "http://kemper.test", now, "-site:", nil},
		"a page in the place of a site":  {cert, key, "https://kemper.test/jogo/", now, "-site:", nil},
	} {
		got, err := secured(c.cert, c.key, c.site, c.now)
		if got != nil || err == nil || !strings.Contains(err.Error(), c.says) || (c.is != nil && !errors.Is(err, c.is)) {
			t.Errorf("%s: %v, %v; want an error that says %q", name, got, err, c.says)
		}
	}
}

// sent hands one request to a handler, as it reaches a server by the name
// in host, over HTTPS or not, and returns the status and where it is sent
// to. The target * is the request that names no page.
func sent(handler http.Handler, method, host, target string, overTLS bool) (int, string) {
	request := httptest.NewRequest(method, "http://placeholder"+target, nil)
	request.Host = host
	if target == "*" {
		request = httptest.NewRequest(method, "http://placeholder/", nil)
		request.Host, request.URL.Path, request.RequestURI = host, "*", "*"
	}
	if overTLS {
		request.TLS = &tls.ConnectionState{}
	}
	got := httptest.NewRecorder()
	handler.ServeHTTP(got, request)
	return got.Code, got.Header().Get("Location")
}

// TestOver sees what the address without HTTPS answers once there is a
// certificate: the way to the same page over HTTPS, and nothing else.
func TestOver(t *testing.T) {
	now := time.Now()
	cert, key, _ := aroundNow(t, "kemper.test", "www.kemper.test")

	// With no address of the site: the same name, the port of HTTPS, for now.
	unnamed, err := secured(cert, key, "", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		port                 int
		method, host, target string
		status               int
		location             string
	}{
		{8443, "GET", "localhost:8080", "/", 307, "https://localhost:8443/"},
		{8443, "GET", "localhost", "/jogo/?de=vaga-x", 307, "https://localhost:8443/jogo/?de=vaga-x"},
		{443, "GET", "kemper.test", "/v1/dataset", 307, "https://kemper.test/v1/dataset"},
		{443, "GET", "kemper.test:80", "/a%20b/c?d=e%26f&g=h", 307, "https://kemper.test/a%20b/c?d=e%26f&g=h"},
		{443, "HEAD", "WWW.kemper.test", "/", 307, "https://WWW.kemper.test/"},
		{8443, "POST", "192.0.2.7:8080", "/v1/dataset", 307, "https://192.0.2.7:8443/v1/dataset"},
		{8443, "GET", "[2001:db8::1]:8080", "/x", 307, "https://[2001:db8::1]:8443/x"},
		{443, "GET", "[2001:db8::1]", "/x", 307, "https://[2001:db8::1]/x"},
		{4430, "GET", "kemper.test", "//other.test/x", 307, "https://kemper.test:4430//other.test/x"},
		{8443, "GET", "", "/", 400, ""},
		{8443, "OPTIONS", "kemper.test", "*", 400, ""},
	} {
		if status, location := sent(unnamed.over(c.port), c.method, c.host, c.target, false); status != c.status || location != c.location {
			t.Errorf("port %d, %s %s at %q: status %d to %q; want %d to %q", c.port, c.method, c.target, c.host, status, location, c.status, c.location)
		}
	}

	// With the address of the site: there, for good, by whatever name.
	named, err := secured(cert, key, "https://kemper.test", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		method, host, target string
		status               int
		location             string
	}{
		{"GET", "kemper.test", "/", 308, "https://kemper.test/"},
		{"GET", "www.kemper.test", "/jogo/?de=vaga-x", 308, "https://kemper.test/jogo/?de=vaga-x"},
		{"POST", "192.0.2.7:8080", "/v1/dataset", 308, "https://kemper.test/v1/dataset"},
		{"GET", "", "/painel/rota/", 308, "https://kemper.test/painel/rota/"},
		{"GET", "kemper.test", "//other.test/x", 308, "https://kemper.test//other.test/x"},
		{"OPTIONS", "kemper.test", "*", 400, ""},
	} {
		// The port of HTTPS is not looked at: the address of the site has its own.
		if status, location := sent(named.over(8443), c.method, c.host, c.target, false); status != c.status || location != c.location {
			t.Errorf("with -site, %s %s at %q: status %d to %q; want %d to %q", c.method, c.target, c.host, status, location, c.status, c.location)
		}
	}
}

// TestOneAddress sees the site over HTTPS answer by the name of -site only,
// and send whoever comes by another to the same page under that name.
func TestOneAddress(t *testing.T) {
	now := time.Now()
	cert, key, _ := aroundNow(t, "kemper.test", "www.kemper.test", "localhost")
	var reached atomic.Int32
	site := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusTeapot)
	})
	for _, c := range []struct {
		address, host, target string
		status                int
		location              string
	}{
		{"https://kemper.test", "kemper.test", "/", 418, ""},
		{"https://kemper.test", "KEMPER.Test", "/jogo/", 418, ""},
		{"https://kemper.test", "kemper.test:443", "/", 418, ""},
		{"https://kemper.test", "www.kemper.test", "/jogo/?de=vaga-x", 308, "https://kemper.test/jogo/?de=vaga-x"},
		{"https://kemper.test", "kemper.test:8443", "/", 308, "https://kemper.test/"},
		{"https://kemper.test", "192.0.2.7", "/v1/dataset?x=1", 308, "https://kemper.test/v1/dataset?x=1"},
		{"https://kemper.test", "kemper.test.", "/", 308, "https://kemper.test/"},
		{"https://kemper.test", "", "/", 308, "https://kemper.test/"},
		{"https://kemper.test", "other.test", "*", 400, ""},
		{"https://www.kemper.test", "kemper.test", "/a", 308, "https://www.kemper.test/a"},
		{"https://www.kemper.test", "www.kemper.test", "/a", 418, ""},
		{"https://localhost:8443", "localhost:8443", "/", 418, ""},
		{"https://localhost:8443", "localhost", "/", 308, "https://localhost:8443/"},
		{"https://localhost:8443", "localhost:443", "/b?c", 308, "https://localhost:8443/b?c"},
		{"", "kemper.test", "/", 418, ""},
		{"", "anything.test:9", "/", 418, ""},
		{"", "", "/", 418, ""},
	} {
		https, err := secured(cert, key, c.address, now)
		if err != nil {
			t.Fatal(err)
		}
		before := reached.Load()
		status, location := sent(https.oneAddress(site), "GET", c.host, c.target, true)
		if status != c.status || location != c.location || (reached.Load() != before) != (c.status == 418) {
			t.Errorf("-site %q, asked as %q for %s: status %d to %q; want %d to %q", c.address, c.host, c.target, status, location, c.status, c.location)
		}
	}
}

// TestServerOverHTTPS starts the program with a certificate and the address
// of the site, and visits it: the site over HTTPS, in HTTP/2 and in the
// older one, with its limit of use and its count of visits as they were;
// the way there from the address without HTTPS and from the other name of
// the machine; and what the log says.
func TestServerOverHTTPS(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := setup.Run(context.Background(), setup.Options{Dir: dataDir, Extract: extract(t), NoMap: true, Out: io.Discard}); err != nil {
		t.Fatal(err)
	}
	never := installer{pause: time.Hour, longest: time.Hour, run: func(context.Context, setup.Options) error {
		t.Error("a setup was started on a folder that is complete")
		return errors.New("no")
	}}
	said := &bytes.Buffer{}
	log.SetOutput(io.MultiWriter(said, os.Stderr))
	defer log.SetOutput(os.Stderr)
	now := time.Now().Truncate(time.Second)
	cert, key, trusts := issued(t, []string{"kemper.test", "www.kemper.test", "127.0.0.1"}, now.Add(-time.Hour), now.Add(48*time.Hour))

	plain, machine, done := startedBoth(t, options{dataDir: dataDir, tlsCert: cert, tlsKey: key, site: "https://kemper.test",
		budget: api.Budget{AtOnce: 3, PerMinute: 1}, countVisits: true, visitsKey: theKey}, never)
	if machine == "" {
		t.Fatal("no address was taken for HTTPS")
	}
	browser := visitor(trusts, machine, true, 0)

	// The site, in HTTP/2, as a browser asks for it.
	home := visit(t, browser, "https://kemper.test/?de=vaga-x", "User-Agent", safari)
	if home.status != http.StatusOK || home.proto != "HTTP/2.0" || !strings.Contains(home.body, "<title>Helmut Kemper, desenvolvedor de software</title>") {
		t.Errorf("the home page over HTTPS: status %d in %s", home.status, home.proto)
	}
	if home.header.Get("Strict-Transport-Security") != "" {
		t.Error("the site tells browsers never to come without HTTPS again: that was left for later")
	}
	if page := visit(t, browser, "https://kemper.test/jogo/", "User-Agent", safari); page.status != http.StatusOK || page.proto != "HTTP/2.0" {
		t.Errorf("the game over HTTPS: status %d in %s", page.status, page.proto)
	}
	// In the older HTTP too, for who has no other.
	if old := visit(t, visitor(trusts, machine, false, 0), "https://kemper.test/v1/metrics/limits"); old.status != http.StatusOK || old.proto != "HTTP/1.1" {
		t.Errorf("over HTTPS without HTTP/2: status %d in %s", old.status, old.proto)
	}
	// Nothing older than TLS 1.2.
	if response, err := visitor(trusts, machine, false, tls.VersionTLS11).Get("https://kemper.test/"); err == nil {
		response.Body.Close()
		t.Error("a visitor with TLS 1.1 was answered")
	}
	if response, err := visitor(trusts, machine, false, tls.VersionTLS12).Get("https://kemper.test/v1/metrics/limits"); err != nil {
		t.Errorf("a visitor with TLS 1.2: %v", err)
	} else {
		response.Body.Close()
	}
	// A visitor who does not know the certificate does not get in.
	if response, err := visitor(x509.NewCertPool(), machine, true, 0).Get("https://kemper.test/"); err == nil {
		response.Body.Close()
		t.Error("a visitor who trusts no one took the certificate")
	}

	// The other name of the machine, and the address without HTTPS: both
	// lead to the one address, for good, and neither is the site.
	if other := visit(t, browser, "https://www.kemper.test/painel/rota/?de=vaga-y", "User-Agent", safari); other.status != http.StatusPermanentRedirect || other.location != "https://kemper.test/painel/rota/?de=vaga-y" {
		t.Errorf("by the name with www: status %d to %q", other.status, other.location)
	}
	without := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, target := range []string{"/", "/jogo/?de=vaga-z", "/v1/dataset", visitsAddress} {
		if got := visit(t, without, plain+target, "User-Agent", safari); got.status != http.StatusPermanentRedirect || got.location != "https://kemper.test"+target || strings.Contains(got.body, "Helmut") {
			t.Errorf("%s without HTTPS: status %d to %q", target, got.status, got.location)
		}
	}

	// The limit of use is by visitor, as it was: the address of who asks is
	// the one of the connection. Three questions, and the fourth waits.
	for i := 0; i < 3; i++ {
		if got := visit(t, browser, "https://kemper.test/v1/dataset"); got.status != http.StatusOK || got.proto != "HTTP/2.0" {
			t.Fatalf("question %d of 3 over HTTPS: status %d, %s", i+1, got.status, got.body)
		}
	}
	if got := visit(t, browser, "https://kemper.test/v1/dataset"); got.status != http.StatusTooManyRequests || got.header.Get("Retry-After") != "60" {
		t.Errorf("the fourth question over HTTPS: status %d, Retry-After %q", got.status, got.header.Get("Retry-After"))
	}

	// The visits: the two pages seen over HTTPS, by one visitor, under the
	// mark of the first; nothing for who was only sent over.
	want := "day,from,pages,visitors\n" + today() + ",vaga-x,2,1\n"
	if counts := visit(t, browser, "https://kemper.test"+visitsAddress, "Authorization", "Bearer "+theKey); counts.status != http.StatusOK || counts.body != want {
		t.Errorf("the visits over HTTPS: status %d\n%s\nwant:\n%s", counts.status, counts.body, want)
	}
	if _, err := os.Stat(filepath.Join(dataDir, visits.File)); err == nil {
		t.Error("the file of the visits was written at once, not a moment later")
	}

	for _, line := range []string{
		"HTTPS with the certificate of kemper.test, www.kemper.test, 127.0.0.1, good until " + now.Add(48*time.Hour).UTC().Format("2 January 2006") + "; who comes to 127.0.0.1:0 is sent over to it",
		`map of "town.osm.pbf" at https://kemper.test`,
	} {
		if !strings.Contains(said.String(), line) {
			t.Errorf("the log does not say %q:\n%s", line, said)
		}
	}
	if strings.Contains(said.String(), "at http://") {
		t.Errorf("the log gives an address without HTTPS:\n%s", said)
	}
	select {
	case err := <-done:
		t.Fatalf("the server stopped: %v", err)
	default:
	}
}

// TestServerOverHTTPSUnnamed starts the program with a certificate and no
// address of the site: the site answers by any name, and the address
// without HTTPS sends to the same name at the port of HTTPS, for now.
func TestServerOverHTTPSUnnamed(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := setup.Run(context.Background(), setup.Options{Dir: dataDir, Extract: extract(t), NoMap: true, Out: io.Discard}); err != nil {
		t.Fatal(err)
	}
	never := installer{pause: time.Hour, longest: time.Hour, run: func(context.Context, setup.Options) error {
		t.Error("a setup was started on a folder that is complete")
		return errors.New("no")
	}}
	said := &bytes.Buffer{}
	log.SetOutput(io.MultiWriter(said, os.Stderr))
	defer log.SetOutput(os.Stderr)
	cert, key, trusts := aroundNow(t, "localhost", "127.0.0.1", "kemper.test")

	plain, machine, _ := startedBoth(t, options{dataDir: dataDir, tlsCert: cert, tlsKey: key}, never)
	_, port, err := net.SplitHostPort(machine)
	if err != nil {
		t.Fatal(err)
	}
	browser := visitor(trusts, machine, true, 0)
	for _, name := range []string{"127.0.0.1:" + port, "localhost:" + port, "kemper.test"} {
		if got := visit(t, browser, "https://"+name+"/v1/dataset"); got.status != http.StatusOK || got.proto != "HTTP/2.0" || !strings.Contains(got.body, `"source":"town.osm.pbf"`) {
			t.Errorf("asked as %s: status %d in %s", name, got.status, got.proto)
		}
	}
	without := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if got := visit(t, without, plain+"/painel/rota/?de=vaga-x"); got.status != http.StatusTemporaryRedirect || got.location != "https://127.0.0.1:"+port+"/painel/rota/?de=vaga-x" {
		t.Errorf("without HTTPS: status %d to %q", got.status, got.location)
	}
	// Followed, the way leads to the page.
	follows := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: trusts}, ForceAttemptHTTP2: true}, Timeout: 10 * time.Second}
	if got := visit(t, follows, plain+"/painel/rota/"); got.status != http.StatusOK || got.proto != "HTTP/2.0" || !strings.Contains(got.body, "<script") {
		t.Errorf("without HTTPS, followed: status %d in %s", got.status, got.proto)
	}
	if line := `map of "town.osm.pbf" at https://127.0.0.1:0`; !strings.Contains(said.String(), line) {
		t.Errorf("the log does not say %q:\n%s", line, said)
	}
}

// TestServerOverHTTPSStops stops a server that has a certificate: neither of
// its two addresses answers after it.
func TestServerOverHTTPSStops(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := setup.Run(context.Background(), setup.Options{Dir: dataDir, Extract: extract(t), NoMap: true, Out: io.Discard}); err != nil {
		t.Fatal(err)
	}
	never := installer{pause: time.Hour, longest: time.Hour, run: func(context.Context, setup.Options) error { return errors.New("no") }}
	cert, key, _ := aroundNow(t, "127.0.0.1")
	// Two addresses the test chooses, to see each one taken for what it is
	// for: both are held at once, so that they are two, and then let go.
	// Other tests run beside this one and take addresses too: when one of
	// them takes a chosen address before the server does, others are chosen.
	var chosen [2]string
	var at [2]net.Addr
	var ended chan error
	var stop context.CancelFunc
	for attempt := 1; ; attempt++ {
		var held [2]net.Listener
		for i := range held {
			var err error
			if held[i], err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			chosen[i] = held[i].Addr().String()
		}
		for _, listener := range held {
			listener.Close()
		}
		ctx, cancel := context.WithCancel(context.Background())
		listening := make(chan [2]net.Addr, 1)
		ended = make(chan error, 1)
		go func() {
			ended <- run(ctx, options{dataDir: dataDir, addr: chosen[0], httpsAddr: chosen[1], tlsCert: cert, tlsKey: key}, never,
				func(plain, secure net.Addr) { listening <- [2]net.Addr{plain, secure} })
		}()
		select {
		case at = <-listening:
			stop = cancel
		case err := <-ended:
			cancel()
			if attempt < 5 && strings.Contains(err.Error(), "address already in use") {
				continue
			}
			t.Fatalf("the server did not start: %v", err)
		}
		break
	}
	defer stop()
	if at[0].String() != chosen[0] || at[1] == nil || at[1].String() != chosen[1] {
		t.Fatalf("asked for %s without HTTPS and %s with, the server took %v and %v", chosen[0], chosen[1], at[0], at[1])
	}
	// A connection to each address, left open and silent. A server that
	// stops closes the ones it has; whether the address answers afterwards
	// would say nothing, since another test may have taken it by then.
	var open [2]net.Conn
	for i, address := range at {
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			connection, err := net.DialTimeout("tcp", address.String(), time.Second)
			if err == nil {
				open[i] = connection
				defer connection.Close()
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s does not answer: %v", address, err)
			}
		}
	}
	// The servers have to have taken the connections before they are stopped.
	time.Sleep(100 * time.Millisecond)
	stop()
	select {
	case err := <-ended:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("the server ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not stop")
	}
	for i, connection := range open {
		// Well before the five seconds after which a server tires of a
		// visitor who says nothing.
		connection.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := connection.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("address %d of 2, %s: the connection is still open after the server stopped (%v)", i+1, at[i], err)
		}
	}
}

// TestServerSetsUpOverHTTPS starts the program with a certificate on a
// folder to be filled: the page of the setup is shown over HTTPS, the
// address without it only sends there, and the site comes at the end.
func TestServerSetsUpOverHTTPS(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	goOn := make(chan struct{})
	held := installer{pause: time.Hour, longest: time.Hour, run: func(ctx context.Context, o setup.Options) error {
		<-goOn // the test looks at the server before anything is built
		return setup.Run(ctx, o)
	}}
	said := &bytes.Buffer{}
	log.SetOutput(io.MultiWriter(said, os.Stderr))
	defer log.SetOutput(os.Stderr)
	cert, key, trusts := aroundNow(t, "kemper.test")
	plain, machine, done := startedBoth(t, options{dataDir: dataDir, extract: extract(t), noMap: true, tlsCert: cert, tlsKey: key, site: "https://kemper.test"}, held)
	browser := visitor(trusts, machine, true, 0)
	without := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	if got := visit(t, browser, "https://kemper.test/"); got.status != http.StatusServiceUnavailable || !strings.Contains(got.body, "installing-popup") {
		t.Errorf("the home page while setting up, over HTTPS: status %d", got.status)
	}
	if got := visit(t, browser, "https://kemper.test/instalacao/"); got.status != http.StatusOK || got.proto != "HTTP/2.0" || !strings.Contains(got.body, setupTitle) {
		t.Errorf("the page of the setup over HTTPS: status %d in %s", got.status, got.proto)
	}
	if got := visit(t, browser, "https://kemper.test/v1/setup/steps"); got.status != http.StatusOK {
		t.Errorf("the steps over HTTPS: status %d", got.status)
	}
	if got := visit(t, without, plain+"/instalacao/"); got.status != http.StatusPermanentRedirect || got.location != "https://kemper.test/instalacao/" {
		t.Errorf("the page of the setup without HTTPS: status %d to %q", got.status, got.location)
	}
	if line := "fetching and building what is missing; https://kemper.test shows the steps meanwhile"; !strings.Contains(said.String(), line) {
		t.Errorf("the log does not say %q:\n%s", line, said)
	}

	close(goOn)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got := visit(t, browser, "https://kemper.test/v1/dataset")
		if got.status == http.StatusOK {
			if !strings.Contains(got.body, `"source":"town.osm.pbf"`) {
				t.Errorf("the site holds %s", got.body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the site did not come: status %d", got.status)
		}
	}
	if got := visit(t, without, plain+"/"); got.status != http.StatusPermanentRedirect || got.location != "https://kemper.test/" {
		t.Errorf("the home page without HTTPS, after the setup: status %d to %q", got.status, got.location)
	}
	select {
	case err := <-done:
		t.Fatalf("the server stopped: %v", err)
	default:
	}
}

// TestServerRefusesBadHTTPS has the program started with what cannot give a
// site over HTTPS: it stops before taking an address or touching the data
// folder, and when the address for HTTPS is the one that cannot be had, it
// gives back the other.
func TestServerRefusesBadHTTPS(t *testing.T) {
	never := installer{pause: time.Hour, longest: time.Hour, run: func(context.Context, setup.Options) error {
		t.Error("a setup was started by a server that cannot run")
		return errors.New("no")
	}}
	empty := filepath.Join(t.TempDir(), "data")
	now := time.Now()
	cert, key, _ := aroundNow(t, "kemper.test")
	oldCert, oldKey, _ := issued(t, []string{"kemper.test"}, now.Add(-48*time.Hour), now.Add(-time.Hour))
	none := func(net.Addr, net.Addr) { t.Error("an address was taken") }

	for name, o := range map[string]options{
		"a certificate without its key": {tlsCert: cert},
		"-site without a certificate":   {site: "https://kemper.test"},
		"a certificate that ended":      {tlsCert: oldCert, tlsKey: oldKey},
		"a site it is not for":          {tlsCert: cert, tlsKey: key, site: "https://www.kemper.test"},
		"tiles without HTTPS":           {tlsCert: cert, tlsKey: key, tilesOnline: "http://tiles.test/{z}/{x}/{y}.mvt"},
	} {
		o.dataDir, o.addr, o.httpsAddr = empty, "127.0.0.1:0", "127.0.0.1:0"
		// A server that runs after all is stopped, and not waited for.
		ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		if err := run(ctx, o, never, none); err == nil {
			t.Errorf("%s: the server ran", name)
		}
		stop()
	}

	// The address for HTTPS is somebody's: the other one, already taken, is
	// let go. Other tests run beside this one, and one of them may take that
	// address the moment it is free: a server that keeps it, keeps it every
	// time, so this is looked at up to three times, with other addresses.
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	for attempt := 1; ; attempt++ {
		free, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		mine := free.Addr().String()
		free.Close()
		ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		err = run(ctx, options{dataDir: empty, addr: mine, httpsAddr: taken.Addr().String(), tlsCert: cert, tlsKey: key}, never, none)
		stop()
		if err == nil {
			t.Error("an address for HTTPS that is taken: the server ran")
		}
		again, err := net.Listen("tcp", mine)
		if err == nil {
			again.Close()
			break
		}
		if attempt == 3 {
			t.Errorf("the address without HTTPS was kept by a server that did not run: %v", err)
			break
		}
	}
	if _, err := os.Stat(empty); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the data folder was made: %v", err)
	}
}

// TestTilesOnlineOverHTTPS lets a site over HTTPS complete its map from an
// address over HTTPS, and a site without it from either kind.
func TestTilesOnlineOverHTTPS(t *testing.T) {
	never := installer{pause: time.Hour, longest: time.Hour, run: func(context.Context, setup.Options) error { return errors.New("no") }}
	empty := filepath.Join(t.TempDir(), "data")
	cert, key, _ := aroundNow(t, "kemper.test")
	for name, o := range map[string]options{
		"over HTTPS, tiles over HTTPS":  {tlsCert: cert, tlsKey: key, tilesOnline: "https://tiles.test/{z}/{x}/{y}.mvt"},
		"without HTTPS, tiles without":  {tilesOnline: "http://tiles.test/{z}/{x}/{y}.mvt"},
		"without HTTPS, tiles over it":  {tilesOnline: "https://tiles.test/{z}/{x}/{y}.mvt"},
		"over HTTPS, no tiles to fetch": {tlsCert: cert, tlsKey: key},
	} {
		o.dataDir, o.addr, o.httpsAddr = empty, "127.0.0.1:0", "127.0.0.1:0"
		took := false
		ctx, stop := context.WithCancel(context.Background())
		// The address is taken only by a server that found nothing to refuse:
		// it is stopped there, before it sets anything up.
		err := run(ctx, o, never, func(net.Addr, net.Addr) { took = true; stop() })
		stop()
		if !took {
			t.Errorf("%s: the server refused to run: %v", name, err)
		}
	}
}
