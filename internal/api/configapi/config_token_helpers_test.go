package configapi

import "testing"

func TestBuildPulseMonitorTokenName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		candidates []string
		want       string
	}{
		{
			name:       "uses url host when available",
			candidates: []string{"https://192.168.0.98:7655"},
			want:       "pulse-192-168-0-98",
		},
		{
			name:       "uses bare host with port",
			candidates: []string{"pulse.example.com:7655"},
			want:       "pulse-pulse-example-com",
		},
		{
			name:       "falls back to second candidate",
			candidates: []string{"", "tower.local"},
			want:       "pulse-tower-local",
		},
		{
			name:       "prefers canonical pulse url over request local fallback",
			candidates: []string{"https://public.example.com/base", "127.0.0.1:7655"},
			want:       "pulse-public-example-com",
		},
		{
			name:       "falls back to server when no valid candidates",
			candidates: []string{"", "   "},
			want:       "pulse-server",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildPulseMonitorTokenName(tc.candidates...)
			if got != tc.want {
				t.Fatalf("buildPulseMonitorTokenName(%v) = %q, want %q", tc.candidates, got, tc.want)
			}
		})
	}
}

func TestPulseTokenSlugTruncatesToMaxLen(t *testing.T) {
	t.Parallel()
	// 64 chars to ensure truncation path is exercised.
	raw := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890"
	got := pulseTokenSlug(raw)
	if len(got) > 48 {
		t.Fatalf("pulseTokenSlug length = %d, want <= 48", len(got))
	}
}
