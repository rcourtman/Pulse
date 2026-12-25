package api

import (
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
)

var errSSOIssuerNeedsSecret = errors.New("Changing the issuer URL requires entering the client secret again. Nothing was saved.")

// ssoIssuerAddress normalizes an issuer URL for comparison, so case, a default
// port or a trailing slash is not an address change. The path stays part of
// the address because one host can serve several tenants or realms.
func ssoIssuerAddress(raw string) string {
	raw = strings.TrimSpace(raw)
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return raw
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = securityutil.LowerASCII(parsed.Host)
	if (parsed.Scheme == "https" && parsed.Port() == "443") || (parsed.Scheme == "http" && parsed.Port() == "80") {
		parsed.Host = strings.TrimSuffix(parsed.Host, ":"+parsed.Port())
	}
	return strings.TrimRight(parsed.String(), "/")
}

// mergeSSOProviderUpdate applies the existing omission/blank-secret rules to
// the provider being replaced in the serialized save. Both inputs are private
// copies; copy an inherited protocol block before changing its presence marker
// so the lifecycle comparison keeps the exact previous provider as well.
func mergeSSOProviderUpdate(data []byte, updated, existing *config.SSOProvider) error {
	if err := preserveUnrepresentedSSOFields(data, updated, existing); err != nil {
		return err
	}
	if updated.Type != existing.Type {
		return nil
	}
	if updated.Type == config.SSOProviderTypeOIDC && updated.OIDC == nil && existing.OIDC != nil {
		oidc := *existing.OIDC
		updated.OIDC = &oidc
	}
	if updated.Type == config.SSOProviderTypeSAML && updated.SAML == nil && existing.SAML != nil {
		saml := *existing.SAML
		updated.SAML = &saml
	}
	// Visible policy fields retain PUT replacement/clear semantics, even if
	// empty. Only unrepresented fields and the existing blank OIDC secret
	// contract keep the latest value; explicit replacements still win.
	if updated.Type == config.SSOProviderTypeOIDC && updated.OIDC != nil && existing.OIDC != nil {
		if updated.OIDC.ClientSecret == "" && (existing.OIDC.ClientSecretSet || existing.OIDC.ClientSecret != "") {
			// The saved secret is only for the issuer it was entered for.
			// Otherwise a caller who cannot read it could have it sent to a
			// server of their choice. Clearing the issuer sends it nowhere.
			if issuer := ssoIssuerAddress(updated.OIDC.IssuerURL); existing.OIDC.ClientSecret != "" && issuer != "" &&
				issuer != ssoIssuerAddress(existing.OIDC.IssuerURL) {
				return errSSOIssuerNeedsSecret
			}
			updated.OIDC.ClientSecret = existing.OIDC.ClientSecret
			updated.OIDC.ClientSecretSet = true
		} else if updated.OIDC.ClientSecret != "" {
			updated.OIDC.ClientSecretSet = true
		}
	}
	return nil
}

// preserveUnrepresentedSSOFields keeps only settings absent from the provider
// detail/editor model. Visible fields retain PUT replacement/clear semantics;
// client secrets retain their separate blank-means-keep rule. Never expose
// advanced settings (in particular signing keys) merely to round-trip an edit.
func preserveUnrepresentedSSOFields(data []byte, updated, existing *config.SSOProvider) error {
	if updated.Type != existing.Type {
		return nil
	}
	var fields struct {
		OIDC map[string]json.RawMessage `json:"oidc"`
		SAML map[string]json.RawMessage `json:"saml"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	// Match encoding/json aliases, including escaped names and Unicode folds.
	// The admission decoder already rejects competing aliases before this point.
	present := func(fields map[string]json.RawMessage, name string) bool {
		for key := range fields {
			if strings.EqualFold(key, name) {
				return true
			}
		}
		return false
	}
	if updated.Type == config.SSOProviderTypeOIDC && updated.OIDC != nil && existing.OIDC != nil {
		u, e := updated.OIDC, existing.OIDC
		if !present(fields.OIDC, "usernameClaim") {
			u.UsernameClaim = e.UsernameClaim
		}
		if !present(fields.OIDC, "emailClaim") {
			u.EmailClaim = e.EmailClaim
		}
		if !present(fields.OIDC, "caBundle") {
			u.CABundle = e.CABundle
		}
	}
	if updated.Type == config.SSOProviderTypeSAML && updated.SAML != nil && existing.SAML != nil {
		u, e := updated.SAML, existing.SAML
		if !present(fields.SAML, "idpSloUrl") {
			u.IDPSLOURL = e.IDPSLOURL
		}
		if !present(fields.SAML, "idpCertFile") {
			u.IDPCertFile = e.IDPCertFile
		}
		if !present(fields.SAML, "idpIssuer") {
			u.IDPIssuer = e.IDPIssuer
		}
		if !present(fields.SAML, "spAcsPath") {
			u.SPACSPath = e.SPACSPath
		}
		if !present(fields.SAML, "spMetadataPath") {
			u.SPMetadataPath = e.SPMetadataPath
		}
		if !present(fields.SAML, "spCertificate") {
			u.SPCertificate = e.SPCertificate
		}
		if !present(fields.SAML, "spPrivateKey") {
			u.SPPrivateKey = e.SPPrivateKey
		}
		if !present(fields.SAML, "spCertFile") {
			u.SPCertFile = e.SPCertFile
		}
		if !present(fields.SAML, "spKeyFile") {
			u.SPKeyFile = e.SPKeyFile
		}
		if !present(fields.SAML, "wantAssertionsSigned") {
			u.WantAssertionsSigned = e.WantAssertionsSigned
		}
		if !present(fields.SAML, "allowUnencrypted") {
			u.AllowUnencrypted = e.AllowUnencrypted
		}
		if !present(fields.SAML, "firstNameAttr") {
			u.FirstNameAttr = e.FirstNameAttr
		}
		if !present(fields.SAML, "lastNameAttr") {
			u.LastNameAttr = e.LastNameAttr
		}
		if !present(fields.SAML, "nameIdFormat") {
			u.NameIDFormat = e.NameIDFormat
		}
		if !present(fields.SAML, "forceAuthn") {
			u.ForceAuthn = e.ForceAuthn
		}
		if !present(fields.SAML, "relayStateTemplate") {
			u.RelayStateTemplate = e.RelayStateTemplate
		}
	}
	return nil
}

// ssoPresentationOnlyUpdate compares the entire effective provider except its
// four presentation fields. New protocol or policy fields therefore require
// initialization by default. Lifecycle changes never reuse an enabled service.
func ssoPresentationOnlyUpdate(existing, updated config.SSOProvider) bool {
	if existing.Type != updated.Type || !existing.Enabled || !updated.Enabled {
		return false
	}
	switch existing.Type {
	case config.SSOProviderTypeOIDC:
		if existing.OIDC == nil || updated.OIDC == nil {
			return false
		}
	case config.SSOProviderTypeSAML:
		if existing.SAML == nil || updated.SAML == nil {
			return false
		}
	default:
		return false
	}
	normalize := func(p config.SSOProvider) config.SSOProvider {
		p.Name, p.DisplayName, p.IconURL, p.Priority = "", "", "", 0
		// Empty API collections and omitted persisted collections are the same
		// policy. Work on copies so comparison cannot mutate either snapshot.
		if len(p.AllowedGroups) == 0 {
			p.AllowedGroups = nil
		}
		if len(p.AllowedDomains) == 0 {
			p.AllowedDomains = nil
		}
		if len(p.AllowedEmails) == 0 {
			p.AllowedEmails = nil
		}
		if len(p.GroupRoleMappings) == 0 {
			p.GroupRoleMappings = nil
		}
		if p.OIDC != nil {
			oidc := *p.OIDC
			// This response marker is not a credential. The actual secret,
			// merged before comparison, remains significant.
			oidc.ClientSecretSet = oidc.ClientSecret != ""
			if len(oidc.Scopes) == 0 {
				oidc.Scopes = nil
			}
			p.OIDC = &oidc
		}
		return p
	}
	return reflect.DeepEqual(normalize(existing), normalize(updated))
}
