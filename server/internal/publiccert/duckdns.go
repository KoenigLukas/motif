package publiccert

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// duckDNSURL is the update address of DuckDNS (https://www.duckdns.org/spec.jsp).
const duckDNSURL = "https://www.duckdns.org/update"

// duckDNS sets the records of one free name. DuckDNS keeps one address and one
// text per name and answers with both for every name below it, so
// _acme-challenge.<name>.duckdns.org has the text too.
type duckDNS struct {
	url    string
	name   string // without .duckdns.org
	token  func() (string, error)
	client *http.Client
}

func (d *duckDNS) setAddress(ctx context.Context, ip string) error {
	return d.update(ctx, url.Values{"ip": {ip}})
}

func (d *duckDNS) setText(ctx context.Context, text string) error {
	return d.update(ctx, url.Values{"txt": {text}})
}

func (d *duckDNS) clearText(ctx context.Context) error {
	return d.update(ctx, url.Values{"txt": {""}, "clear": {"true"}})
}

// update sends one change. The token stands in the address of the request, the
// only form DuckDNS has, so no error may carry that address.
func (d *duckDNS) update(ctx context.Context, change url.Values) error {
	token, err := d.token()
	if err != nil {
		return err
	}
	change.Set("domains", d.name)
	change.Set("token", token)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.url+"?"+change.Encode(), nil)
	if err != nil {
		return errors.New("DuckDNS: the request could not be built")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // without the address
		}
		return fmt.Errorf("DuckDNS does not answer: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	if err != nil {
		return fmt.Errorf("DuckDNS does not answer: %w", err)
	}
	switch answer := strings.TrimSpace(string(body)); {
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("DuckDNS answered with the status %d", resp.StatusCode)
	case answer == "KO":
		return fmt.Errorf("DuckDNS refused the change of %s.duckdns.org: the name or its token is wrong", d.name)
	case answer != "OK":
		return errors.New("DuckDNS gave an answer that motif does not know")
	}
	return nil
}
