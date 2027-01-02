package config

import "testing"

func TestIsLocalModelEndpoint(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://127.0.0.1:8000/v1":       true,
		"http://localhost:8080/v1":       true,
		"http://192.168.1.42:8000/v1":    true,
		"http://169.254.10.2/v1":         true,
		"http://0.0.0.0:8000/v1":         true,
		"http://[::1]:8000/v1":           true,
		"http://[fd00::5]:8000/v1":       true,
		"http://100.64.0.1:8000/v1":      true, // Tailscale and other carrier-grade NAT
		"http://100.127.255.254/v1":      true,
		"http://100.63.255.255/v1":       false,
		"http://100.128.0.1/v1":          false,
		"http://vllm.lan:8000/v1":        true,
		"http://VLLM.Home.Arpa.:8000/v1": true,
		"http://llama-box:8080/v1":       true,
		"https://api.openai.com/v1":      false,
		"https://openrouter.ai/api/v1":   false,
		"http://8.8.8.8/v1":              false,
		"http://lan.example.com/v1":      false,
		"192.168.1.42:8000":              false,
		"":                               false,
	} {
		if got := IsLocalModelEndpoint(raw); got != want {
			t.Errorf("IsLocalModelEndpoint(%q) = %v, want %v", raw, got, want)
		}
	}
}
