package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeAIProviderHeaders(t *testing.T) {
	got, err := NormalizeAIProviderHeaders(map[string]string{" cf-aig-gateway-id ": " pulse ", "cf-aig-authorization": "Bearer token"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"cf-aig-gateway-id": "pulse", "cf-aig-authorization": "Bearer token"}, got)

	tooMany := map[string]string{}
	for i := 0; i <= maxAIProviderHeaders; i++ {
		tooMany[fmt.Sprintf("x-%d", i)] = "v"
	}
	const secret = "topsecret"
	for name, headers := range map[string]map[string]string{
		"empty name":          {"": secret},
		"space in name":       {"x y": secret},
		"colon in name":       {"x:": secret},
		"line break in name":  {"x\r\ny": secret},
		"CR in value":         {"x-a": secret + "\rb"},
		"LF in value":         {"x-a": secret + "\nx-b: c"},
		"NUL in value":        {"x-a": secret + "\x00b"},
		"blank value":         {"x-a": "  "},
		"duplicate":           {"x-a": secret, "X-A": secret},
		"too many":            tooMany,
		"too large":           {"x-a": secret + strings.Repeat("a", maxAIProviderHeaderBytes)},
		"authorization":       {"Authorization": secret},
		"content type":        {"Content-Type": secret},
		"content length":      {"content-length": "1"},
		"content encoding":    {"Content-Encoding": "gzip"},
		"host":                {"HOST": secret},
		"accept":              {"Accept": secret},
		"accept encoding":     {"Accept-Encoding": "gzip"},
		"connection":          {"Connection": "x-a"},
		"keep alive":          {"Keep-Alive": "1"},
		"te":                  {"TE": "trailers"},
		"trailer":             {"Trailer": "x-a"},
		"transfer encoding":   {"Transfer-Encoding": "chunked"},
		"upgrade":             {"Upgrade": "h2c"},
		"proxy authorization": {"Proxy-Authorization": secret},
		"proxy connection":    {"Proxy-Connection": "close"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NormalizeAIProviderHeaders(headers)
			require.Error(t, err)
			require.NotContains(t, err.Error(), secret)
		})
	}
}

func TestOpenAIHeadersAreEncryptedAndRemovedWithTheProvider(t *testing.T) {
	dir := t.TempDir()
	persistence := NewConfigPersistence(dir)
	cfg := NewDefaultAIConfig()
	cfg.OpenAIBaseURL = "https://gateway.example/v1"
	cfg.OpenAIHeaders = map[string]string{"x-gateway-token": "header-secret-value"}
	require.NoError(t, persistence.SaveAIConfig(*cfg))

	require.NoError(t, filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NotContains(t, string(data), "header-secret-value", path)
		return nil
	}))

	loaded, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, cfg.OpenAIHeaders, loaded.OpenAIRequestHeaders())
	require.NoError(t, loaded.RemoveProvider(AIProviderOpenAI))
	require.Empty(t, loaded.OpenAIHeaders)
}
