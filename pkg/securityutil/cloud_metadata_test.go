package securityutil

import (
	"net"
	"testing"
)

func TestIsCloudMetadataIP(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ip   string
		want bool
	}{
		{"169.254.169.254", true},
		{"169.254.169.253", true},
		{"169.254.170.2", true},
		{"168.63.129.16", true},
		{"100.100.100.200", true},
		{"192.0.0.192", true},
		{"fd00:ec2::254", true},
		{"fd20:ce::254", true},
		{"::ffff:169.254.169.254", true},
		{"64:ff9b::a9fe:a9fe", true}, // NAT64 169.254.169.254
		{"64:ff9b::a83f:8110", true}, // NAT64 168.63.129.16
		{"2002:a83f:8110::1", true},  // 6to4 168.63.129.16
		{"169.254.1.1", false},       // link-local, not metadata: other rules judge it
		{"100.64.1.5", false},        // shared address space, not metadata
		{"192.0.0.8", false},
		{"fd12:3456::10", false},
		{"8.8.8.8", false},
		{"64:ff9b::808:808", false},
	} {
		ip := net.ParseIP(tc.ip)
		if ip == nil {
			t.Fatalf("parse %q", tc.ip)
		}
		if got := IsCloudMetadataIP(ip); got != tc.want {
			t.Errorf("IsCloudMetadataIP(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
	if IsCloudMetadataIP(nil) {
		t.Error("IsCloudMetadataIP(nil) = true")
	}
}

func TestIsCloudMetadataHostname(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		host string
		want bool
	}{
		{"metadata.google.internal", true},
		{"metadata.google.internal.", true},
		{"METADATA.GOOGLE.INTERNAL", true},
		{"Metadata.Goog.", true},
		{" metadata.goog ", true},
		{"metadata.example.com", false},
		{"google.internal", false},
		{"hooks.example.com", false},
	} {
		if got := IsCloudMetadataHostname(tc.host); got != tc.want {
			t.Errorf("IsCloudMetadataHostname(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}
