package api

import (
	"context"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Metadata is uploaded by an administrator or fetched from the identity provider,
// and read again every time Pulse starts.
func FuzzSAMLProviderMetadata(f *testing.F) {
	f.Add(`<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="https://idp.example"><IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol"><KeyDescriptor use="signing"><KeyInfo xmlns="http://www.w3.org/2000/09/xmldsig#"><X509Data><X509Certificate>AAAA</X509Certificate></X509Data></KeyInfo></KeyDescriptor><SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="https://idp.example/sso"/></IDPSSODescriptor></EntityDescriptor>`)
	f.Add(`<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID=""></EntityDescriptor>`)
	f.Add(`<EntitiesDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata"><EntityDescriptor validUntil="9999999-01-01T00:00:00Z" cacheDuration="P999999999Y"/></EntitiesDescriptor>`)
	f.Fuzz(func(t *testing.T, metadata string) {
		service, err := NewSAMLService(context.Background(), "idp", &config.SAMLProviderConfig{IDPMetadataXML: metadata}, "https://pulse.example")
		if err != nil {
			return
		}
		_, _ = service.GetMetadata()
		service.GetIDPEntityID()
		_, _ = service.MakeAuthRequest("/", "browser")
		_, _ = service.MakeLogoutRequest("user", "1", "session")
	})
}
