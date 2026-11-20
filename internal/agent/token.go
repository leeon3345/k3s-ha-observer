package agent

import (
	"errors"
	"os"
	"strings"
)

// maxTokenBytes bounds the token file read. A projected ServiceAccount token
// is a JWT of a few hundred bytes; the bound keeps a wrong path from pulling
// a large file into memory.
const maxTokenBytes = 8192

// errNoToken reports that no token path is configured, which is the
// development case: no Authorization header is sent and the Hub is expected
// to run without authentication (Scope 4).
var errNoToken = errors.New("no token path configured")

// readToken reads the Hub audience token from the configured path. ADR-008 D5
// requires a fresh read per request because kubelet rotates the projected
// token file in place.
//
// Neither the token nor the file content ever reaches a return value other
// than the token itself: the error carries only the failure kind, so a log
// line or GET /diag built from it cannot contain the token (Scope 4, AC5).
func (s *Sender) readToken() (string, error) {
	if s.tokenPath == "" {
		return "", errNoToken
	}
	f, err := os.Open(s.tokenPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", errors.New("token file does not exist")
		}
		if errors.Is(err, os.ErrPermission) {
			return "", errors.New("token file is not readable")
		}
		return "", errors.New("token file cannot be opened")
	}
	defer f.Close()
	buf := make([]byte, maxTokenBytes)
	n, err := f.Read(buf)
	if err != nil && n == 0 {
		return "", errors.New("token file cannot be read")
	}
	// kubelet writes the token with no trailing newline, but a hand-made file
	// in a development cluster usually has one and a header value may not
	// contain a newline at all.
	token := strings.TrimSpace(string(buf[:n]))
	if token == "" {
		return "", errors.New("token file is empty")
	}
	if strings.ContainsAny(token, "\r\n") {
		return "", errors.New("token file holds more than one line")
	}
	return token, nil
}
