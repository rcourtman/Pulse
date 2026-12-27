package securityutil

import pubsec "github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"

func SameHostWebSocketOrigin(origin string, requestHost string) bool {
	return pubsec.SameHostWebSocketOrigin(origin, requestHost)
}

func HTTPOriginForWebSocketBaseURLWithOptions(raw string, opts PulseURLValidationOptions) (string, error) {
	return pubsec.HTTPOriginForWebSocketBaseURLWithOptions(raw, opts)
}
