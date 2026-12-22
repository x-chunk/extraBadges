package admincli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// serverError is an error that the server, or something in front of it,
// answered with.
type serverError struct {
	status        int
	code, message string
}

func (e *serverError) Error() string {
	if e.code == "" {
		return fmt.Sprintf("the server answered with status %d", e.status)
	}
	return e.code + ": " + e.message
}

// api calls the admin API and decodes the response into out. With --json it
// prints the response instead and reports printed.
func (c *call) api(method, path string, body, out any) (printed bool, err error) {
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return false, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, strings.TrimRight(c.url, "/")+"/v1/admin"+path, payload)
	if err != nil {
		return false, usageError(err.Error())
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return false, err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct{ Code, Message string }
		}
		_ = json.Unmarshal(raw, &e) // a proxy may answer with something else
		return false, &serverError{resp.StatusCode, e.Error.Code, e.Error.Message}
	}
	if resp.StatusCode == http.StatusNoContent {
		return false, nil
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return false, &serverError{status: resp.StatusCode, code: "bad_response", message: err.Error()}
		}
	}
	if c.json {
		_, _ = c.Out.Write(raw)
		return true, nil
	}
	return false, nil
}
