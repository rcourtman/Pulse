package api

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/crewjam/saml"
	"golang.org/x/oauth2"
)

// A refused response sends the browser back with the right code, and the
// server learns the reason without any of the response's own contents.
func TestSAMLRefusalNamesTheCause(t *testing.T) {
	const private = "SYNTHETIC-PRIVATE-VALUE"
	for name, tc := range map[string]struct {
		edit   func(*saml.Assertion)
		code   string
		reason string
	}{
		"no NameID": {
			edit:   func(a *saml.Assertion) { a.Subject.NameID = nil },
			code:   "missing_subject",
			reason: samlMissingSubjectReason,
		},
		"blank NameID": {
			edit:   func(a *saml.Assertion) { a.Subject.NameID.Value = "   " },
			code:   "missing_subject",
			reason: samlMissingSubjectReason,
		},
		"another audience": {
			edit: func(a *saml.Assertion) {
				a.Conditions.AudienceRestrictions = []saml.AudienceRestriction{{Audience: saml.Audience{Value: private}}}
			},
			code:   "saml_validation_failed",
			reason: "the audience is not this Pulse server's entity ID",
		},
		"another issuer": {
			edit:   func(a *saml.Assertion) { a.Issuer.Value = private },
			code:   "saml_validation_failed",
			reason: "the issuer is not the saved identity provider",
		},
	} {
		t.Run(name, func(t *testing.T) {
			manager := GetTenantAuditManager()
			SetTenantAuditManager(nil)
			t.Cleanup(func() { SetTenantAuditManager(manager) })
			logger := &testAuditLogger{}
			setAuditLogger(t, logger)
			idp := newSAMLManualCertTestIdP(t)
			useSAMLTestAuthStores(t)
			router, service := newSAMLACSTestRouter(t, idp, false)

			requestID, token := startSAMLTestLogin(t, router, "", "")
			raw := idp.signedResponseXML(t, service, requestID, "alice", tc.edit)
			form := url.Values{"SAMLResponse": {base64.StdEncoding.EncodeToString(raw)}}
			rec := deliverSAMLTestResponse(t, router, form, token)
			if want := "/?saml=error&saml_error=" + tc.code; rec.Header().Get("Location") != want {
				t.Fatalf("location = %q, want %q", rec.Header().Get("Location"), want)
			}
			if _, ok := samlLoginRequests(service)[requestID]; !ok {
				t.Fatal("refused response spent the browser's AuthnRequest")
			}
			var details string
			for _, event := range logger.events {
				if event.EventType == "saml_login" {
					details = event.Details
				}
			}
			if want := "SAML response validation failed: " + tc.reason; details != want {
				t.Fatalf("audit details = %q, want %q", details, want)
			}

			requestID, token = startSAMLTestLogin(t, router, "", "")
			raw = idp.signedResponseXML(t, service, requestID, "alice", tc.edit)
			form.Set("SAMLResponse", base64.StdEncoding.EncodeToString(raw))
			_, _, err := service.ProcessResponse(samlTestACSRequest(service, form), sessionHash(token))
			if err == nil {
				t.Fatal("response was accepted")
			}
			if _, ok := samlLoginRequests(service)[requestID]; !ok {
				t.Fatal("refused ProcessResponse spent the browser's AuthnRequest")
			}
			if got := samlRefusalReason(err); got != tc.reason {
				t.Fatalf("reason = %q, want %q", got, tc.reason)
			}
			if strings.Contains(err.Error(), private) {
				t.Fatalf("the logged error quotes the response: %v", err)
			}
		})
	}
}

func TestSAMLRefusalReasonNeverQuotesTheResponse(t *testing.T) {
	const private = "alice@example.com"
	wrap := func(cause error) error {
		return fmt.Errorf("failed to validate saml response: %w", &saml.InvalidResponseError{PrivateErr: cause, Response: private})
	}
	for _, err := range []error{
		wrap(errors.New(private)),
		wrap(saml.ErrBadStatus{Status: private}),
		wrap(fmt.Errorf("%s: %w", private, saml.ErrExpired)),
		errors.New(private),
	} {
		if got := samlRefusalReason(err); got == "" || strings.Contains(got, private) {
			t.Errorf("samlRefusalReason(%v) = %q", err, got)
		}
	}
}

func TestOIDCExchangeErrorCode(t *testing.T) {
	refused := func(status int, code string) error {
		return fmt.Errorf("exchange: %w", &oauth2.RetrieveError{Response: &http.Response{StatusCode: status}, ErrorCode: code})
	}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"wrong secret", refused(http.StatusUnauthorized, "invalid_client"), "invalid_client"},
		{"wrong secret reported as a bad request", refused(http.StatusBadRequest, "invalid_client"), "invalid_client"},
		{"client not allowed this flow", refused(http.StatusBadRequest, "unauthorized_client"), "invalid_client"},
		{"401 without a code", refused(http.StatusUnauthorized, ""), "invalid_client"},
		{"used or expired code", refused(http.StatusBadRequest, "invalid_grant"), "exchange_failed"},
		{"provider fault", refused(http.StatusBadGateway, ""), "exchange_failed"},
		{"no answer", errors.New("dial tcp: connection refused"), "exchange_failed"},
	} {
		if got := oidcExchangeErrorCode(tc.err); got != tc.want {
			t.Errorf("%s: code = %q, want %q", tc.name, got, tc.want)
		}
	}
}
