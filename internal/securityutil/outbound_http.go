package securityutil

import (
	"context"
	"net/http"
	"net/url"
	"time"

	pubsec "github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
)

type RestrictedOutboundHTTPOptions = pubsec.RestrictedOutboundHTTPOptions

type LocalAddressOriginSet = pubsec.LocalAddressOriginSet

func ParseLocalAddressOrigins(raw string) (LocalAddressOriginSet, []error) {
	return pubsec.ParseLocalAddressOrigins(raw)
}

func ValidateOutboundFetchURL(ctx context.Context, raw string, opts RestrictedOutboundHTTPOptions) (*url.URL, error) {
	return pubsec.ValidateOutboundFetchURL(ctx, raw, opts)
}

func NewRestrictedOutboundHTTPClient(timeout time.Duration, opts RestrictedOutboundHTTPOptions) *http.Client {
	return pubsec.NewRestrictedOutboundHTTPClient(timeout, opts)
}
