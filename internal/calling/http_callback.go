package calling

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// maxCallbackResponseBytes caps what is read (and kept in IVR variables)
	// from a callback's answer.
	maxCallbackResponseBytes = 64 * 1024
	// maxCallbackRedirects caps how many redirects a callback follows.
	maxCallbackRedirects = 3
)

// HTTPCallbackResult holds the response from an HTTP callback.
type HTTPCallbackResult struct {
	StatusCode int
	Body       string
}

// SetHTTPClient sets the client IVR and transfer callbacks are sent with. It
// must refuse private and internal addresses (the server's SSRF-safe client):
// each company sets its own callback URLs. Without one, callbacks are not sent.
func (m *Manager) SetHTTPClient(c *http.Client) { m.httpClient = c }

// sendHTTPCallback performs an HTTP request with configurable method, headers,
// and body. The URL is set per company in the IVR flow editor, so only http(s)
// URLs are called, through the SSRF-safe client, with few redirects and a
// capped answer.
func (m *Manager) sendHTTPCallback(rawURL, method string, headers map[string]string, body string, timeout time.Duration) (*HTTPCallbackResult, error) {
	if m.httpClient == nil {
		return nil, errors.New("no outbound HTTP client set; callback not sent")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("callback URL must be an http or https address")
	}

	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}

	req, err := http.NewRequest(method, rawURL, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}

	client := *m.httpClient
	client.Timeout = timeout
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= maxCallbackRedirects {
			return errors.New("too many redirects")
		}
		if next.URL.Scheme != "http" && next.URL.Scheme != "https" {
			return errors.New("redirect to a non-http address")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxCallbackResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	return &HTTPCallbackResult{
		StatusCode: resp.StatusCode,
		Body:       string(respBody),
	}, nil
}

// interpolateTemplate replaces {{key}} placeholders with values from the variables map.
func interpolateTemplate(tpl string, vars map[string]string) string {
	for k, v := range vars {
		tpl = strings.ReplaceAll(tpl, "{{"+k+"}}", v)
	}
	return tpl
}
