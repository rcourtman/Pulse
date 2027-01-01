package truenas

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Most alerts, such as a failed cloud sync, arrive with an empty source. Their
// node is always the controller, which is not what raised them.
func TestRPCAlertWithoutASourceIsNotNamedAfterTheController(t *testing.T) {
	const alertList = `[
		{"uuid":"a-1","source":"","klass":"CloudSyncTaskFailed","args":{"name":"offsite"},"node":"Controller A","key":"1","datetime":{"$date":1660727945477},"last_occurrence":{"$date":1660727945477},"dismissed":false,"mail":null,"text":"Cloud sync task \"%(name)s\" failed.","id":"a-1","level":"ERROR","formatted":"Cloud sync task \"offsite\" failed.","one_shot":true},
		{"uuid":"a-2","source":"ReportingDb","klass":"ReportingDb","args":{},"node":"Controller A","key":"null","datetime":{"$date":1625827858961},"last_occurrence":{"$date":1625827858961},"dismissed":false,"mail":null,"text":"","id":"a-2","level":"WARNING","formatted":"Reporting database is large.","one_shot":false}
	]`
	fixture := newProtocolFixture(t, func(_ int, request trueNASRPCRequest) protocolFixtureReply {
		switch request.Method {
		case "auth.login_with_api_key":
			return protocolFixtureReply{result: true}
		case "alert.list":
			return protocolFixtureReply{result: json.RawMessage(alertList)}
		default:
			t.Errorf("unexpected rpc method %q", request.Method)
			return protocolFixtureReply{close: true}
		}
	}, nil)
	client := protocolFixtureClient(t, fixture.server.URL, ClientConfig{APIKey: "readonly-key"})
	alerts, err := client.GetAlerts(context.Background())
	if err != nil {
		t.Fatalf("GetAlerts() error = %v", err)
	}
	if len(alerts) != 2 || alerts[0].Source != "" || alerts[1].Source != "ReportingDb" {
		t.Fatalf("unexpected alert sources: %+v", alerts)
	}

	records := truenasRecordsFromSnapshot(&FixtureSnapshot{System: SystemInfo{Hostname: "nas", Healthy: true}, Alerts: alerts}, "conn", nil)
	var codes []string
	for _, incident := range records[0].Resource.Incidents {
		codes = append(codes, incident.Code)
	}
	if got := strings.Join(codes, ","); got != "truenas_alert,truenas_reportingdb" {
		t.Fatalf("incident codes = %q", got)
	}
	if records[0].Resource.Status != unifiedresources.StatusWarning {
		t.Fatalf("a failed cloud sync must show on the system, status = %q", records[0].Resource.Status)
	}
}
