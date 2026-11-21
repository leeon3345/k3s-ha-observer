package k8s

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// maxListBytes bounds the response body that is decoded. The whole cluster is
// about 30 Pods and 15 Services (ADR-004 Context), which is a few hundred
// kilobytes; this only keeps a wrong address or a runaway cluster from feeding
// an unbounded body into the decoder and through the Hub's 256Mi budget.
const maxListBytes = 32 << 20

// maxTokenBytes bounds the token file read. A projected ServiceAccount token
// is about one kilobyte.
const maxTokenBytes = 1 << 16

// list performs one LIST of one resource and decodes it into out. client is
// built once per cycle by the caller, because the three LISTs of one cycle run
// concurrently and must not race to create it.
//
// resourceVersion is deliberately not sent: ADR-004 D1 reads the latest state
// consistently on every cycle, which is what makes each cycle a full
// resync and keeps the reconnect path identical to the normal path.
//
// The token file is read again here rather than at start-up, because kubelet
// replaces it before it expires and a token read once would start answering
// 401 (ADR-004 D1).
func (c *Cache) list(ctx context.Context, client *http.Client, resource string, out any) error {
	token, err := readToken(c.opts.TokenPath)
	if err != nil {
		return err
	}

	reqCtx, cancel := context.WithTimeout(ctx, c.opts.Timeout)
	defer cancel()

	u := &url.URL{Scheme: "https", Host: c.host, Path: "/api/v1/" + resource}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fmt.Errorf("build %s request: %v", resource, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		// The URL error's own text repeats the request URL and nothing
		// secret, but it is unwrapped so the message stays short.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return fmt.Errorf("list %s: %v", resource, urlErr.Err)
		}
		return fmt.Errorf("list %s: %v", resource, err)
	}
	defer func() {
		// Drain a little so the connection can be reused, then close.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("list %s: API server returned %d", resource, resp.StatusCode)
	}

	dec := json.NewDecoder(io.LimitReader(resp.Body, maxListBytes))
	if err := dec.Decode(out); err != nil {
		// The body is not echoed. A cluster-wide Pod list may hold plaintext
		// env values (ADR-004 Security), and this message reaches the log and
		// the Hub's diagnostic API.
		return fmt.Errorf("list %s: decode response", resource)
	}
	return nil
}

// httpClient returns the client, building it on first use.
//
// It is built lazily so a CA file that is not in place at start-up does not
// stop the Hub: ADR-004 D4 keeps the collection API open while the first LIST
// has not succeeded, and a failure here is reported as a list failure on every
// cycle until the file can be read.
//
// It is called only from the Run goroutine, once per cycle before the three
// LISTs start.
func (c *Cache) httpClient() (*http.Client, error) {
	if c.client != nil {
		return c.client, nil
	}
	pem, err := os.ReadFile(c.opts.CAPath)
	if err != nil {
		return nil, fmt.Errorf("read API server CA: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("API server CA file holds no certificate")
	}
	c.client = newHTTPClient(pool, c.opts.Timeout)
	return c.client, nil
}

// readToken reads the ServiceAccount token. ADR-004 D1 re-reads it on every
// request because kubelet replaces the file when the token is rotated.
//
// The token value never appears in an error: these messages reach the Hub log
// and its diagnostic API.
func readToken(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("read service account token: %v", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxTokenBytes))
	if err != nil {
		return "", fmt.Errorf("read service account token: %v", err)
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", errors.New("service account token file is empty")
	}
	// A token is a JWT: printable ASCII with no spaces. Checking it here keeps
	// a damaged file from becoming an invalid HTTP header, and keeps the value
	// out of the transport's own error message.
	for i := 0; i < len(token); i++ {
		if token[i] <= ' ' || token[i] > '~' {
			return "", errors.New("service account token holds an unexpected byte")
		}
	}
	return token, nil
}
