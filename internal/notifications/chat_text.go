package notifications

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Alert text carries names chosen on the monitored machine, such as a hostname
// or a mount point. Chat services read some characters in message text as
// commands, so a name could notify a whole channel or show a link whose text
// hides where it goes. These functions make such text plain. The built-in
// templates apply them to monitored values only, never to the mention the user
// configured or to Pulse's own link.

var slackTextReplacer = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// slackText escapes the three characters Slack reserves in mrkdwn text. Slack
// shows them as typed. plain_text objects must not use it.
func slackText(s string) string {
	return slackTextReplacer.Replace(s)
}

var slackGroupMention = regexp.MustCompile(`(^|[\s,])@(channel|here|everyone)\b`)

// slackMention turns "@channel", as the Mention field suggests it, into the
// form that notifies. In a webhook message Slack shows the plain one as text.
func slackMention(mention string) string {
	return slackGroupMention.ReplaceAllString(mention, "$1<!$2>")
}

const zeroWidthSpace = "\u200b"

// chatText does the same for Discord, Mattermost and Teams, which read Markdown.
// It puts an invisible space inside a link, an HTML tag or a mention, which
// stops all three on every client. Any other text is returned unchanged.
func chatText(s string) string {
	if !strings.ContainsAny(s, "]<@") {
		return s
	}
	runes := []rune(s)
	var b strings.Builder
	previous := ' '
	for i, r := range runes {
		b.WriteRune(r)
		next := ' '
		if i+1 < len(runes) {
			next = runes[i+1]
		}
		switch r {
		case ']':
			// "]:" defines a link target, but "[fe80::1]:8006" is an address.
			port := next == ':' && i+2 < len(runes) && runes[i+2] >= '0' && runes[i+2] <= '9'
			if next == '(' || next == '[' || (next == ':' && !port) {
				b.WriteString(zeroWidthSpace)
			}
		case '<':
			if unicode.IsLetter(next) || strings.ContainsRune("@#!/&:", next) {
				b.WriteString(zeroWidthSpace)
			}
		case '@':
			// root@pam and mail addresses do not mention anyone.
			if !unicode.IsLetter(previous) && !unicode.IsDigit(previous) {
				b.WriteString(zeroWidthSpace)
			}
		}
		previous = r
	}
	return b.String()
}

// tableText keeps a value inside its cell of a Markdown table, which ends at a
// line break or a pipe.
func tableText(s string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "|", `\|`)
}

// chatTextSize is the length of text once the template has passed it through chatText.
func chatTextSize(s string) int { return utf8.RuneCountInString(chatText(s)) }
