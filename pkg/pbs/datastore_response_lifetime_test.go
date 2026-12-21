package pbs

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

type datastoreTestBody struct {
	io.Reader
	close func() error
}

func (b datastoreTestBody) Close() error { return b.close() }

func TestGetDatastoresClosesDetailBodiesBeforeNextRequest(t *testing.T) {
	const prefix = "/api2/json/admin/datastore"
	const sizes = `{"data":{"total":100,"used":40,"avail":60}}`
	const empty = `{"data":[]}`
	readErr := errors.New("fixture read interrupted before EOF")
	closeErr := errors.New("fixture close diagnostic")
	type reply struct {
		path, json string
		readErr    error
		closeErr   error
	}
	replies := []reply{
		{path: prefix, json: `{"data":[{"store":"rrd"},{"store":"gc"},{"store":"status-unread"},{"store":"gc-unread"}]}`},
		{path: prefix + "/rrd/rrd", json: `{"data":[{"time":1,"dedup_factor":2}]}`},
		{path: prefix + "/rrd/status", json: sizes, closeErr: closeErr},
		{path: prefix + "/gc/rrd", readErr: readErr},
		{path: prefix + "/gc/status", json: sizes},
		{path: prefix + "/gc/gc", json: `{"data":{"index-data-bytes":90,"disk-bytes":30}}`},
		{path: prefix + "/status-unread/rrd", json: empty},
		{path: prefix + "/status-unread/status", readErr: readErr},
		{path: prefix + "/gc-unread/rrd", json: empty},
		{path: prefix + "/gc-unread/status", json: sizes},
		{path: prefix + "/gc-unread/gc", readErr: readErr},
	}

	var next, open, peakOpen int
	closeCounts := make([]int, len(replies))
	client := &Client{baseURL: "https://pbs.example.test/api2/json"}
	client.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		i := next
		if i >= len(replies) {
			t.Fatalf("unexpected detail request %q after fixture exhausted", req.URL.Path)
		}
		next++
		r := replies[i]
		if req.Method != http.MethodGet || req.URL.Path != r.path {
			t.Fatalf("request %d: got %s %q, want GET %q", i, req.Method, req.URL.Path, r.path)
		}
		open++
		peakOpen = max(peakOpen, open)

		var reader io.Reader = strings.NewReader(r.json)
		if r.readErr != nil {
			reader = iotest.ErrReader(r.readErr)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body: datastoreTestBody{Reader: reader, close: func() error {
				closeCounts[i]++
				open--
				return r.closeErr
			}},
		}, nil
	})}

	got, err := client.GetDatastores(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []Datastore{
		{Store: "rrd", Total: 100, Used: 40, Avail: 60, Status: "available", DeduplicationFactor: 2},
		{Store: "gc", Total: 100, Used: 40, Avail: 60, Status: "available", DeduplicationFactor: 3},
		{Store: "status-unread", Status: "unavailable", Error: "Failed to read status: fixture read interrupted before EOF"},
		{Store: "gc-unread", Total: 100, Used: 40, Avail: 60, Status: "available"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("datastore readings changed: got %+v, want %+v", got, want)
	}
	if next != len(replies) || open != 0 {
		t.Errorf("fixture requests = %d/%d, bodies still open at return = %d", next, len(replies), open)
	}
	for i, count := range closeCounts {
		if count != 1 {
			t.Errorf("%s closed %d times, want one", replies[i].path, count)
		}
	}
	t.Logf("requests=%d peak_unclosed_bodies=%d final_unclosed_bodies=%d", next, peakOpen, open)
	if peakOpen != 1 {
		t.Errorf("held %d response bodies at once; a completed or failed read should close before requesting the next detail", peakOpen)
	}
}
