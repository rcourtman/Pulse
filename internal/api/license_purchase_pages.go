package api

import (
	"html/template"
	"net/http"
	"strings"

	"github.com/rs/zerolog/log"
)

type purchaseFormField struct {
	Name  string
	Value string
}

type licensePurchasePage struct {
	Nonce       string
	Title       string
	Message     string
	ActionLabel string
	ActionPath  string
	Fields      []purchaseFormField
	Event       string
	Result      string
}

// Both the POST bridge and the return page run under the install's production
// CSP. Keep their executable content static and render the per-request nonce
// on each block. The form and link also work with scripting disabled.
var licensePurchaseTemplate = template.Must(template.New("license-purchase").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>{{.Title}}</title>
  <style nonce="{{.Nonce}}">
    :root { color-scheme: light dark; font: 1rem/1.5 system-ui, sans-serif; }
    main { max-width: 32rem; margin: 12vh auto; padding: 0 1rem; overflow-wrap: anywhere; }
    h1 { font-size: 1.5rem; line-height: 1.25; }
    a, button { display: inline-block; border: 0; border-radius: .5rem; padding: .65rem 1rem;
      font: inherit; text-decoration: none; color: white; background: #1d4ed8; cursor: pointer; }
    a:hover, button:hover { background: #1e40af; }
  </style>
</head>
<body>
<main>
  <h1>{{.Title}}</h1>
  <p id="purchase-status" role="status">{{.Message}}</p>
  {{if .Fields}}
  <form id="purchase-activation-continue-form" method="POST" action="{{.ActionPath}}">
    {{range .Fields}}<input type="hidden" name="{{.Name}}" value="{{.Value}}">
    {{end}}<button type="submit">{{.ActionLabel}}</button>
  </form>
  {{else}}
  <a id="purchase-return" href="{{.ActionPath}}">{{.ActionLabel}}</a>
  {{end}}
</main>
<script nonce="{{.Nonce}}">
(function () {
  {{if .Fields}}
  const form = document.getElementById('purchase-activation-continue-form');
  form.submit();
  {{else}}
  const redirectPath = document.getElementById('purchase-return').getAttribute('href');
  // A cross-origin checkout can sever the opener. Also leave an original
  // tab alone if the customer has since moved on from Plans.
  try {
    if (window.opener && !window.opener.closed &&
        window.opener.location.origin === window.location.origin &&
        ['/settings/system/billing/plan', '/settings/pulse-intelligence/billing/plan']
          .includes(window.opener.location.pathname.replace(/\/$/, ''))) {
      window.opener.postMessage({type: {{.Event}}, redirectPath, result: {{.Result}}}, window.location.origin);
      window.opener.location.assign(redirectPath);
      document.getElementById('purchase-status').textContent = 'Plans reopened in the original tab. You can close this tab.';
      window.close();
      return;
    }
  } catch (_) {
    // The original tab is no longer available to this window.
  }
  window.location.replace(redirectPath);
  {{end}}
}());
</script>
</body>
</html>`))

func writeLicensePurchasePage(w http.ResponseWriter, r *http.Request, status int, page licensePurchasePage) {
	page.Nonce = CSPNonceFromContext(r.Context())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	if err := licensePurchaseTemplate.Execute(w, page); err != nil {
		log.Error().Err(err).Msg("Could not render license purchase page")
	}
}

func writeLicensePurchaseActivationFailurePage(w http.ResponseWriter, r *http.Request, status int, feature, result, message string) {
	if strings.TrimSpace(message) == "" {
		message = "Purchase activation could not be completed."
	}
	if result == selfHostedBillingPurchaseExpired {
		message += " Check your receipt before starting another checkout. If you paid, open Plans to enter or retrieve your license key."
	}
	writeLicensePurchasePage(w, r, max(status, http.StatusBadRequest), licensePurchasePage{
		Title:       "Plan activation needs attention",
		Message:     strings.TrimSpace(message),
		ActionLabel: "Open Plans",
		ActionPath:  licensePurchaseActivationRedirectPath(feature, result),
		Event:       "pulse-license-purchase-return",
		Result:      strings.TrimSpace(result),
	})
}

func writeLicensePurchaseStartFailurePage(w http.ResponseWriter, r *http.Request, status int, feature, message string) {
	if strings.TrimSpace(message) == "" {
		message = "Pulse could not open Pulse Account right now."
	}
	writeLicensePurchasePage(w, r, max(status, http.StatusBadRequest), licensePurchasePage{
		Title:       "Pulse Account unavailable",
		Message:     strings.TrimSpace(message),
		ActionLabel: "Return to Plans",
		ActionPath:  licensePurchaseActivationRedirectPath(feature, selfHostedBillingPurchaseUnavailable),
		Event:       "pulse-license-purchase-start-unavailable",
		Result:      selfHostedBillingPurchaseUnavailable,
	})
}

func writeLicensePurchaseActivationSuccessPage(w http.ResponseWriter, r *http.Request, feature string) {
	writeLicensePurchasePage(w, r, http.StatusOK, licensePurchasePage{
		Title:       "Plan activated",
		Message:     "Open Plans to see your license and any remaining setup steps.",
		ActionLabel: "Return to Plans",
		ActionPath:  licensePurchaseActivationRedirectPath(feature, selfHostedBillingPurchaseActivated),
		Event:       "pulse-license-purchase-activated",
		Result:      selfHostedBillingPurchaseActivated,
	})
}

func writeLicensePurchaseActivationContinuePage(w http.ResponseWriter, r *http.Request, sessionID, portalHandoffID, feature, returnToken string) {
	fields := []purchaseFormField{
		{licensePurchaseSessionIDField, sessionID},
		{licensePurchaseReturnTokenField, returnToken},
	}
	if strings.TrimSpace(feature) != "" {
		fields = append(fields, purchaseFormField{"feature", feature})
	}
	if strings.TrimSpace(portalHandoffID) != "" {
		fields = append(fields, purchaseFormField{pulseAccountPortalHandoffIDField, strings.TrimSpace(portalHandoffID)})
	}
	writeLicensePurchasePage(w, r, http.StatusOK, licensePurchasePage{
		Title:       "Finalizing plan upgrade",
		Message:     "If this page stays open, continue to apply your purchase to this install.",
		ActionLabel: "Continue to Plans",
		ActionPath:  licensePurchaseActivationPath,
		Fields:      fields,
	})
}
