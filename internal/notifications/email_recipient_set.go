package notifications

import (
	"net/mail"
	"slices"
	"strings"
)

// emailRecipientSet records partial SMTP acceptance within one destination
// generation. Positions refer to the sorted, distinct mailboxes offered to
// the relay, so reordering the saved list cannot change their meaning.
// An empty set of restrictions preserves full delivery and older receipts.
type emailRecipientSet string

func mailboxPositions(recipients []string) map[string]int {
	keys := make([]string, len(recipients))
	for i, recipient := range recipients {
		keys[i] = strings.ToLower(recipient)
	}
	slices.Sort(keys)
	positions := make(map[string]int, len(keys))
	for i, key := range keys {
		positions[key] = i
	}
	return positions
}

func acceptedMailboxes(recipients, refused []string) emailRecipientSet {
	positions := mailboxPositions(recipients)
	mask := []byte(strings.Repeat("1", len(recipients)))
	for _, recipient := range refused {
		mask[positions[strings.ToLower(recipient)]] = '0'
	}
	return emailRecipientSet(mask)
}

// A reminder can reach mailboxes that missed the first message.
// The absence of an earlier receipt is distinct from full delivery.
func (set emailRecipientSet) including(previous emailRecipientSet, found bool) emailRecipientSet {
	if !found || set == previous {
		return set
	}
	if set == "" || previous == "" {
		return ""
	}
	if len(set) != len(previous) || !set.valid() || !previous.valid() {
		return "invalid" // Refuse to send if the two lists cannot be reconciled.
	}
	union := []byte(set)
	for i := range union {
		if previous[i] == '1' {
			union[i] = '1'
		}
	}
	if !slices.Contains(union, byte('0')) {
		return ""
	}
	return emailRecipientSet(union)
}

func (set emailRecipientSet) valid() bool {
	return strings.ContainsRune(string(set), '1') && strings.Trim(string(set), "01") == ""
}

// Apply once to the parsed list shared by the envelope and the To header.
func (set emailRecipientSet) selectRecipients(recipients []*mail.Address) ([]*mail.Address, error) {
	if set == "" {
		return recipients, nil
	}
	if len(set) != len(recipients) || !set.valid() {
		return nil, FailfWithClass(NotificationFailureConfiguration, "cannot match recovery recipients to the original email")
	}
	positions := mailboxPositions(envelopeRecipients(recipients))
	return slices.DeleteFunc(recipients, func(addr *mail.Address) bool {
		return set[positions[strings.ToLower(addr.Address)]] != '1'
	}), nil
}
