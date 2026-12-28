package notifications

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

func TestPublicURLReadsStaySynchronizedWithSetPublicURL(t *testing.T) {
	nm := NewNotificationManager("https://pulse.example.com")
	nm.appriseExec = func(context.Context, []string, string) (int64, error) {
		return 0, nil
	}
	now := time.Now()
	alert := &alerts.Alert{
		ID:           "node-1-cpu",
		Type:         "cpu",
		Level:        alerts.AlertLevelWarning,
		ResourceID:   "node-1",
		ResourceName: "pve1",
		Node:         "pve1",
		Message:      "CPU high",
		StartTime:    now.Add(-time.Minute),
	}
	alertList := []*alerts.Alert{alert}

	var writerWG, readersWG sync.WaitGroup
	stop := make(chan struct{})
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		urls := []string{"https://pulse-a.example.com", "https://pulse-b.example.com"}
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				nm.SetPublicURL(urls[i%len(urls)])
			}
		}
	}()

	const iterations = 25
	appriseCfg := AppriseConfig{
		Enabled:        true,
		Mode:           AppriseModeCLI,
		Targets:        []string{"mailto://alerts@example.com"},
		TimeoutSeconds: 5,
	}
	emailCfg := EmailConfig{Enabled: true}
	webhookCfg := WebhookConfig{
		Name:    "test-webhook",
		URL:     "http://127.0.0.1:1/hook",
		Enabled: true,
		Service: "generic",
	}

	readersWG.Add(4)
	go func() {
		defer readersWG.Done()
		for range iterations {
			_ = nm.sendGroupedApprise(appriseCfg, alertList)
			_ = nm.sendResolvedApprise(appriseCfg, alertList, now)
		}
	}()
	go func() {
		defer readersWG.Done()
		for range iterations {
			_ = nm.sendAlertEmail(notificationDeliveryJob{
				Type:        "email",
				Event:       eventAlert,
				Alerts:      alertList,
				EmailConfig: &emailCfg,
			})
			_ = nm.sendAlertEmail(notificationDeliveryJob{
				Type:        "email",
				Event:       eventResolved,
				Alerts:      alertList,
				EmailConfig: &emailCfg,
				ResolvedAt:  now,
			})
			_ = nm.sendSingleEmailWithError(alert, emailCfg)
		}
	}()
	go func() {
		defer readersWG.Done()
		delivery := webhookDelivery{NotificationManager: nm}
		for range iterations {
			_ = delivery.sendGroupedWebhook(webhookCfg, alertList)
		}
	}()
	go func() {
		defer readersWG.Done()
		for range iterations {
			_, _, _ = nm.TestEnhancedWebhook(BuildEnhancedWebhookTestConfig(webhookCfg, "generic"))
			_ = nm.SendTestNotificationWithConfig("email", &emailCfg, nil)
		}
	}()

	readersWG.Wait()
	close(stop)
	writerWG.Wait()
}
