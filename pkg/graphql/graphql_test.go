package graphql

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ask(t *testing.T, status int, answer string) (string, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		assert.JSONEq(t, `{"query":"{ name }","variables":{"a":1}}`, string(body))
		assert.Equal(t, "k3y", r.Header.Get("Authorization"))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	var got struct{ Name string }
	err := Client{Service: "Service", URL: server.URL}.Ask(t.Context(), "k3y", "{ name }", map[string]any{"a": 1}, &got)
	return got.Name, err
}

func TestAsk(t *testing.T) {
	name, err := ask(t, http.StatusOK, `{"data":{"name":"x"}}`)
	require.NoError(t, err)
	assert.Equal(t, "x", name)
}

func TestAskFails(t *testing.T) {
	for name, test := range map[string]struct {
		status       int
		answer, want string
	}{
		"HTTP error with a message": {http.StatusUnauthorized, `{"message":"bad key"}`, "Service answered 401 Unauthorized: bad key"},
		"HTTP error with errors":    {http.StatusBadRequest, `{"errors":[{"message":"bad field"}]}`, "Service answered 400 Bad Request: bad field"},
		"HTTP error without JSON":   {http.StatusBadGateway, `<html>`, "Service answered 502 Bad Gateway"},
		"errors and data":           {http.StatusOK, `{"data":{"name":"x"},"errors":[{"message":"half"}]}`, "Service answered: half"},
		"not JSON":                  {http.StatusOK, `<html>`, "read the answer of Service"},
		"no data":                   {http.StatusOK, `{"data":null}`, "Service answered with no data"},
		"other data":                {http.StatusOK, `{"data":{"name":1}}`, "read the answer of Service"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ask(t, test.status, test.answer)
			assert.ErrorContains(t, err, test.want)
		})
	}
	_, err := ask(t, http.StatusBadRequest, `{"message":"`+strings.Repeat("x", 2000)+`"}`)
	assert.Less(t, len(err.Error()), 600)
}
