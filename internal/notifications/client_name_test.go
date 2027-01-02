package notifications

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

func clientNameAlerts(count int) []*alerts.Alert {
	list := make([]*alerts.Alert, 0, count)
	for _, name := range []string{"pve1", "docker01"}[:count] {
		list = append(list, &alerts.Alert{ID: name + "-mem", Type: "memory", Level: alerts.AlertLevelCritical,
			ResourceName: name, Node: name, Message: "Memory at 97%", Value: 97, Threshold: 85, StartTime: time.Now()})
	}
	return list
}

// One mailbox often receives every client's alerts, and clients reuse names
// such as pve1, so each message has to say whose machine it is about.
func TestAlertEmailsNameTheClient(t *testing.T) {
	branding := EmailBranding{ClientName: "Birch & Co"}
	for count := 1; count <= 2; count++ {
		list := clientNameAlerts(count)
		subject, html, text := EmailTemplateWithBranding(list, count == 1, "", branding)
		if !strings.HasPrefix(subject, "[Pulse Alert] [Birch & Co] ") {
			t.Errorf("%d firing: subject = %q", count, subject)
		}
		if !strings.Contains(html, "Pulse Monitoring · Birch &amp; Co") || !strings.Contains(text, "For: Birch & Co\n") {
			t.Errorf("%d firing: body does not name the client:\n%s", count, text)
		}

		_, html, text = resolvedContentWithBranding(list, time.Now(), "", branding)
		subject = resolvedEmailSubjectWithBranding(list, branding)
		if !strings.HasPrefix(subject, "[Birch & Co] Pulse alert") {
			t.Errorf("%d resolved: subject = %q", count, subject)
		}
		if !strings.Contains(html, "Pulse Monitoring · Birch &amp; Co") || !strings.Contains(text, "For: Birch & Co\n") {
			t.Errorf("%d resolved: body does not name the client:\n%s", count, text)
		}
	}
}

func TestAlertEmailSubjectDoesNotRepeatAClientInTheCustomPrefix(t *testing.T) {
	list := clientNameAlerts(1)
	subject, _, _ := EmailTemplateWithBranding(list, true, "", EmailBranding{SubjectPrefix: "[NOC: acme dental]", ClientName: "Acme Dental"})
	if strings.Count(strings.ToLower(subject), "acme dental") != 1 {
		t.Fatalf("subject = %q", subject)
	}
	subject, _, _ = EmailTemplateWithBranding(list, true, "", EmailBranding{SubjectPrefix: "[NOC]", ClientName: "Acme Dental"})
	if !strings.HasPrefix(subject, "[NOC] [Acme Dental] ") {
		t.Fatalf("subject = %q", subject)
	}
}

func TestAlertEmailsWithoutAClientAreUnchanged(t *testing.T) {
	subject, html, text := EmailTemplateWithBranding(clientNameAlerts(1), true, "", EmailBranding{})
	if !strings.HasPrefix(subject, "[Pulse Alert] Critical") || strings.Contains(html, " · </") || strings.Contains(text, "For:") {
		t.Fatalf("subject = %q\n%s", subject, text)
	}
}

func TestDefaultWebhookJSONNamesTheClient(t *testing.T) {
	bodies := make(chan map[string]any, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		bodies <- body
	}))
	defer server.Close()

	manager := NewNotificationManager("")
	defer manager.Stop()
	if err := manager.UpdateAllowedPrivateCIDRs("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	manager.SetTenantIdentityResolver(func() (string, string) { return "t-ACME", "Acme Dental" })
	hook := WebhookConfig{ID: "h", Name: "h", URL: server.URL, Enabled: true, Service: "generic", Method: http.MethodPost}
	delivery := webhookDelivery{NotificationManager: manager}
	if err := delivery.sendGroupedWebhook(hook, clientNameAlerts(1)); err != nil {
		t.Fatal(err)
	}
	if err := delivery.sendResolvedWebhook(hook, clientNameAlerts(1), time.Now()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		body := <-bodies
		tenant, _ := body["tenant"].(map[string]any)
		if tenant["id"] != "t-ACME" || tenant["name"] != "Acme Dental" {
			t.Fatalf("%v payload tenant = %v", body["event"], body["tenant"])
		}
	}
}
