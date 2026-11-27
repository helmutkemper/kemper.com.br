package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// secure is what the program needs to serve the site over HTTPS: the
// certificate with its key, and, when it was told one, the only address the
// site is to be seen at.
type secure struct {
	certificate tls.Certificate

	// names are the names the certificate is good for, and until is the
	// last moment it is good at: what the log says when the program starts.
	names []string
	until time.Time

	// site is the address given with -site, as https://host or
	// https://host:port, and empty when none was given. name and port are
	// its two halves: the name in small letters, the port 443 when the
	// address has none.
	site, name, port string
}

// defaultHTTPS is the port a browser uses when an https address has none.
const defaultHTTPS = "443"

// publicSite reads the address given with -site: https, a host, and nothing
// after it. It returns the address as it is written at the start of every
// place the visitors are sent to.
func publicSite(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	switch {
	case err != nil, parsed.Scheme != "https", parsed.Hostname() == "", parsed.User != nil:
		return nil, fmt.Errorf("-site: %q is not the address of a site over HTTPS, such as https://example.com", value)
	case strings.Trim(parsed.Path, "/") != "", parsed.RawQuery != "", parsed.Fragment != "":
		return nil, fmt.Errorf("-site: %q has more than the name of the site: it is to be as https://example.com", value)
	}
	// The port every https address has when it names none is left unnamed.
	host := strings.TrimSuffix(strings.ToLower(parsed.Host), ":"+defaultHTTPS)
	return &url.URL{Scheme: "https", Host: host}, nil
}

// secured reads what -tls-cert, -tls-key and -site name. With no certificate
// it returns nil: the site is served as it always was, without HTTPS. A
// certificate that cannot serve the site, because it does not go with the
// key, is not good at this moment or is not for the name of the site, is an
// error told before any address is taken: better here than in the browser
// of who visits.
func secured(certFile, keyFile, site string, now time.Time) (*secure, error) {
	switch {
	case certFile == "" && keyFile == "" && site == "":
		return nil, nil
	case certFile == "" && keyFile == "":
		return nil, errors.New("-site is the address of a site over HTTPS: it needs the certificate, in -tls-cert and -tls-key")
	case certFile == "" || keyFile == "":
		return nil, errors.New("-tls-cert and -tls-key go together: the certificate and its key")
	}
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("the certificate of -tls-cert with the key of -tls-key: %w", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("the certificate in %s: %w", certFile, err)
	}
	const day = "2 January 2006"
	switch {
	case now.After(leaf.NotAfter):
		return nil, fmt.Errorf("the certificate in %s was good until %s, and no longer is", certFile, leaf.NotAfter.UTC().Format(day))
	case now.Before(leaf.NotBefore):
		return nil, fmt.Errorf("the certificate in %s is good only from %s on: is the clock of this machine right?", certFile, leaf.NotBefore.UTC().Format(day))
	}
	s := &secure{certificate: pair, names: leaf.DNSNames, until: leaf.NotAfter}
	for _, address := range leaf.IPAddresses {
		s.names = append(s.names, address.String())
	}
	if site == "" {
		return s, nil
	}
	public, err := publicSite(site)
	if err != nil {
		return nil, err
	}
	s.site, s.name, s.port = public.String(), public.Hostname(), public.Port()
	if s.port == "" {
		s.port = defaultHTTPS
	}
	if err := leaf.VerifyHostname(s.name); err != nil {
		return nil, fmt.Errorf("the certificate in %s is not for the site of -site: %w", certFile, err)
	}
	return s, nil
}

// config is how the server talks over HTTPS: with the certificate, and with
// nothing older than TLS 1.2.
func (s *secure) config() *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{s.certificate}, MinVersion: tls.VersionTLS12}
}

// address is where the site is seen, for the log: the address of -site, or,
// with none, the address the program listens at for HTTPS.
func (s *secure) address(listening string) string {
	if s.site != "" {
		return s.site
	}
	return "https://" + listening
}

// over returns what answers at the address without HTTPS once the site has
// a certificate: nothing of the site, only where it is. With an address in
// -site that is the place, for good. With none it is the same name the
// visitor came by, at the port the program listens at for HTTPS, and only
// for now: nothing told the program that the site lives there.
func (s *secure) over(port int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := (&url.URL{Host: r.Host}).Hostname()
		switch {
		case !strings.HasPrefix(r.URL.Path, "/"), name == "" && s.site == "":
			// Nothing to make an address of: a request that names no page, or no host.
			http.Error(w, "this site is served over HTTPS", http.StatusBadRequest)
		case s.site != "":
			http.Redirect(w, r, s.site+r.URL.RequestURI(), http.StatusPermanentRedirect)
		default:
			host := name
			switch {
			case port != 443:
				host = net.JoinHostPort(name, strconv.Itoa(port))
			case strings.Contains(name, ":"):
				host = "[" + name + "]" // an IPv6 address goes between brackets
			}
			http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusTemporaryRedirect)
		}
	})
}

// oneAddress returns the site as it is served over HTTPS. With an address
// in -site, whoever comes by another name the machine also answers at, such
// as the one with www, is sent to that address: the site has one address,
// and so do the links to it. With none, the site answers by any name.
func (s *secure) oneAddress(next http.Handler) http.Handler {
	if s.site == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked := &url.URL{Host: r.Host}
		port := asked.Port()
		if port == "" {
			port = defaultHTTPS
		}
		if strings.EqualFold(asked.Hostname(), s.name) && port == s.port {
			next.ServeHTTP(w, r)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/") {
			http.Error(w, "this is not the address of the site", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, s.site+r.URL.RequestURI(), http.StatusPermanentRedirect)
	})
}
