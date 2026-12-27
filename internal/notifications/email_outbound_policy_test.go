package notifications

import (
	"net"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/stretchr/testify/require"
)

// The address was checked when the settings were saved, but its name can point
// somewhere else by the time a message is sent.
func TestEmailDeliveryKeepsSavedOutboundPolicy(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	var accepted atomic.Int32
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			_ = conn.Close()
		}
	}()

	send := func(policy securityutil.ConnectionOutboundPolicy, tls, startTLS bool) (error, error) {
		config := EmailConfig{
			Enabled: true, SMTPHost: "localhost", SMTPPort: listener.Addr().(*net.TCPAddr).Port, From: "pulse@example.test",
			To: []string{"ops@example.test"}, TLS: tls, StartTLS: startTLS, OutboundPolicy: policy,
		}
		manager := newEmailDeliveryManager(config, config.To)
		manager.config.MaxRetries = 0
		return manager.SendEmailWithRetry("subject", "<p>body</p>", "body"), manager.TestConnection()
	}
	for _, transport := range []struct {
		name          string
		tls, startTLS bool
	}{{"plain", false, false}, {"STARTTLS", false, true}, {"TLS", true, false}} {
		for _, policy := range []securityutil.ConnectionOutboundPolicy{securityutil.ConnectionOutboundTenantLAN, securityutil.ConnectionOutboundTenantPublic} {
			sendErr, testErr := send(policy, transport.tls, transport.startTLS)
			require.ErrorIs(t, sendErr, securityutil.ErrTenantOutboundDestination, "%s send under %s", transport.name, policy)
			require.ErrorIs(t, testErr, securityutil.ErrTenantOutboundDestination, "%s test under %s", transport.name, policy)
		}
	}
	require.Zero(t, accepted.Load(), "a refused address was contacted")

	_, _ = send("", false, false)
	require.NotZero(t, accepted.Load(), "an instance-managed SMTP server on this machine was not contacted")
}
