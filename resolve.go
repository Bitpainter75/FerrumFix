package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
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
	if isDiskError(err) {
		if diskDenied(err) {
			return "disk_denied"
		}
		return "disk_error"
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
	return !errors.Is(err, syscall.ENOSPC) && !errors.Is(err, errBlockedAddress) && !(isDiskError(err) && diskDenied(err))
}

// isDiskError: ein Fehler beim Zugriff auf Dateien, nicht aus dem Netz.
func isDiskError(err error) bool {
	var pe *fs.PathError
	var le *os.LinkError
	return errors.As(err, &pe) || errors.As(err, &le)
}

// diskDenied: fehlende Rechte oder nur lesbar eingehängt; ein neuer Versuch hilft da nicht.
func diskDenied(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS)
}

// resolved ist ein aufgelöster Link: die Adresse der Datei selbst.
type resolved struct {
	URL  string
	Name string
	Size int64
	Via  string
	// ListErr: der Link wird direkt geladen, aber ein Dienst konnte seine Liste der Hoster nicht
	// nennen und wäre vielleicht zuständig gewesen.
	ListErr error
}

// retryableListErr: die Liste eines Dienstes fehlt nur vorübergehend.
func retryableListErr(r resolved) bool { return r.ListErr != nil && retryable(r.ListErr) }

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

// resolver löst Links auf. Die eingerichteten Dienste werden in der gewählten Reihenfolge gefragt; der
// erste, der den Rechner kennt und den Link liefert, gewinnt. Scheitert einer, kommt der nächste dran,
// außer die Datei ist sicher offline. Kennt kein Dienst den Rechner, wird der Link direkt geladen.
type resolver struct {
	h *hosters
	// order liefert die gewählte Reihenfolge (aus den Einstellungen).
	order func() []string
	// report meldet jeden Versuch bei einem Dienst (Art "resolve.<dienst>"); nil: nichts.
	report func(action string, ok bool, code string, took time.Duration)
}

func (r *resolver) resolve(ctx context.Context, link, password string) (resolved, error) {
	if _, err := parseLink(link); err != nil {
		return resolved{}, err
	}
	host := hostOf(link)
	var first, noList error
	if r.h != nil {
		var saved []string
		if r.order != nil {
			saved = r.order()
		}
		for _, id := range r.h.order(saved) {
			h := r.h.byID[id]
			ok, c, err := h.supports(ctx, host)
			var le listError
			if errors.As(err, &le) {
				if noList == nil || !retryable(noList) {
					noList = le.error
				}
				continue
			}
			if err != nil {
				if first == nil {
					first = err
				}
				continue
			}
			if !ok {
				continue
			}
			began := time.Now()
			res, err := h.svc.unrestrict(ctx, c, link, password)
			if r.report != nil && ctx.Err() == nil {
				code := ""
				if err != nil {
					code = errorCode(err)
				}
				r.report("resolve."+id, err == nil, code, time.Since(began))
			}
			if err == nil {
				return res, nil
			}
			if errorCode(err) == "offline" || ctx.Err() != nil {
				return resolved{}, err
			}
			if first == nil || errorCode(first) == "core_unreachable" {
				first = err
			}
		}
	}
	if first != nil {
		return resolved{}, first
	}
	if isProtector(host) {
		if noList != nil && retryable(noList) {
			return resolved{}, noList
		}
		return resolved{}, failCode("protected_link")
	}
	return resolved{URL: link, Name: nameFromURL(link), Via: "direct", ListErr: noList}, nil
}

// protectors sind Linkschutz-Dienste: Sie verstecken die Links zu Hostern hinter einer eigenen Seite,
// meist mit Captcha. Kennt sie keiner der eingerichteten Dienste, lassen sie sich nicht auflösen.
var protectors = []string{"keeplinks.org", "keeplinks.co", "keeplinks.eu", "filecrypt.cc", "filecrypt.co", "linkcrypt.ws",
	"ncrypt.in", "relink.to", "safelinking.net", "linksafe.cc", "hide.cx", "share-links.biz", "protect-lien.com",
	"dl-protect.top", "dl-protect.link", "zt-protect.com", "multiup.org", "ouo.io", "ouo.press"}

func isProtector(host string) bool {
	for _, p := range protectors {
		if host == p || strings.HasSuffix(host, "."+p) {
			return true
		}
	}
	return false
}

// isWebPage sagt, ob eine Antwort eine Webseite ist und keine Datei: HTML, nicht als Anhang
// angeboten, und die Adresse endet nicht selbst auf .htm oder .html.
func isWebPage(res *http.Response) bool {
	if !isHTML(res) {
		return false
	}
	if d, _, _ := mime.ParseMediaType(res.Header.Get("Content-Disposition")); d == "attachment" {
		return false
	}
	p := strings.ToLower(res.Request.URL.Path)
	return !strings.HasSuffix(p, ".html") && !strings.HasSuffix(p, ".htm")
}

// isHTML sagt, ob der Server eine Webseite ausliefert, gleich wie die Adresse endet.
func isHTML(res *http.Response) bool {
	mt, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	return mt == "text/html" || mt == "application/xhtml+xml"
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
