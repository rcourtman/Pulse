package api

import (
	"errors"
	"strings"

	"github.com/crewjam/saml"
)

const samlMissingSubjectReason = "the assertion has no NameID"

// errSAMLMissingSubject marks a verified SAML assertion whose Subject omits a
// usable NameID. crewjam/saml v0.6.5 allows assertions without a NameID
// (SAML Core §2.4.1), whereas Pulse requires a stable NameID principal.
var errSAMLMissingSubject = errors.New(samlMissingSubjectReason)

// samlRefusalReasons names each check a SAML response can fail. The order
// matters: an error can carry several kinds, and the first match is reported.
var samlRefusalReasons = []struct {
	kind   error
	reason string
}{
	{saml.ErrAssertionReplayed, "the assertion was already used"},
	{saml.ErrUntrustedCertificate, "the signing certificate is not one saved for this identity provider"},
	{saml.ErrCertificateNotValidNow, "the signing certificate has expired or is not valid yet"},
	{saml.ErrInvalidSignature, "the signature is missing or does not verify"},
	{saml.ErrDecryptionFailed, "the assertion could not be decrypted"},
	{saml.ErrExpired, "the response has expired; compare the clocks on both servers"},
	{saml.ErrNotYetValid, "the response is not valid yet; compare the clocks on both servers"},
	{saml.ErrIssuerMismatch, "the issuer is not the saved identity provider"},
	{saml.ErrDestinationMismatch, "the response was addressed to a different ACS URL"},
	{saml.ErrAudienceMismatch, "the audience is not this Pulse server's entity ID"},
	{saml.ErrRequestIDMismatch, "the response does not answer a login started by Pulse"},
	{saml.ErrAuthnContextMismatch, "the authentication context is not the requested one"},
	{saml.ErrArtifactResolution, "the SAML artifact could not be resolved"},
	{saml.ErrMissingElement, "a required part of the response is missing"},
	{saml.ErrMalformedMessage, "the response is malformed"},
	{saml.ErrUnsupported, "the response uses a feature Pulse does not support"},
}

// samlRefusalReason says why a SAML response was refused, for the server log
// and the audit log. crewjam hides the cause behind "Authentication failed",
// and the cause's own text can quote the response, which holds personal data
// and is written by whoever posted it. So only fixed sentences are returned.
func samlRefusalReason(err error) string {
	cause := samlRefusalCause(err)
	if isSAMLMissingSubject(err) {
		return samlMissingSubjectReason
	}
	for _, known := range samlRefusalReasons {
		if errors.Is(cause, known.kind) {
			return known.reason
		}
	}
	var status saml.ErrBadStatus
	if errors.As(cause, &status) {
		return "the identity provider reported that sign-in failed"
	}
	return "the response did not pass validation"
}

// isSAMLMissingSubject reports whether the assertion was refused for naming no
// user. Pulse enforces a non-blank NameID with errSAMLMissingSubject; the
// crewjam wording match stays as a fallback when crewjam refuses a missing Subject.
func isSAMLMissingSubject(err error) bool {
	cause := samlRefusalCause(err)
	if errors.Is(cause, errSAMLMissingSubject) {
		return true
	}
	return errors.Is(cause, saml.ErrMissingElement) &&
		(strings.Contains(cause.Error(), "assertion Subject has no BaseID, NameID or EncryptedID") ||
			strings.Contains(cause.Error(), "assertion has no Subject"))
}

func samlRefusalCause(err error) error {
	var invalid *saml.InvalidResponseError
	if errors.As(err, &invalid) && invalid.PrivateErr != nil {
		return invalid.PrivateErr
	}
	return err
}
