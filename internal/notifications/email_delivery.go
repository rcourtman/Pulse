package notifications

import (
	"errors"
	"fmt"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rs/zerolog/log"
)

// alertListThreadID returns the incident thread ID when the email covers
// exactly one alert. Grouped emails don't thread: firing and resolved
// batches rarely contain the same alert set, so a group-level reference
// would attach messages to the wrong thread more often than the right one.
func alertListThreadID(alertList []*alerts.Alert) string {
	if len(alertList) != 1 || alertList[0] == nil {
		return ""
	}
	return alertThreadMessageID(alertList[0].ID, alertList[0].StartTime)
}

// EmailRecipientsRefusedCode distinguishes partial acceptance from a
// rejected message in destination tests and delivery rehearsals.
const EmailRecipientsRefusedCode = "some_recipients_refused"

// someEmailRecipientsRefused requires acceptance of the completed message.
// A refused address alone does not establish delivery to anyone.
func someEmailRecipientsRefused(err error) bool {
	_, partial := partialEmailReceipt(err)
	return partial
}

func partialEmailReceipt(err error) (emailRecipientSet, bool) {
	var refused *EmailRecipientsRefusedError
	if errors.As(err, &refused) {
		return refused.accepted, true
	}
	return "", false
}

func (n *NotificationManager) sendAlertEmail(job notificationDeliveryJob) error {
	if job.EmailConfig == nil {
		return FailfWithClass(NotificationFailureConfiguration, "missing email config")
	}
	if len(job.Alerts) == 0 {
		return FailfWithClass(NotificationFailureConfiguration, "no alerts to send")
	}
	branding := job.EmailConfig.Branding()
	_, branding.ClientName = n.TenantIdentity()
	branding = NormalizeEmailBranding(branding)
	publicURL := n.linkBase()
	var subject, htmlBody, textBody string
	if job.Event == eventResolved {
		subject, htmlBody, textBody = resolvedContentWithBranding(job.Alerts, job.ResolvedAt, publicURL, branding)
		if subject == "" && textBody == "" {
			return FailfWithClass(NotificationFailureConfiguration, "failed to build resolved email content")
		}
		job.Alerts = compactAlerts(job.Alerts)
		subject = resolvedEmailSubjectWithBranding(job.Alerts, branding)
	} else {
		job.Alerts = compactAlerts(job.Alerts)
		if len(job.Alerts) == 0 {
			return FailfWithClass(NotificationFailureConfiguration, "no alerts to send")
		}
		subject, htmlBody, textBody = EmailTemplateWithBranding(job.Alerts, len(job.Alerts) == 1, publicURL, branding)
	}
	return n.sendHTMLEmailForJob(job, subject, htmlBody, textBody)
}

func (n *NotificationManager) sendTestEmail(alert *alerts.Alert, config EmailConfig) error {
	return n.sendAlertEmail(notificationDeliveryJob{
		Type:        "email",
		Event:       eventAlert,
		Alerts:      []*alerts.Alert{alert},
		EmailConfig: &config,
		manualTest:  true,
	})
}

func effectiveEmailRecipients(config EmailConfig) []string {
	recipients := config.To
	if len(recipients) == 0 && config.From != "" {
		recipients = []string{config.From}
	}
	return recipients
}

func emailProviderConfigFor(config EmailConfig, recipients []string, maxRetries, retryDelay int) EmailProviderConfig {
	emailCfg := copyEmailConfig(config)
	emailCfg.To = append([]string(nil), recipients...)
	return EmailProviderConfig{
		EmailConfig:   emailCfg,
		Provider:      config.Provider,
		MaxRetries:    maxRetries,
		RetryDelay:    retryDelay,
		RateLimit:     effectiveEmailRateLimit(config.RateLimit),
		StartTLS:      config.StartTLS,
		SkipTLSVerify: false,
		AuthRequired:  config.Username != "" && config.Password != "",
	}
}

func newEmailDeliveryManager(config EmailConfig, recipients []string) *EnhancedEmailManager {
	return NewEnhancedEmailManager(emailProviderConfigFor(config, recipients, 2, 3))
}

func emailDeliveryTransportMatches(manager *EnhancedEmailManager, config EmailConfig) bool {
	if manager == nil {
		return false
	}
	persisted := manager.config.EmailConfig
	persistedProvider := manager.config.Provider
	if persistedProvider == "" {
		persistedProvider = persisted.Provider
	}
	return persisted.SMTPHost == config.SMTPHost &&
		persisted.SMTPPort == config.SMTPPort &&
		persisted.Username == config.Username &&
		persisted.Password == config.Password &&
		persisted.TLS == config.TLS &&
		persisted.StartTLS == config.StartTLS &&
		persistedProvider == config.Provider
}

func (n *NotificationManager) emailDeliveryManager(config EmailConfig) (*EnhancedEmailManager, []string) {
	recipients := effectiveEmailRecipients(config)

	n.mu.RLock()
	manager := n.emailManager
	retryDelayOverride := n.testEmailRetryDelay
	n.mu.RUnlock()

	var delivery *EnhancedEmailManager
	if manager == nil || !emailDeliveryTransportMatches(manager, config) {
		delivery = newEmailDeliveryManager(config, recipients)
	} else {
		// Concurrent queue workers and reports may share an SMTP transport while
		// carrying different admitted envelopes. Keep the cached manager immutable:
		// otherwise preparing one delivery changes another delivery's recipients,
		// sender and rate policy while it is being sent or waiting to retry.
		deliveryConfig := emailProviderConfigFor(config, recipients, manager.config.MaxRetries, manager.config.RetryDelay)
		deliveryConfig.ReplyTo = manager.config.ReplyTo
		delivery = NewEnhancedEmailManager(deliveryConfig)
		// Isolating envelopes must not give every delivery a fresh rate budget.
		delivery.rateLimit = manager.rateLimit
	}
	if retryDelayOverride != nil {
		delivery.config.RetryDelay = *retryDelayOverride
	}
	return delivery, recipients
}

// sendHTMLEmailWithError sends an HTML email with multipart content and returns any error
func (n *NotificationManager) sendHTMLEmailWithError(subject, htmlBody, textBody string, config EmailConfig) error {
	return n.sendHTMLEmailForJob(notificationDeliveryJob{Type: "email", EmailConfig: &config}, subject, htmlBody, textBody)
}

func (n *NotificationManager) sendHTMLEmailForJob(job notificationDeliveryJob, subject, htmlBody, textBody string) error {
	config := normalizeEmailConfig(*job.EmailConfig)

	if len(config.To) == 0 && config.From != "" {
		log.Info().
			Str("from", config.From).
			Msg("using From address as recipient since To is empty")
	}

	manager, recipients := n.emailDeliveryManager(config)
	// The queue schedules retries for live alerts. A manual test returns
	// the first verdict and waits for the user to try again. Neither can
	// change the retry policy or rate window of another send.
	// A firing can also have a restricted envelope if the server hung
	// up after refusing an address on an earlier attempt.
	manager.recoveryRecipients = job.emailRecipients
	manager.queuedMessageKey = job.queuedMessageKey()
	if manager.queued() || job.manualTest {
		manager.config.MaxRetries = 0
	}

	log.Info().
		Str("smtp", fmt.Sprintf("%s:%d", config.SMTPHost, config.SMTPPort)).
		Str("from", config.From).
		Int("configuredRecipients", len(recipients)).
		Bool("hasAuth", manager.config.AuthRequired).
		Bool("startTLS", manager.config.StartTLS).
		Msg("attempting to send email via SMTP with enhanced support")

	err := manager.SendEmailThreaded(subject, htmlBody, textBody, alertListThreadID(job.Alerts))

	if err != nil {
		if someEmailRecipientsRefused(err) {
			log.Warn().Msg("mail server accepted the message for only some recipients")
			return err
		}
		if errors.As(err, new(*webhookRateHold)) {
			return err
		}
		log.Error().
			Err(err).
			Str("smtp", fmt.Sprintf("%s:%d", config.SMTPHost, config.SMTPPort)).
			Msg("failed to send email notification")
		if manager.queued() {
			return err
		}
		return fmt.Errorf("failed to send email: %w", err)
	}

	return nil
}
