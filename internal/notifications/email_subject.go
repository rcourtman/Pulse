package notifications

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

const (
	emailSubjectComponentBytes = 48
	emailSubjectIdentityLimit  = 3
)

// Subject labels are hints, not replacements for the full identity in the body.
// Keep their byte budget independent of character width and do not let supplied
// names introduce header controls. Truncation never splits a UTF-8 character.
func emailSubjectLabel(value string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, value)), " ")
}

func boundEmailSubjectLabel(value string) string {
	if len(value) <= emailSubjectComponentBytes {
		return value
	}
	end := emailSubjectComponentBytes - len("…")
	for !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end] + "…"
}

type emailSubjectIdentity struct {
	resource, node, display string
}

func subjectIdentity(alert *alerts.Alert) emailSubjectIdentity {
	resource := emailSubjectLabel(alert.ResourceName)
	if resource == "" {
		resource = emailSubjectLabel(alert.ResourceID)
	}
	if resource == "" {
		resource = "Unknown resource"
	}
	node, display := emailSubjectLabel(alert.Node), emailSubjectLabel(alert.NodeDisplayName)
	if display == "" || display == node {
		display = node
	}
	if node == "" && display == "" && alerts.IsSystemAlert(alert) {
		// Pulse reports on itself here, so there is no host to call unknown.
		node, display = resource, resource
	}
	return emailSubjectIdentity{resource, node, display}
}

func (identity emailSubjectIdentity) label() string {
	if identity.resource == identity.node && identity.display == identity.node {
		return boundEmailSubjectLabel(identity.resource)
	}
	node := boundEmailSubjectLabel(identity.node)
	display := boundEmailSubjectLabel(identity.display)
	host := display
	if host == "" {
		host = "unknown host"
	} else if node != "" && identity.display != identity.node {
		// Keep the raw host alongside a renamed host: display names need not be
		// unique, and an alias must not hide the three-host case in #2635.
		host += " [" + node + "]"
	}
	return boundEmailSubjectLabel(identity.resource) + " (" + host + ")"
}

func emailSubjectIdentities(alertList []*alerts.Alert) string {
	// Deduplicate and sort full labels BEFORE bounding. Different long labels
	// must not disappear just because their shortened hints look alike.
	seen := make(map[emailSubjectIdentity]struct{}, len(alertList))
	identities := make([]emailSubjectIdentity, 0, len(alertList))
	for _, alert := range alertList {
		if alert == nil {
			continue
		}
		identity := subjectIdentity(alert)
		if _, exists := seen[identity]; exists {
			continue
		}
		seen[identity] = struct{}{}
		identities = append(identities, identity)
	}
	sort.Slice(identities, func(i, j int) bool {
		a, b := identities[i], identities[j]
		if a.resource != b.resource {
			return a.resource < b.resource
		}
		if a.node != b.node {
			return a.node < b.node
		}
		return a.display < b.display
	})
	labels := make([]string, 0, emailSubjectIdentityLimit+1)
	for i, identity := range identities {
		if i == emailSubjectIdentityLimit {
			labels = append(labels, fmt.Sprintf("+%d more", len(identities)-i))
			break
		}
		labels = append(labels, identity.label())
	}
	return strings.Join(labels, ", ")
}

func resolvedEmailSubjectWithBranding(alertList []*alerts.Alert, branding EmailBranding) string {
	normalized := NormalizeEmailBranding(branding)
	validAlerts := compactAlerts(alertList)
	if len(validAlerts) == 0 {
		return ""
	}
	primary, count := validAlerts[0], len(validAlerts)
	var prefix string
	if normalized.SubjectPrefix != "" {
		prefix = normalized.effectiveSubjectPrefix() + " Alert " + resolvedAlertVerb(primary)
		if count > 1 {
			prefix = fmt.Sprintf("%s Alerts %s (%d)", normalized.effectiveSubjectPrefix(), resolvedGroupVerb(alertList), count)
		}
	} else {
		prefix = "Pulse alert " + resolvedAlertVerb(primary)
		if count > 1 {
			prefix = fmt.Sprintf("Pulse alerts %s (%d)", resolvedGroupVerb(alertList), count)
		}
		if normalized.ClientName != "" {
			prefix = "[" + normalized.ClientName + "] " + prefix
		}
	}
	return prefix + ": " + emailSubjectIdentities(alertList)
}
