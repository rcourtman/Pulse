package alerting

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/stretchr/testify/mock"
)

func TestTenantEmailUpdateAndTestKeepInstanceManagedSMTPServer(t *testing.T) {
	t.Parallel()

	policies := []struct {
		name         string
		policy       securityutil.TenantOutboundPolicy
		savedHost    string
		wantTenant   securityutil.ConnectionOutboundPolicy
		refusedOther string
	}{
		{
			name:         "lan_tenant_loopback_server",
			policy:       securityutil.TenantOutboundPolicy{AllowPrivateNetworks: true},
			savedHost:    "127.0.0.1",
			wantTenant:   securityutil.ConnectionOutboundTenantLAN,
			refusedOther: "127.0.0.2",
		},
		{
			name:         "cloud_tenant_private_server",
			policy:       securityutil.TenantOutboundPolicy{AllowPrivateNetworks: false},
			savedHost:    "192.168.77.10",
			wantTenant:   securityutil.ConnectionOutboundTenantPublic,
			refusedOther: "192.168.77.11",
		},
	}

	for _, tc := range policies {
		t.Run(tc.name, func(t *testing.T) {
			saved := notifications.EmailConfig{
				Enabled:        true,
				SMTPHost:       tc.savedHost,
				SMTPPort:       25,
				From:           "pulse@example.test",
				To:             []string{"old@example.test"},
				Password:       "saved-secret",
				OutboundPolicy: "",
			}
			tenantCtx := securityutil.WithTenantOutboundPolicy(context.Background(), tc.policy)

			t.Run("update_same_instance_managed_server_allowed", func(t *testing.T) {
				h, manager, persistence := savedCredentialHandlers()
				manager.On("GetEmailConfig").Return(saved).Once()
				expected := mock.MatchedBy(func(cfg notifications.EmailConfig) bool {
					return cfg.SMTPHost == tc.savedHost &&
						cfg.SMTPPort == 25 &&
						cfg.OutboundPolicy == "" &&
						cfg.Password == saved.Password &&
						len(cfg.To) == 1 && cfg.To[0] == "new@example.test"
				})
				persistence.On("SaveEmailConfig", expected).Return(nil).Once()
				manager.On("SetEmailConfig", expected).Return(nil).Once()

				body, _ := json.Marshal(notifications.EmailConfig{
					Enabled:  true,
					SMTPHost: tc.savedHost,
					SMTPPort: 25,
					From:     "pulse@example.test",
					To:       []string{"new@example.test"},
				})
				req := httptest.NewRequest(http.MethodPut, "/api/notifications/email", bytes.NewReader(body)).WithContext(tenantCtx)
				w := httptest.NewRecorder()
				h.UpdateEmailConfig(w, req)
				if w.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
				}
				manager.AssertExpectations(t)
				persistence.AssertExpectations(t)
			})

			t.Run("test_same_instance_managed_server_allowed", func(t *testing.T) {
				h, manager, _ := savedCredentialHandlers()
				manager.On("GetEmailConfig").Return(saved).Once()
				expected := mock.MatchedBy(func(cfg *notifications.EmailConfig) bool {
					return cfg != nil &&
						cfg.SMTPHost == tc.savedHost &&
						cfg.SMTPPort == 25 &&
						cfg.OutboundPolicy == "" &&
						cfg.Password == saved.Password
				})
				manager.On("SendTestNotificationWithConfig", "email", expected, mock.Anything).Return(nil).Once()
				manager.On("IsEnabled").Return(true).Once()

				body, _ := json.Marshal(map[string]any{
					"method": "email",
					"config": notifications.EmailConfig{
						Enabled:  true,
						SMTPHost: tc.savedHost,
						SMTPPort: 25,
						From:     "pulse@example.test",
						To:       []string{"new@example.test"},
					},
				})
				req := httptest.NewRequest(http.MethodPost, "/api/notifications/test", bytes.NewReader(body)).WithContext(tenantCtx)
				w := httptest.NewRecorder()
				h.TestNotification(w, req)
				if w.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
				}
				manager.AssertExpectations(t)
			})

			for _, refused := range []struct {
				name string
				cfg  notifications.EmailConfig
			}{
				{
					name: "different_restricted_host",
					cfg:  notifications.EmailConfig{Enabled: true, SMTPHost: tc.refusedOther, SMTPPort: 25, Password: "entered"},
				},
				{
					name: "different_port_on_saved_host",
					cfg:  notifications.EmailConfig{Enabled: true, SMTPHost: tc.savedHost, SMTPPort: 587, Password: "entered"},
				},
			} {
				t.Run("update_refuses_"+refused.name, func(t *testing.T) {
					h, manager, persistence := savedCredentialHandlers()
					manager.On("GetEmailConfig").Return(saved).Once()

					body, _ := json.Marshal(refused.cfg)
					req := httptest.NewRequest(http.MethodPut, "/api/notifications/email", bytes.NewReader(body)).WithContext(tenantCtx)
					w := httptest.NewRecorder()
					h.UpdateEmailConfig(w, req)
					if w.Code != http.StatusForbidden {
						t.Fatalf("status = %d, want 403: %s", w.Code, w.Body.String())
					}
					manager.AssertExpectations(t)
					persistence.AssertExpectations(t)
				})

				t.Run("test_refuses_"+refused.name, func(t *testing.T) {
					h, manager, _ := savedCredentialHandlers()
					manager.On("GetEmailConfig").Return(saved).Once()

					body, _ := json.Marshal(map[string]any{"method": "email", "config": refused.cfg})
					req := httptest.NewRequest(http.MethodPost, "/api/notifications/test", bytes.NewReader(body)).WithContext(tenantCtx)
					w := httptest.NewRecorder()
					h.TestNotification(w, req)
					if w.Code != http.StatusForbidden {
						t.Fatalf("status = %d, want 403: %s", w.Code, w.Body.String())
					}
					manager.AssertExpectations(t)
				})
			}

			t.Run("blank_saved_host_does_not_bypass_tenant_policy", func(t *testing.T) {
				h, manager, persistence := savedCredentialHandlers()
				manager.On("GetEmailConfig").Return(notifications.EmailConfig{}).Once()
				expected := mock.MatchedBy(func(cfg notifications.EmailConfig) bool {
					return cfg.SMTPHost == "" && cfg.OutboundPolicy == tc.wantTenant
				})
				persistence.On("SaveEmailConfig", expected).Return(nil).Once()
				manager.On("SetEmailConfig", expected).Return(nil).Once()

				body, _ := json.Marshal(notifications.EmailConfig{Enabled: false})
				req := httptest.NewRequest(http.MethodPut, "/api/notifications/email", bytes.NewReader(body)).WithContext(tenantCtx)
				w := httptest.NewRecorder()
				h.UpdateEmailConfig(w, req)
				if w.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
				}
				manager.AssertExpectations(t)
				persistence.AssertExpectations(t)
			})

			t.Run("tenant_owned_restricted_host_still_refused", func(t *testing.T) {
				tenantSaved := saved
				tenantSaved.OutboundPolicy = tc.wantTenant
				h, manager, _ := savedCredentialHandlers()
				manager.On("GetEmailConfig").Return(tenantSaved).Once()

				body, _ := json.Marshal(map[string]any{
					"method": "email",
					"config": notifications.EmailConfig{Enabled: true, SMTPHost: tc.savedHost, SMTPPort: 25, Password: "entered"},
				})
				req := httptest.NewRequest(http.MethodPost, "/api/notifications/test", bytes.NewReader(body)).WithContext(tenantCtx)
				w := httptest.NewRecorder()
				h.TestNotification(w, req)
				if w.Code != http.StatusForbidden {
					t.Fatalf("status = %d, want 403: %s", w.Code, w.Body.String())
				}
				manager.AssertExpectations(t)
			})
		})
	}
}
