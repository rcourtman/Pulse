package notifications

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

func TestCustomWebhookTemplatesAreBounded(t *testing.T) {
	data := WebhookPayloadData{Message: "disk full", Value: 91.5, ResourceName: strings.Repeat("a", 60)}
	november := time.Date(2026, time.November, 11, 11, 11, 11, 0, time.UTC)
	data.Alerts = []*alerts.Alert{{StartTime: november}}
	type refusal struct{ source, reason string }
	check := func(t *testing.T, tc refusal) {
		t.Parallel()
		done := make(chan [2]error, 1)
		go func() {
			_, bodyErr := (&NotificationManager{}).generatePayloadFromTemplateWithService(tc.source, data, "ntfy")
			_, urlErr := renderWebhookURL("https://hooks.example.test/"+tc.source, data)
			done <- [2]error{bodyErr, urlErr}
		}()
		select {
		case errs := <-done:
			for _, err := range errs {
				if err == nil || !strings.Contains(fullErrorText(err), tc.reason) {
					t.Fatalf("got %v, want a %q refusal", err, tc.reason)
				}
			}
		case <-time.After(time.Minute):
			t.Fatal("template render did not stop")
		}
	}
	// Loops that print nothing run until the time or step limit. Under the race
	// detector that is always the time limit, so a shorter one proves the same.
	t.Run("silent loops", func(t *testing.T) {
		productLimit := maxWebhookTemplateTime
		if productLimit != 5*time.Second {
			t.Fatalf("a custom template may run for %s, want 5s", productLimit)
		}
		maxWebhookTemplateTime = 250 * time.Millisecond
		t.Cleanup(func() { maxWebhookTemplateTime = productLimit })
		for name, tc := range map[string]refusal{
			"prints nothing":     {`{{range 1000000000000}}{{end}}`, "too many times"},
			"loop over variable": {`{{$n := 1000000000000}}{{range $i := $n}}{{end}}`, "too many times"},
			"nested loops":       {`{{range 90000}}{{range 90000}}{{range 90000}}{{end}}{{end}}{{end}}`, "too many times"},
			"loop in a branch":   {`{{if .Message}}{{with .Message}}{{range 1000000000000}}{{continue}}{{end}}{{end}}{{end}}`, "too many times"},
			"loop in an else":    {`{{range 0}}{{else}}{{range 1000000000000}}{{end}}{{end}}`, "too many times"},
			"costly comparisons": {`{{$x := .Message}}{{range 16}}{{$x = print $x $x}}{{end}}{{$y := print $x ""}}{{range 1000000}}` + strings.Repeat("{{if eq $x $y}}{{end}}", 50) + `{{end}}`, "too many times"},
		} {
			t.Run(name, func(t *testing.T) { check(t, tc) })
		}
	})
	for name, tc := range map[string]refusal{
		"prints forever":        {`{{$x := printf "%99999s" .Message}}{{range 1000000000}}{{$x}}{{end}}`, "larger than 1 MiB"},
		"branching recursion":   {`{{define "a"}}{{if .}}{{template "a" (slice . 1)}}{{template "a" (slice . 1)}}{{end}}{{end}}{{template "a" .ResourceName}}`, "calls itself"},
		"recursion by turns":    {`{{define "a"}}{{template "b" .}}{{end}}{{define "b"}}{{if .}}{{else}}{{template "a" .}}{{end}}{{end}}{{template "a" .}}`, "calls itself"},
		"variable that doubles": {`{{$x := .Message}}{{range 60}}{{$x = print $x $x}}{{end}}`, "too much text"},
		"printf that doubles":   {`{{$x := .Message}}{{range 60}}{{$x = printf "%[1]s%[1]s" $x}}{{end}}`, "too much text"},
		"many wide arguments":   {`{{$x := printf "%999999s" "a"}}{{$y := print ` + strings.Repeat("$x ", 100) + `}}`, "too much text"},
		"wide padding":          {`{{$x := printf "` + strings.Repeat("%999999[1]d", 200) + `" 1}}`, "too much text"},
		"layout that doubles":   {`{{$x := "1"}}{{range 60}}{{$x = (index $.Alerts 0).StartTime.Format $x}}{{end}}`, "too much text"},
		"piped layout":          {`{{$x := "1"}}{{range 60}}{{$x = $x | (index $.Alerts 0).StartTime.Format}}{{end}}`, "too much text"},
		"bytes that grow":       {`{{$t := (index .Alerts 0).StartTime}}{{$b := $t.MarshalJSON}}{{range 1000}}{{$b = $t.AppendFormat $b "2006"}}{{end}}`, "cannot use"},
		"padding argument":      {`{{$x := printf "` + strings.Repeat("%[1]*[1]d", 200) + `" 999999}}`, "too much text"},
		"padding by duration":   {`{{$t := (index .Alerts 0).StartTime}}{{$x := printf "` + strings.Repeat("%[1]*[1]d", 200) + `" (($t.Add 999999).Sub $t)}}`, "too much text"},
		"padding a list":        {`{{$x := printf "%999999v" .Alerts}}{{$x = printf "%99999d" (index .Alerts 0)}}`, "too much text"},
		"huge number in full":   {`{{$f := "%[1]f"}}{{range 17}}{{$f = print $f $f}}{{end}}{{$x := printf $f 1e308}}`, "too much text"},
	} {
		t.Run(name, func(t *testing.T) { check(t, tc) })
	}
}

// The step limit must stop a loop on its own, however fast the machine: here
// the time limit is out of reach and each pass runs a mebibyte of source.
func TestCustomWebhookTemplateStepsAreBounded(t *testing.T) {
	source := `{{range 1000000}}{{if false}}` + strings.Repeat("x", 1<<20) + `{{end}}{{end}}`
	tmpl, err := parseCustomWebhookTemplateWithin("webhook", source, slowMachineTime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := executeWebhookTemplate(tmpl, WebhookPayloadData{}); !errors.Is(err, errWebhookTemplateTooCostly) {
		t.Fatalf("got %v, want %v", err, errWebhookTemplateTooCostly)
	}
}

func fullErrorText(err error) string {
	var text strings.Builder
	for err != nil {
		text.WriteString(err.Error())
		unwrapper, ok := err.(interface{ Unwrap() error })
		if !ok {
			break
		}
		err = unwrapper.Unwrap()
	}
	return text.String()
}

func TestCustomWebhookTemplateLimitsLeaveOrdinaryTemplatesAlone(t *testing.T) {
	data := WebhookPayloadData{Message: `a "quoted" message`, Level: "warning", Value: 91.5}
	for i := range 1000 {
		data.Alerts = append(data.Alerts, &alerts.Alert{ID: fmt.Sprint(i), ResourceName: "vm"})
	}
	source := `{{define "row"}}{{printf "%5.1f" .Value}}{{end -}}
{"n":{{len .Alerts}},"m":"{{.Message | jsonString}}","l":"{{.Level | upper | title}}{{print "-" 1 2}}","v":"{{template "row" .}}","ids":[{{range $i, $a := .Alerts}}{{if $i}},{{end}}"{{$a.ID}}"{{end}}]}`
	body, err := (&NotificationManager{}).generatePayloadFromTemplateWithService(source, data, "generic")
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"n":1000,"m":"a \"quoted\" message","l":"Warning-1 2","v":" 91.5","ids":["0","1",`; !strings.HasPrefix(string(body), want) {
		t.Fatalf("unexpected body: %.200s", body)
	}
}

// slowMachineTime keeps tests of the size limits off the clock. A busy test
// machine with the race detector can need more than maxWebhookTemplateTime.
const slowMachineTime = 2 * time.Minute

func TestCustomWebhookTemplateLimitsAllowCommonShapes(t *testing.T) {
	data := WebhookPayloadData{Message: "disk full"}
	start := time.Date(2026, time.November, 5, 9, 7, 0, 0, time.UTC)
	for i := range 500 {
		data.Alerts = append(data.Alerts, &alerts.Alert{ID: fmt.Sprint(i), Node: "pve", StartTime: start})
	}
	for source, want := range map[string]string{
		`{{printf "chat_id=-1001234567890&text=%s" .Message}}`:                                      "chat_id=-1001234567890&text=disk full",
		`{{printf "{\"color\": 15158332, \"t\": \"%s\"}" .Message}}`:                                "{\"color\": 15158332, \"t\": \"disk full\"}",
		`{{range .Alerts}}{{$l := printf "https://pve.lan:8006/%s" .ID}}{{end}}ok`:                  "ok",
		`{{range $a := .Alerts}}{{range $.Alerts}}{{if eq .ID $a.ID}}x{{end}}{{end}}{{end}}`:        strings.Repeat("x", 500),
		`{{$a := index .Alerts 0}}{{$a.StartTime.Format "2006-01-02 15:04"}}`:                       "2026-11-05 09:07",
		`{{$f := "15:04"}}{{with index .Alerts 0}}{{$f | .StartTime.Format | printf "%s!"}}{{end}}`: "09:07!",
		`{{(index .Alerts 0).StartTime.UTC.Format "Jan 2"}}`:                                        "Nov 5",
	} {
		tmpl, err := parseCustomWebhookTemplateWithin("webhook", source, slowMachineTime)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := executeWebhookTemplate(tmpl, data); err != nil || string(got) != want {
			t.Errorf("%s: got %.80q, %v", source, got, err)
		}
	}
}

// Grouping alerts takes a loop inside a loop, and a large outage has many.
func TestCustomWebhookTemplateLimitsAllowGroupingInALargeOutage(t *testing.T) {
	data := WebhookPayloadData{CustomFields: map[string]interface{}{"MarshalTeam": "ops"}}
	for i := range 500 {
		data.Alerts = append(data.Alerts, &alerts.Alert{
			ID: fmt.Sprint(i), Node: fmt.Sprintf("pve%d", i%10), ResourceName: "vm", Type: "cpu", Value: 91.25, Message: "CPU is high",
		})
	}
	source := `{{.CustomFields.MarshalTeam}}{{range $a := .Alerts}}{{$new := true}}` +
		`{{range $.Alerts}}{{if eq .ID $a.ID}}{{break}}{{end}}{{if eq .Node $a.Node}}{{$new = false}}{{end}}{{end}}{{if $new}}` +
		`
{{$a.Node}}:{{range $b := $.Alerts}}{{if eq $b.Node $a.Node}} {{$b.ResourceName}}/{{$b.Type}} {{printf "%.1f" $b.Value}} {{$b.Message}};{{end}}{{end}}{{end}}{{end}}`
	tmpl, err := parseCustomWebhookTemplateWithin("webhook", source, slowMachineTime)
	if err != nil {
		t.Fatal(err)
	}
	got, err := executeWebhookTemplate(tmpl, data)
	if err != nil {
		t.Fatal(err)
	}
	if lines, count := strings.Count(string(got), "\n"), strings.Count(string(got), "vm/cpu 91.2 "); lines != 10 || count != 500 {
		t.Fatalf("got %d groups and %d alerts, want 10 and 500", lines, count)
	}
}

// Each function must have a shape limitFuncs knows; it panics otherwise.
func TestWebhookTemplateFunctionsAreLimited(t *testing.T) {
	budget := &webhookTemplateBudget{text: maxWebhookTemplateText, steps: maxWebhookTemplateSteps}
	if got, want := len(budget.limitFuncs(templateFuncMap())), len(templateFuncMap())+4; got != want {
		t.Fatalf("limited %d functions, want %d", got, want)
	}
	if _, err := parseCustomWebhookTemplate("webhook", `{{templateStep -100}}`); err == nil {
		t.Fatal("a template could reach the budget function")
	}
}
