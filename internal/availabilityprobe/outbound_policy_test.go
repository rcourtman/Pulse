package availabilityprobe

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

// "localhost" stands in for a name that passed the check when it was saved and
// points at this server by the time the check runs.
func TestSavedPolicyIsAppliedWhenTheCheckConnects(t *testing.T) {
	var reached atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Add(1) }))
	defer server.Close()
	_, portText, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	target := func(protocol config.AvailabilityProbeProtocol, address string, policy securityutil.ConnectionOutboundPolicy) config.AvailabilityTarget {
		target := config.NewAvailabilityTarget()
		target.Name, target.Protocol, target.Address, target.Port = "check", protocol, address, port
		target.OutboundPolicy = policy
		switch protocol {
		case config.AvailabilityProbeICMP:
			target.Port = 0
		case config.AvailabilityProbeUDP:
			target.UDPMode = config.AvailabilityUDPOpenOrFiltered
		case config.AvailabilityProbeDNS:
			target.DNS = &config.AvailabilityDNSConfig{QueryName: "example.test", RecordType: "A"}
		}
		return target
	}
	for _, protocol := range []config.AvailabilityProbeProtocol{
		config.AvailabilityProbeICMP, config.AvailabilityProbeTCP, config.AvailabilityProbeUDP,
		config.AvailabilityProbeDNS, config.AvailabilityProbeHTTP, config.AvailabilityProbeHTTPS,
	} {
		for _, policy := range []securityutil.ConnectionOutboundPolicy{
			securityutil.ConnectionOutboundTenantLAN, securityutil.ConnectionOutboundTenantPublic, "forged",
		} {
			for _, address := range []string{"localhost", "127.0.0.1"} {
				t.Run(string(protocol)+"/"+string(policy)+"/"+address, func(t *testing.T) {
					result, err := DetailedResult(context.Background(), target(protocol, address, policy))
					if err == nil || result.Outcome != OutcomeUnreachable || result.TransportOutcome != OutcomeUnreachable {
						t.Fatalf("result = %+v, %v, want a refusal", result, err)
					}
					if protocol != config.AvailabilityProbeHTTP && protocol != config.AvailabilityProbeHTTPS &&
						!errors.Is(err, securityutil.ErrTenantOutboundDestination) {
						t.Fatalf("error = %v, want the outbound refusal", err)
					}
				})
			}
		}
	}
	if got := reached.Load(); got != 0 {
		t.Fatalf("restricted checks reached this server %d times", got)
	}
	// No policy keeps what an instance administrator's checks could always do.
	for _, protocol := range []config.AvailabilityProbeProtocol{config.AvailabilityProbeTCP, config.AvailabilityProbeHTTP} {
		if _, err := DetailedResult(context.Background(), target(protocol, "localhost", "")); err != nil {
			t.Fatalf("unrestricted %s check failed: %v", protocol, err)
		}
	}
	if reached.Load() == 0 {
		t.Fatal("the unrestricted HTTP check never reached the server")
	}
}

func TestPinnedAddressesSurviveTargetNormalization(t *testing.T) {
	for _, address := range []string{"192.168.0.10", "fd00::10"} {
		pinned, err := securityutil.ConnectionOutboundTenantLAN.PinHost(context.Background(), address)
		if err != nil {
			t.Fatal(err)
		}
		if got := (config.AvailabilityTarget{Address: pinned}).ProbeAddress(); got != address {
			t.Errorf("probe address = %q, want %q", got, address)
		}
	}
}
