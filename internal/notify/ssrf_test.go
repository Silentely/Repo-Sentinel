package notify

import (
	"net"
	"testing"
)

func TestIsBlockedIPWithPrivate_BlocksCloudMetadataAndLinkLocalEvenWhenAllowPrivate(t *testing.T) {
	cases := []struct {
		ip           string
		allowPrivate bool
		wantBlocked  bool
	}{
		// Metadata / link-local must ALWAYS be blocked even when allowPrivate=true
		{"169.254.169.254", true, true},
		{"::ffff:169.254.169.254", true, true},
		{"100.100.100.200", true, true},
		{"::ffff:100.100.100.200", true, true},
		{"fd00:ec2::254", true, true},
		{"fe80::1", true, true},
		{"ff02::1", true, true},
		{"0.0.0.0", true, true},
		// Loopback & RFC1918 allowed ONLY when allowPrivate=true
		{"127.0.0.1", true, false},
		{"10.0.0.1", true, false},
		{"192.168.1.10", true, false},
		{"127.0.0.1", false, true},
		{"10.0.0.1", false, true},
		// Public IP always allowed
		{"8.8.8.8", false, false},
		{"8.8.8.8", true, false},
	}
	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		if ip == nil {
			t.Fatalf("failed to parse IP %q", tc.ip)
		}
		if got := isBlockedIPWithPrivate(ip, tc.allowPrivate); got != tc.wantBlocked {
			t.Errorf("isBlockedIPWithPrivate(%q, allowPrivate=%v) = %v, want %v", tc.ip, tc.allowPrivate, got, tc.wantBlocked)
		}
	}
}
