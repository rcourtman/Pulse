package resourceapi

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestResourceListLeavesOutOnlyTheResourceItCannotEncode(t *testing.T) {
	bad := math.NaN()
	response := EmptyResourcesResponse()
	response.Data = []unified.Resource{
		{ID: "healthy-1"},
		{ID: "broken", Temperature: &bad},
		{ID: "healthy-2"},
	}
	recorder := httptest.NewRecorder()
	writeResourceList(recorder, response)

	var got struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &got) != nil {
		t.Fatalf("status %d, %d bytes", recorder.Code, recorder.Body.Len())
	}
	if len(got.Data) != 2 || got.Data[0].ID != "healthy-1" || got.Data[1].ID != "healthy-2" {
		t.Fatalf("resources = %+v, want both healthy ones", got.Data)
	}
}

func TestSingleResourceThatCannotBeEncodedIsAnError(t *testing.T) {
	bad := math.Inf(1)
	recorder := httptest.NewRecorder()
	writeResourceJSON(recorder, unified.Resource{ID: "broken", Temperature: &bad})
	if recorder.Code != http.StatusInternalServerError || recorder.Body.Len() == 0 {
		t.Fatalf("status %d with %d bytes, want an explained 500", recorder.Code, recorder.Body.Len())
	}
}

type closedConnection struct{ http.ResponseWriter }

func (closedConnection) Write([]byte) (int, error) { return 0, errors.New("connection closed") }

func TestAClientThatStopsReadingIsNotAnEncodingError(t *testing.T) {
	if err := encodeResources(closedConnection{httptest.NewRecorder()}, unified.Resource{ID: "healthy"}); err != nil {
		t.Fatalf("err = %v, want none", err)
	}
}

func TestPaginateBoundsPastTheLastPage(t *testing.T) {
	for _, page := range []int{4, math.MaxInt/50 + 2, math.MaxInt} {
		if start, end, meta := paginateBounds(120, page, 50); start != 120 || end != 120 || meta.TotalPages != 3 {
			t.Errorf("page %d = [%d:%d] of %d pages, want an empty page past 3", page, start, end, meta.TotalPages)
		}
	}
	for page, want := range map[int][2]int{1: {0, 50}, 3: {100, 120}} {
		if start, end, _ := paginateBounds(120, page, 50); start != want[0] || end != want[1] {
			t.Errorf("page %d = [%d:%d], want %v", page, start, end, want)
		}
	}
}
