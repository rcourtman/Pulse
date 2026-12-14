package notifications

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

// broadAllowlist covers every range a cloud metadata or credential endpoint
// lives in. Operators add ranges like these for receivers on their own
// networks; none of them may admit a metadata endpoint.
const broadAllowlist = "169.254.0.0/16,fc00::/7,100.64.0.0/10,192.0.0.0/24,168.63.129.16/32,127.0.0.0/8"

func TestValidateWebhookURLRefusesCloudMetadataAheadOfAllowlist(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		url     string
		answers []string
	}{
		{name: "Azure WireServer literal", url: "http://168.63.129.16/machine?comp=goalstate"},
		{name: "Oracle metadata literal", url: "http://192.0.0.192/opc/v2/instance/"},
		{name: "Alibaba metadata literal", url: "http://100.100.100.200/latest/meta-data/"},
		{name: "AWS IPv6 metadata literal", url: "http://[fd00:ec2::254]/latest/meta-data/"},
		{name: "IPv4-mapped metadata literal", url: "http://[::ffff:169.254.169.254]/latest/meta-data/"},
		{name: "NAT64 WireServer literal", url: "http://[64:ff9b::a83f:8110]/"},
		{name: "upper-case link-local IPv6 literal", url: "http://[FE80::1]/"},
		{name: "GCP hostname with trailing dot", url: "http://metadata.google.internal./computeMetadata/v1/"},
		{name: "GCP hostname upper case", url: "http://METADATA.GOOGLE.INTERNAL/computeMetadata/v1/"},
		{name: "GCP short hostname with trailing dot", url: "http://Metadata.Goog./computeMetadata/v1/"},
		{name: "name resolving to instance metadata", url: "http://receiver.example/hook", answers: []string{"169.254.169.254"}},
		{name: "name resolving to ECS credentials", url: "http://receiver.example/hook", answers: []string{"169.254.170.2"}},
		{name: "name resolving to WireServer", url: "http://receiver.example/hook", answers: []string{"168.63.129.16"}},
		{name: "name resolving to AWS IPv6 metadata", url: "http://receiver.example/hook", answers: []string{"fd00:ec2::254"}},
		{name: "name resolving to Oracle metadata", url: "http://receiver.example/hook", answers: []string{"192.0.0.192"}},
		{name: "name with one metadata answer among allowed ones", url: "http://receiver.example/hook", answers: []string{"100.64.1.5", "100.100.100.200"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			nm := &NotificationManager{}
			if err := nm.UpdateAllowedPrivateCIDRs(broadAllowlist); err != nil {
				t.Fatalf("allowlist: %v", err)
			}
			if tc.answers != nil {
				nm.resolveWebhookIPs = fixedWebhookAnswers(t, tc.answers)
			} else {
				nm.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) {
					t.Errorf("metadata URL %s reached DNS resolution", tc.url)
					return nil, &net.DNSError{Err: "unexpected lookup", IsNotFound: true}
				}
			}
			err := nm.ValidateWebhookURL(tc.url)
			if err == nil {
				t.Fatalf("ValidateWebhookURL(%s) accepted a cloud metadata destination", tc.url)
			}
			if strings.Contains(err.Error(), privateWebhookReceiverHelp) {
				t.Fatalf("metadata refusal must not point operators at the allowlist: %v", err)
			}
		})
	}
}

// The floor must not take allowlisted private receivers away.
func TestValidateWebhookURLKeepsAllowlistedPrivateReceivers(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{"100.64.1.5", "192.168.1.10", "fd12:3456::10"} {
		nm := &NotificationManager{}
		if err := nm.UpdateAllowedPrivateCIDRs(broadAllowlist + ",192.168.1.0/24"); err != nil {
			t.Fatalf("allowlist: %v", err)
		}
		nm.resolveWebhookIPs = fixedWebhookAnswers(t, []string{answer})
		if err := nm.ValidateWebhookURL("http://receiver.example/hook"); err != nil {
			t.Fatalf("allowlisted receiver at %s refused: %v", answer, err)
		}
	}
}

// Delivery re-resolves at dial time, so the floor must hold there too, even
// for a URL that never passed validation.
func TestWebhookDialerRefusesCloudMetadataAheadOfAllowlist(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		url     string
		answers []string
	}{
		{name: "WireServer literal", url: "http://168.63.129.16/"},
		{name: "allowlisted link-local metadata literal", url: "http://169.254.169.254/latest/meta-data/"},
		{name: "metadata hostname with trailing dot", url: "http://metadata.google.internal./"},
		{name: "name resolving only to metadata", url: "http://receiver.example/", answers: []string{"169.254.169.254", "fd00:ec2::254"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			nm := &NotificationManager{}
			if err := nm.UpdateAllowedPrivateCIDRs(broadAllowlist); err != nil {
				t.Fatalf("allowlist: %v", err)
			}
			if tc.answers != nil {
				nm.resolveWebhookIPs = fixedWebhookAnswers(t, tc.answers)
			} else {
				nm.resolveWebhookIPs = func(context.Context, string) ([]net.IP, error) {
					t.Errorf("metadata URL %s reached DNS resolution", tc.url)
					return nil, &net.DNSError{Err: "unexpected lookup", IsNotFound: true}
				}
			}
			client := nm.createSecureWebhookClient(2 * time.Second)
			t.Cleanup(client.CloseIdleConnections)
			resp, err := client.Get(tc.url)
			if resp != nil {
				resp.Body.Close()
			}
			if err == nil || !strings.Contains(err.Error(), "cloud metadata") {
				t.Fatalf("dial to %s: got %v, want cloud metadata refusal", tc.url, err)
			}
		})
	}
}

func fixedWebhookAnswers(t *testing.T, answers []string) func(context.Context, string) ([]net.IP, error) {
	t.Helper()
	ips := make([]net.IP, 0, len(answers))
	for _, answer := range answers {
		ip := net.ParseIP(answer)
		if ip == nil {
			t.Fatalf("parse %q", answer)
		}
		ips = append(ips, ip)
	}
	return func(context.Context, string) ([]net.IP, error) { return ips, nil }
}
