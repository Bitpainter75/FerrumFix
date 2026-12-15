package main

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// codeError ist ein Fehler mit einem festen Code für Oberfläche und Log (nie mit Adresse oder Name).
type codeError struct {
	Code string
	// Retry: ein neuer Versuch kann helfen (Netz, Server), sonst ist der Link erledigt.
	Retry bool
}

func (e *codeError) Error() string { return e.Code }

func failCode(code string) error  { return &codeError{Code: code} }
func retryCode(code string) error { return &codeError{Code: code, Retry: true} }

// errorCode liefert den Code eines Fehlers für die Oberfläche.
func errorCode(err error) string {
	var ce *codeError
	if errors.As(err, &ce) {
		return ce.Code
	}
	if errors.Is(err, syscall.ENOSPC) {
		return "disk_full"
	}
	if errors.Is(err, errBlockedAddress) {
		return "blocked_address"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	return "connect"
}

// retryable sagt, ob ein neuer Versuch helfen kann.
func retryable(err error) bool {
	var ce *codeError
	if errors.As(err, &ce) {
		return ce.Retry
	}
	return !errors.Is(err, syscall.ENOSPC) && !errors.Is(err, errBlockedAddress)
}

// resolved ist ein aufgelöster Link: die Adresse der Datei selbst.
type resolved struct {
	URL  string
	Name string
	Size int64
	Via  string
}

var errBlockedAddress = errors.New("blocked_address")

// guardDial verbindet nur zu Adressen, die keine Dienste des Rechners selbst sind: Loopback,
// link-local (auch Metadaten-Dienste von Clouds), Multicast und unspezifizierte Adressen sind
// gesperrt. Adressen im Heimnetz gehen (Downloads von einem eigenen Server).
func guardDial(timeout time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return errBlockedAddress
		}
		ip := net.ParseIP(host)
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
			ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
			return errBlockedAddress
		}
		return nil
	}}
	return d.DialContext
}

// newClient baut den Client für Downloads: Proxy aus der Umgebung (wie üblich in Containern),
// geprüfte Ziele, höchstens 10 Weiterleitungen nur über http und https.
func newClient(dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           dial,
			TLSHandshakeTimeout:   20 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       90 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return failCode("too_many_redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return failCode("bad_url")
			}
			return nil
		},
	}
}

// parseLink prüft eine Adresse: nur http und https mit Rechner, ohne Zugangsdaten.
func parseLink(s string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || len(s) > 4096 {
		return nil, failCode("bad_url")
	}
	u.Fragment = ""
	return u, nil
}

// hostOf liefert den Rechner ohne "www." in Kleinbuchstaben.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// nameFromURL nimmt den letzten Teil des Pfads als Dateinamen.
func nameFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	n := path.Base(u.Path)
	if n == "/" || n == "." {
		return ""
	}
	return n
}

// nameFromDisposition liest den Dateinamen aus Content-Disposition (auch filename*).
func nameFromDisposition(h string) string {
	if h == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(h)
	if err != nil {
		return ""
	}
	return params["filename"]
}

// safeName macht aus einem Namen vom Server oder Nutzer einen unbedenklichen Dateinamen: kein
// Pfad, keine Steuerzeichen, kein Punkt am Anfang, höchstens 200 Byte.
func safeName(s string) string {
	s = strings.ToValidUTF8(s, "")
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsControl(r), strings.ContainsRune(`<>:"|?*`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s = strings.TrimSpace(b.String())
	s = strings.TrimLeft(s, ". ")
	s = strings.TrimRight(s, ". ")
	for len(s) > 200 {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	if s == "" {
		return ""
	}
	return s
}

// resolver löst Links auf. Real-Debrid geht vor, wenn ein Token da ist und der Dienst den Rechner
// kennt; sonst wird der Link direkt geladen.
type resolver struct {
	rd *realDebrid
}

func (r *resolver) resolve(ctx context.Context, link, password string) (resolved, error) {
	if _, err := parseLink(link); err != nil {
		return resolved{}, err
	}
	if r.rd != nil {
		ok, err := r.rd.supports(ctx, hostOf(link))
		if err != nil && !errors.Is(err, errNoToken) {
			return resolved{}, err
		}
		if ok {
			return r.rd.unrestrict(ctx, link, password)
		}
	}
	return resolved{URL: link, Name: nameFromURL(link), Via: "direct"}, nil
}

func httpError(status int) error {
	switch {
	case status == http.StatusNotFound || status == http.StatusGone:
		return failCode("offline")
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return failCode(fmt.Sprintf("http_%d", status))
	case status == http.StatusTooManyRequests || status >= 500:
		return retryCode(fmt.Sprintf("http_%d", status))
	}
	return failCode(fmt.Sprintf("http_%d", status))
}
