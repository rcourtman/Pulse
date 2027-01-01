package notifications

import (
	"slices"
	"strings"
	"sync"
	"text/template"
)

// The key set is fixed by the shipped catalog, never by submitted templates,
// URLs, credentials or rendered alert data. Parse each stock source on first
// use; installations using only one service need not parse the others.
var builtInWebhookPayloadParsers = sync.OnceValue(newBuiltInWebhookPayloadParsers)

func newBuiltInWebhookPayloadParsers() map[string]func() (*template.Template, error) {
	parsers := make(map[string]func() (*template.Template, error))
	for _, provider := range GetWebhookTemplates() {
		for _, source := range []string{provider.PayloadTemplate, provider.ResolvedPayloadTemplate} {
			if source != "" {
				parsers[source] = sync.OnceValues(func() (*template.Template, error) {
					return template.New("webhook").Funcs(templateFuncMap()).Parse(source)
				})
			}
		}
	}
	return parsers
}

// Returned stock templates are immutable: callers only Execute with their own
// data and writer, which text/template permits concurrently. Exact source
// matching also lets saved copies of a stock template reuse its parse tree.
// Every other source remains request-local, including malformed templates, and
// is limited: it can be rendered once.
func webhookPayloadTemplate(source string) (*template.Template, error) {
	if parse, ok := builtInWebhookPayloadParsers()[source]; ok {
		return parse()
	}
	return parseCustomWebhookTemplate("webhook", source)
}

// ValidateWebhookTemplate reports whether a custom payload template can be
// parsed. One that cannot would fail every alert it is meant to send.
func ValidateWebhookTemplate(source string) error {
	if strings.TrimSpace(source) == "" {
		return nil
	}
	_, err := webhookPayloadTemplate(source)
	return err
}

// IsWebhookService reports whether name is a service Pulse has a template for.
func IsWebhookService(name string) bool {
	return slices.ContainsFunc(GetWebhookTemplates(), func(tmpl WebhookTemplate) bool {
		return tmpl.Service == name
	})
}
