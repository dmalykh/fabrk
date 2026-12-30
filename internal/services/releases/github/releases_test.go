package github

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func latest(t *testing.T, status int, answer string) (string, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Authorization"))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	return New(slog.New(slog.DiscardHandler), Config{URL: server.URL}).Latest(t.Context())
}

func TestLatest(t *testing.T) {
	version, err := latest(t, http.StatusOK, `{"tag_name":"v0.11.0","name":"x"}`)
	require.NoError(t, err)
	assert.Equal(t, "v0.11.0", version)
}

func TestLatestFails(t *testing.T) {
	_, err := latest(t, http.StatusNotFound, `{"message":"Not Found"}`)
	require.ErrorContains(t, err, "404")
	_, err = latest(t, http.StatusOK, `<html>`)
	require.Error(t, err)
	_, err = latest(t, http.StatusOK, `{"tag_name":"v1\u001b[31m"}`)
	require.ErrorContains(t, err, "is not a version")
}
