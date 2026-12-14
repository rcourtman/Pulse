package api

import "testing"

// Off-site webhook URLs are delivered by the relay from its own network, so a
// destination that names a cloud metadata endpoint or a non-public range is
// refused however it is spelled.
func TestValidateCompanionWebhookInputRefusesNonPublicDestinations(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"https://localhost./hook",
		"https://receiver.localhost/hook",
		"https://nas.local./hook",
		"https://service.internal./hook",
		"https://metadata.google.internal./computeMetadata/v1/",
		"https://METADATA.GOOG/computeMetadata/v1/",
		"https://metadata.goog/computeMetadata/v1/",
		"https://168.63.129.16/machine",
		"https://192.0.0.192/opc/v2/instance/",
		"https://192.0.0.8/hook",
		"https://100.100.100.200/latest/meta-data/",
		"https://240.0.0.1/hook",
		"https://169.254.169.254/latest/meta-data/",
		"https://[fd00:ec2::254]/latest/meta-data/",
		"https://[::ffff:169.254.169.254]/latest/meta-data/",
		"https://[64:ff9b::a9fe:a9fe]/latest/meta-data/",
		"https://[64:ff9b::a00:1]/hook",
		"https://[2002:7f00:1::]/hook",
		"https://./hook",
	} {
		if got, err := validateCompanionWebhookInput(raw); err == nil {
			t.Errorf("validateCompanionWebhookInput(%q) accepted %q", raw, got)
		}
	}
}

func TestValidateCompanionWebhookInputKeepsPublicDestinations(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"https://hooks.example.com/pulse",
		"https://hooks.example.com./pulse",
		"https://8.8.8.8/hook",
		"https://[2607:f8b0::1]/hook",
		"https://[64:ff9b::808:808]/hook",
	} {
		if _, err := validateCompanionWebhookInput(raw); err != nil {
			t.Errorf("validateCompanionWebhookInput(%q) refused a public destination: %v", raw, err)
		}
	}
}
