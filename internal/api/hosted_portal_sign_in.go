package api

import (
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rs/zerolog/log"
)

// hostedPortalSignInURL returns the portal a hosted workspace's people sign in
// through, or "" when the runtime can check a password itself. Signed-out
// browsers read it, so it is returned only when the workspace's own address,
// <client>.<portal host>, already names the portal's host.
func hostedPortalSignInURL(cfg *config.Config, hostedMode bool) string {
	if cfg == nil || !hostedMode || cfg.AuthUser != "" || cfg.AuthPass != "" {
		return ""
	}
	portal := hostedCloudPortalURL(cfg.ProTrialSignupURL)
	portalURL, err := url.Parse(portal)
	if err != nil || portalURL.Hostname() == "" {
		return ""
	}
	workspaceURL, err := url.Parse(strings.TrimSpace(cfg.PublicURL))
	if err != nil || !strings.HasSuffix(strings.ToLower(workspaceURL.Hostname()), "."+strings.ToLower(portalURL.Hostname())) {
		return ""
	}
	return portal
}

// wantsHTMLPage reports whether the request is a browser opening a page, as
// opposed to the app, an agent or an API client reading data.
func wantsHTMLPage(r *http.Request) bool {
	return r != nil && !strings.HasPrefix(r.URL.Path, "/api/") && acceptsHTML(r)
}

func acceptsHTML(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

// redirectFailedHandoff sends a browser that could not enter a workspace to the
// sign-in page, which explains the code and links to the portal. It reports
// false for callers that did not ask for a page, which keep the plain status.
func redirectFailedHandoff(w http.ResponseWriter, r *http.Request, code string) bool {
	if !acceptsHTML(r) || r.URL.Query().Get("format") == "json" {
		return false
	}
	http.Redirect(w, r, "/login?error="+code, http.StatusSeeOther)
	return true
}

var organizationSuspendedTemplate = template.Must(template.New("organization-suspended").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>
body{font:16px/1.5 system-ui,sans-serif;max-width:34rem;margin:15vh auto;padding:0 1rem;color:#1f2937}
a{color:#1d4ed8}
@media (prefers-color-scheme:dark){body{background:#111827;color:#e5e7eb}a{color:#93c5fd}}
h1{font-size:1.25rem}
</style></head><body>
<h1>{{.Title}}</h1>
<p>{{.Detail}}</p>
<p>{{.Next}}</p>
{{if .PortalURL}}<p><a href="{{.PortalURL}}">Back to the portal</a></p>{{end}}
</body></html>
`))

// writeOrganizationSuspendedPage answers a browser that opened a suspended
// organization, so it shows a page instead of the API's JSON error. The tenant
// middleware refuses before it knows who is asking, so the page names nobody.
func writeOrganizationSuspendedPage(w http.ResponseWriter, pendingDeletion, hostedMode bool, portalURL string) {
	noun := "organization"
	if hostedMode {
		noun = "client"
	}
	page := struct{ Title, Detail, Next, PortalURL string }{
		Title:     "This " + noun + " is suspended",
		Detail:    "Its data is kept, but nobody can open it and its agents can't report until the suspension is lifted.",
		Next:      "Ask whoever runs this Pulse service to lift it.",
		PortalURL: portalURL,
	}
	if pendingDeletion {
		page.Title = "This " + noun + " is waiting to be deleted"
		page.Detail = "Nobody can open it and its agents can't report."
		page.Next = "To keep it, ask whoever runs this Pulse service."
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// The security headers middleware has not run yet at this point.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.WriteHeader(http.StatusForbidden)
	if err := organizationSuspendedTemplate.Execute(w, page); err != nil {
		log.Error().Err(err).Msg("Could not render suspended organization page")
	}
}
