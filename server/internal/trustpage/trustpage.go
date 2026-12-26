// Package trustpage serves the setup page on which a phone or computer gets
// the home CA's certificate and learns how to trust it (ADR 0149 point 5):
//
//	/trust            the instructions, in English or German
//	/trust/motif.crt  the public certificate, DER
//
// Both are open and also served over plain HTTP, before any certificate
// warning. They hold no user data, no sign-in and no script, and nothing in
// them comes from the request except the choice of language and of the device
// whose instructions are open.
package trustpage

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"html/template"
	"net/http"
	"strconv"
	"strings"
)

// Paths of the page and of the certificate.
const (
	Path            = "/trust"
	CertificatePath = "/trust/motif.crt"
)

//go:embed page.css
var css string

//go:embed page.html
var pageHTML string

var page = template.Must(template.New("trust").Parse(pageHTML))

// policy allows the page's own style element, by its hash, and nothing else.
var policy = func() string {
	sum := sha256.Sum256([]byte(css))
	return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}()

// view is what the template shows.
type view struct {
	*text
	CSS             template.CSS
	Name            string // of the certificate, as devices list it
	Origin          string
	CertificatePath string
	Open            string // the device whose instructions are open
}

// Wrap answers GET and HEAD for the two paths and gives everything else to
// next. ca is the home CA; without one (nil) there is nothing to install, so
// the page does not exist and next gets every request. origin is the address
// that the page links to.
func Wrap(ca *x509.Certificate, origin string, next http.Handler) http.Handler {
	if ca == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		switch r.URL.Path {
		case Path:
			t := texts[language(r)]
			var body bytes.Buffer
			if err := page.Execute(&body, view{
				text: t, CSS: template.CSS(css), // #nosec G203 -- the embedded style sheet.
				Name: ca.Subject.CommonName, Origin: origin, CertificatePath: CertificatePath,
				Open: device(r.UserAgent()),
			}); err != nil {
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Language", t.Lang)
			write(w, "text/html; charset=utf-8", body.Bytes())
		case CertificatePath:
			// With this type and disposition iOS Safari offers the file as a
			// profile; checked with iOS 27.
			w.Header().Set("Content-Disposition", `attachment; filename="motif.crt"`)
			write(w, "application/x-x509-ca-cert", ca.Raw)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// write sends body with the headers of both answers; net/http leaves the body
// out of an answer to HEAD. There is no HSTS: devices that have not
// trusted the certificate yet must be able to pass the warning (ADR 0005).
func write(w http.ResponseWriter, contentType string, body []byte) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// language is the one asked for with ?lang=, else the browser's preference:
// German when it ranks before English, otherwise English (NFR-APP-001).
func language(r *http.Request) string {
	if lang := r.URL.Query().Get("lang"); texts[lang] != nil {
		return lang
	}
	best, bestQ := "en", 0.0
	for entry := range strings.SplitSeq(r.Header.Get("Accept-Language"), ",") {
		tag, params, _ := strings.Cut(entry, ";")
		primary, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			var err error
			if q, err = strconv.ParseFloat(v, 64); err != nil {
				continue
			}
		}
		if texts[primary] != nil && q > bestQ {
			best, bestQ = primary, q
		}
	}
	return best
}

// device guesses the visitor's device from the User-Agent; "" opens no
// instructions. An iPad in its default setting says it is a Mac.
func device(userAgent string) string {
	for _, d := range []struct{ mark, id string }{
		{"iPhone", ios}, {"iPad", ios}, {"Android", android},
		{"Firefox/", firefox}, // on a computer: it may keep its own list
		{"Macintosh", mac}, {"Windows", windows}, {"CrOS", ""}, {"Linux", linux},
	} {
		if strings.Contains(userAgent, d.mark) {
			return d.id
		}
	}
	return ""
}
