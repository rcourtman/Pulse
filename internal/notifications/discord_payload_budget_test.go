package notifications

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// discordLimitViolation reports the first way body breaks Discord's documented
// message limits, or "" when Discord would accept it. Discord answers any of
// these with HTTP 400 and drops the whole message.
func discordLimitViolation(body []byte) string {
	var message struct {
		Username string `json:"username"`
		Content  string `json:"content"`
		Embeds   []struct {
			Title       string  `json:"title"`
			Description string  `json:"description"`
			Timestamp   *string `json:"timestamp"`
			Footer      *struct {
				Text string `json:"text"`
			} `json:"footer"`
			Author *struct {
				Name string `json:"name"`
			} `json:"author"`
			Fields []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"fields"`
		} `json:"embeds"`
	}
	if err := json.Unmarshal(body, &message); err != nil {
		return "body is not JSON: " + err.Error()
	}
	count := utf8.RuneCountInString
	if count(message.Username) > discordUsernameLimit {
		return "username too long"
	}
	if count(message.Content) > discordContentLimit {
		return "content too long"
	}
	if len(message.Embeds) > discordEmbedsLimit {
		return "too many embeds"
	}
	total := 0
	for i, embed := range message.Embeds {
		if count(embed.Title) > discordEmbedTitleLimit {
			return fmt.Sprintf("embeds[%d].title too long", i)
		}
		if count(embed.Description) > discordEmbedDescriptionLimit {
			return fmt.Sprintf("embeds[%d].description too long (%d)", i, count(embed.Description))
		}
		if embed.Timestamp != nil {
			if *embed.Timestamp == "" || strings.TrimSpace(*embed.Timestamp) != *embed.Timestamp {
				return fmt.Sprintf("embeds[%d].timestamp blank or padded", i)
			}
			if _, err := time.Parse(time.RFC3339Nano, *embed.Timestamp); err != nil {
				return fmt.Sprintf("embeds[%d].timestamp invalid RFC3339: %q", i, *embed.Timestamp)
			}
		}
		total += count(embed.Title) + count(embed.Description)
		if embed.Footer != nil {
			if strings.TrimSpace(embed.Footer.Text) == "" || count(embed.Footer.Text) > discordFooterTextLimit {
				return fmt.Sprintf("embeds[%d].footer.text invalid", i)
			}
			total += count(embed.Footer.Text)
		}
		if embed.Author != nil {
			if strings.TrimSpace(embed.Author.Name) == "" || count(embed.Author.Name) > discordAuthorNameLimit {
				return fmt.Sprintf("embeds[%d].author.name invalid", i)
			}
			total += count(embed.Author.Name)
		}
		if len(embed.Fields) > discordEmbedFieldsLimit {
			return fmt.Sprintf("embeds[%d] has too many fields", i)
		}
		for j, field := range embed.Fields {
			if strings.TrimSpace(field.Name) == "" || count(field.Name) > discordFieldNameLimit {
				return fmt.Sprintf("embeds[%d].fields[%d].name invalid", i, j)
			}
			if strings.TrimSpace(field.Value) == "" || count(field.Value) > discordFieldValueLimit {
				return fmt.Sprintf("embeds[%d].fields[%d].value invalid (%q)", i, j, field.Name)
			}
			total += count(field.Name) + count(field.Value)
		}
	}
	if total > discordMessageEmbedTextLimit {
		return fmt.Sprintf("embed text totals %d", total)
	}
	return ""
}

type fakeDiscord struct {
	mu     sync.Mutex
	bodies [][]byte
}

func (d *fakeDiscord) handler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	d.mu.Lock()
	d.bodies = append(d.bodies, body)
	d.mu.Unlock()
	if violation := discordLimitViolation(body); violation != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, `{"embeds": ["0"], "violation": %q}`, violation)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *fakeDiscord) lastBody(t *testing.T) map[string]any {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.bodies) == 0 {
		t.Fatal("fake Discord received nothing")
	}
	var payload map[string]any
	if err := json.Unmarshal(d.bodies[len(d.bodies)-1], &payload); err != nil {
		t.Fatalf("decode delivered body: %v", err)
	}
	return payload
}

func newFakeDiscordManager(t *testing.T) (*NotificationManager, *fakeDiscord, WebhookConfig) {
	t.Helper()
	discord := &fakeDiscord{}
	server := newIPv4HTTPServer(t, http.HandlerFunc(discord.handler))
	t.Cleanup(server.Close)
	nm := NewNotificationManager("https://pulse.local")
	if err := nm.UpdateAllowedPrivateCIDRs("127.0.0.1"); err != nil {
		t.Fatalf("allow loopback: %v", err)
	}
	webhook := WebhookConfig{
		Name:    "discord-budget",
		URL:     server.URL + "/api/webhooks/123/token",
		Enabled: true,
		Service: "discord",
	}
	return nm, discord, webhook
}

func firstEmbed(t *testing.T, payload map[string]any) map[string]any {
	t.Helper()
	embeds, _ := payload["embeds"].([]any)
	if len(embeds) == 0 {
		t.Fatalf("payload has no embeds: %v", payload)
	}
	embed, _ := embeds[0].(map[string]any)
	return embed
}

func embedFieldNames(embed map[string]any) []string {
	fields, _ := embed["fields"].([]any)
	names := make([]string, 0, len(fields))
	for _, raw := range fields {
		field, _ := raw.(map[string]any)
		name, _ := field["name"].(string)
		names = append(names, name)
	}
	return names
}

// Pulse's own alerts (stalled monitoring, missed watchdog, failing
// notification delivery, metrics persistence) have no node. The built-in
// Discord template rendered their Node field as "", which Discord rejects, so
// these alerts never reached Discord at all.
func TestDiscordDeliversSystemAlertsWithoutANode(t *testing.T) {
	t.Parallel()
	systemAlert := &alerts.Alert{
		ID:           alerts.SystemAlertIDPrefix + alerts.DeadManMonitoringStalledAlertType,
		Type:         alerts.DeadManMonitoringStalledAlertType,
		Level:        alerts.AlertLevelCritical,
		ResourceName: alerts.SystemAlertResourceName,
		Message:      "Monitoring has not completed a cycle for 6 minutes",
		StartTime:    time.Now().Add(-6 * time.Minute),
	}

	t.Run("firing", func(t *testing.T) {
		nm, discord, webhook := newFakeDiscordManager(t)
		if err := nm.sendGroupedWebhook(webhook, []*alerts.Alert{systemAlert}); err != nil {
			t.Fatalf("Discord rejected the system alert: %v", err)
		}
		embed := firstEmbed(t, discord.lastBody(t))
		names := strings.Join(embedFieldNames(embed), ",")
		if strings.Contains(names, "Node") {
			t.Fatalf("empty Node field should be dropped, fields: %s", names)
		}
		if !strings.Contains(names, "Resource") || !strings.Contains(names, "Type") {
			t.Fatalf("populated fields must survive, fields: %s", names)
		}
		if embed["description"] != systemAlert.Message {
			t.Fatalf("description = %v, want the alert message", embed["description"])
		}
	})

	t.Run("resolved", func(t *testing.T) {
		nm, discord, webhook := newFakeDiscordManager(t)
		if err := nm.sendResolvedWebhook(webhook, []*alerts.Alert{systemAlert}, time.Now()); err != nil {
			t.Fatalf("Discord rejected the system alert recovery: %v", err)
		}
		embed := firstEmbed(t, discord.lastBody(t))
		if names := strings.Join(embedFieldNames(embed), ","); strings.Contains(names, "Node") {
			t.Fatalf("empty Node field should be dropped, fields: %s", names)
		}
	})
}

// A grouped Discord alert lists every member in the embed description, which
// overran Discord's 4,096 character description limit once enough alerts
// fired together (a node going down takes its guests with it).
func TestDiscordFitsLargeGroupedAlertsWithinEmbedLimits(t *testing.T) {
	t.Parallel()
	nm, discord, webhook := newFakeDiscordManager(t)
	batch := make([]*alerts.Alert, 0, 200)
	for i := 0; i < 200; i++ {
		batch = append(batch, &alerts.Alert{
			ID:           fmt.Sprintf("guest-%03d-cpu", i),
			Type:         "cpu",
			Level:        alerts.AlertLevelWarning,
			ResourceName: fmt.Sprintf("guest-%03d", i),
			Node:         "pve1",
			Message:      fmt.Sprintf("VM guest-%03d CPU at 97%% exceeds the 90%% threshold", i),
			Value:        97,
			Threshold:    90,
			StartTime:    time.Now().Add(-time.Minute),
		})
	}

	if err := nm.sendGroupedWebhook(webhook, batch); err != nil {
		t.Fatalf("Discord rejected the grouped alert: %v", err)
	}
	embed := firstEmbed(t, discord.lastBody(t))
	description, _ := embed["description"].(string)
	if !strings.Contains(description, "| 199 more alerts:") {
		t.Fatalf("description lost the alert count prefix: %.120q", description)
	}
	// Every alert is either listed by name or counted as not shown, so the
	// recipient can tell the message is partial and by how much.
	listed := strings.Count(description, "• guest-")
	var omitted int
	if _, err := fmt.Sscanf(description[strings.LastIndex(description, "… and "):], "… and %d more not shown", &omitted); err != nil {
		t.Fatalf("a shortened description must state how many alerts it left out: …%q", description[len(description)-60:])
	}
	if listed == 0 || listed+omitted != len(batch)-1 {
		t.Fatalf("listed %d + omitted %d must cover the %d other alerts", listed, omitted, len(batch)-1)
	}
	if got := strings.Join(embedFieldNames(embed), ","); got != "Resource,Node,Type,Value,Threshold,Duration" {
		t.Fatalf("description budget must not cost the fields, got %s", got)
	}
}

func TestDiscordGroupedRecoveryCountsWholeEntries(t *testing.T) {
	t.Parallel()
	nm, discord, webhook := newFakeDiscordManager(t)
	defer nm.Stop()
	batch := make([]*alerts.Alert, 48)
	for i := range batch {
		batch[i] = &alerts.Alert{
			ID:           fmt.Sprintf("agent-%03d", i),
			Type:         "cpu",
			Level:        alerts.AlertLevelCritical,
			ResourceName: fmt.Sprintf("batch-%03d-", i) + strings.Repeat("中文🔋_abc<&> ", 13) + "end",
			StartTime:    time.Now().Add(-time.Minute),
		}
	}
	for _, count := range []int{2, len(batch)} {
		if err := nm.sendResolvedWebhook(webhook, batch[:count], time.Now()); err != nil {
			t.Fatalf("Discord rejected %d recoveries: %v", count, err)
		}
		embed := firstEmbed(t, discord.lastBody(t))
		got, _ := embed["description"].(string)
		shown := strings.Count(got, "batch-")
		if shown == 0 || shown > count || (count == 2 && shown != 2) {
			t.Fatalf("listed %d of %d recoveries", shown, count)
		}
		var entries []string
		for _, alert := range batch[:shown] {
			entries = append(entries, resolvedAlertListEntry(alert))
		}
		if shown < count {
			entries = append(entries, fmt.Sprintf("… and %d more not shown", count-shown))
		}
		want := chatText(fmt.Sprintf("%d alerts resolved: %s", count, strings.Join(entries, "; ")))
		if got != want {
			text := []rune(got)
			t.Fatalf("%d recoveries must list whole names and count any omissions, got ending %q",
				count, string(text[max(0, len(text)-70):]))
		}
	}
}

func TestFitDiscordPayloadLeavesAcceptablePayloadsByteIdentical(t *testing.T) {
	t.Parallel()
	payloads := []string{
		`{"username":"Pulse Monitoring","embeds":[{"title":"Pulse Alert: Warning","description":"CPU <90%> & rising","fields":[{"name":"Node","value":"pve1","inline":true}],"color":15105570}]}`,
		`{"content":"plain text only"}`,
		`not json at all`,
		`["an","array"]`,
		`{"embeds":[{"fields":[{"name":"Count","value":3}]}],"big":12345678901234567890}`,
	}
	for _, payload := range payloads {
		if got := fitDiscordPayload([]byte(payload)); string(got) != payload {
			t.Errorf("payload changed:\n in: %s\nout: %s", payload, got)
		}
	}
}

func TestFitDiscordPayloadEnforcesEveryDocumentedLimit(t *testing.T) {
	t.Parallel()
	long := func(n int) string { return strings.Repeat("é", n) }
	fields := make([]map[string]any, 0, 30)
	for i := 0; i < 30; i++ {
		fields = append(fields, map[string]any{"name": fmt.Sprintf("F%d", i), "value": "v"})
	}
	fields[0] = map[string]any{"name": long(300), "value": long(2000)}
	fields[1] = map[string]any{"name": "Empty", "value": "  "}
	fields[2] = map[string]any{"name": "", "value": "orphan"}
	embeds := make([]map[string]any, 0, 12)
	for i := 0; i < 12; i++ {
		embeds = append(embeds, map[string]any{
			"title":       long(300),
			"description": long(5000),
			"footer":      map[string]any{"text": long(3000)},
			"author":      map[string]any{"name": long(300)},
			"fields":      fields,
		})
	}
	raw, err := json.Marshal(map[string]any{"username": long(120), "content": long(2500), "embeds": embeds})
	if err != nil {
		t.Fatal(err)
	}
	if discordLimitViolation(raw) == "" {
		t.Fatal("fixture should break Discord's limits before fitting")
	}

	fitted := fitDiscordPayload(raw)
	if violation := discordLimitViolation(fitted); violation != "" {
		t.Fatalf("fitted payload still rejected: %s", violation)
	}
	if !utf8.Valid(fitted) {
		t.Fatal("truncation split a UTF-8 sequence")
	}

	// Blank footer/author labels and blank/invalid timestamps must be removed,
	// while a whitespace-padded valid RFC3339 timestamp is trimmed.
	badEmbeds, _ := json.Marshal(map[string]any{
		"username": long(95),
		"embeds": []map[string]any{
			{
				"title":     "Alert",
				"timestamp": "",
				"footer":    map[string]any{"text": "   "},
				"author":    map[string]any{"name": ""},
			},
			{
				"title":     "Second",
				"timestamp": "not-a-timestamp",
				"footer":    map[string]any{},
			},
			{
				"title":     "Third",
				"timestamp": " 2026-12-19T19:00:00Z ",
			},
		},
	})
	fittedBad := fitDiscordPayload(badEmbeds)
	if violation := discordLimitViolation(fittedBad); violation != "" {
		t.Fatalf("fitted embed metadata still rejected: %s\nbody: %s", violation, fittedBad)
	}
	var decoded map[string]any
	if err := json.Unmarshal(fittedBad, &decoded); err != nil {
		t.Fatal(err)
	}
	third := decoded["embeds"].([]any)[2].(map[string]any)
	if third["timestamp"] != "2026-12-19T19:00:00Z" {
		t.Fatalf("padded valid timestamp = %#v, want trimmed RFC3339", third["timestamp"])
	}
}

// A Discord destination with a user-written template keeps its own layout;
// only payloads Discord would refuse are touched.
func TestDiscordCustomTemplateWithinLimitsIsDeliveredVerbatim(t *testing.T) {
	t.Parallel()
	nm, discord, webhook := newFakeDiscordManager(t)
	webhook.Template = `{"content": "{{.ResourceName | jsonString}} is {{.Level}}"}`
	alert := &alerts.Alert{
		ID:           "vm-100-cpu",
		Type:         "cpu",
		Level:        alerts.AlertLevelWarning,
		ResourceName: "web-01",
		StartTime:    time.Now(),
	}
	if err := nm.sendGroupedWebhook(webhook, []*alerts.Alert{alert}); err != nil {
		t.Fatalf("send: %v", err)
	}
	discord.mu.Lock()
	got := string(discord.bodies[len(discord.bodies)-1])
	discord.mu.Unlock()
	if got != `{"content": "web-01 is warning"}` {
		t.Fatalf("custom template body was rewritten: %s", got)
	}
}

func TestDiscordGroupedMessageCountsWhatItLeavesOut(t *testing.T) {
	t.Parallel()
	small := []string{"• b on pve1: hot", "• c on pve1: hot"}
	if got, want := discordGroupedMessage("a hot", 3, small), "a hot | 2 more alerts: • b on pve1: hot, • c on pve1: hot"; got != want {
		t.Fatalf("a group that fits must keep its existing text:\n got %q\nwant %q", got, want)
	}

	others := make([]string, 0, 499)
	for i := 1; i < 500; i++ {
		others = append(others, fmt.Sprintf("• guest-%03d on pve1: CPU at 97%% exceeds the 90%% threshold", i))
	}
	got := discordGroupedMessage("guest-000 hot", 500, others)
	if n := utf8.RuneCountInString(got); n > discordEmbedDescriptionLimit {
		t.Fatalf("description is %d characters", n)
	}
	listed := strings.Count(got, "• guest-")
	if !strings.HasSuffix(got, fmt.Sprintf(", … and %d more not shown", len(others)-listed)) || listed == 0 {
		t.Fatalf("omission note missing or wrong for %d listed: …%q", listed, got[len(got)-60:])
	}

	huge := discordGroupedMessage("x", 2, []string{strings.Repeat("y", 5000)})
	if !strings.HasSuffix(huge, "x | 1 more alert: … and 1 more not shown") {
		t.Fatalf("a line that cannot fit is counted, not cut: %q", huge)
	}
}
