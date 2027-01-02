package unifiedresources

import "testing"

// Labels are written by whoever starts the container.
func FuzzProxyLabels(f *testing.F) {
	f.Add("traefik.http.routers.web.rule", "Host(`a.example`) && !(PathPrefix(`/x`) || HostRegexp(`{sub:[a-z]{1,3}}.b.example`))", "traefik.http.services.web.loadbalancer.server.port", "80", true)
	f.Add("traefik.tcp.routers.db.rule", "HostSNI(\"db\\u002eexample\")", "traefik.tcp.routers.db.tls", "true", false)
	f.Add("caddy", "a.example, https://b.example:8443 [::1]:80", "caddy.reverse_proxy", "{{upstreams 80}}", true)
	f.Add("caddy_1", "(snippet)", "caddy_1.import", "snippet", false)
	f.Fuzz(func(t *testing.T, k1, v1, k2, v2 string, flag bool) {
		labels := map[string]string{k1: v1, k2: v2}
		extractTraefikHosts(labels, "web", "project", "web", flag)
		extractCaddyHosts(labels, []string{"web"}, []string{"172.17.0.2"}, flag)
	})
}
