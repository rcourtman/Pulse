package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

type gapProfiles struct {
	t       *testing.T
	mtp     *config.MultiTenantPersistence
	handler *ConfigProfileHandler
}

func newGapProfiles(t *testing.T) *gapProfiles {
	t.Helper()
	mtp := config.NewMultiTenantPersistence(t.TempDir())
	if _, err := mtp.GetPersistence("default"); err != nil {
		t.Fatal(err)
	}
	return &gapProfiles{t: t, mtp: mtp, handler: NewConfigProfileHandler(mtp)}
}

// call sends one request and decodes the answer into out when the status is as expected.
func (g *gapProfiles) call(method, path string, body, out any, want int) {
	g.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		g.t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	g.handler.ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewReader(data)))
	if rec.Code != want {
		g.t.Fatalf("%s %s = %d, want %d: %s", method, path, rec.Code, want, rec.Body)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			g.t.Fatal(err)
		}
	}
}

func (g *gapProfiles) create(name, level string) models.AgentProfile {
	g.t.Helper()
	var p models.AgentProfile
	g.call(http.MethodPost, "/", map[string]any{"name": name, "description": name + " v1", "config": map[string]any{"log_level": level}}, &p, http.StatusOK)
	return p
}

// assignments maps agent to profile as a restarted server reads them.
func (g *gapProfiles) assignments() map[string]string {
	g.t.Helper()
	g.handler = NewConfigProfileHandler(g.mtp)
	var list []models.AgentProfileAssignment
	g.call(http.MethodGet, "/assignments", nil, &list, http.StatusOK)
	out := map[string]string{}
	for _, a := range list {
		if _, dup := out[a.AgentID]; dup {
			g.t.Fatalf("agent %s has two profiles", a.AgentID)
		}
		out[a.AgentID] = a.ProfileID
	}
	return out
}

// Rolling a profile back must bring back that version's whole content as a new
// version, keep the one rolled away from, and leave other profiles alone.
func TestProfileRollbackRestoresChosenVersionAndKeepsHistory(t *testing.T) {
	g := newGapProfiles(t)
	other := g.create("other", "warn")
	profile := g.create("servers", "debug")
	g.call(http.MethodPut, "/"+profile.ID, map[string]any{"name": "servers 2", "description": "v2", "config": map[string]any{"log_level": "error"}}, nil, http.StatusOK)
	g.call(http.MethodPut, "/"+profile.ID, map[string]any{"name": "servers 3", "description": "v3", "config": map[string]any{"log_level": "info"}}, nil, http.StatusOK)

	g.call(http.MethodPost, "/"+profile.ID+"/rollback/9", nil, nil, http.StatusNotFound)
	g.call(http.MethodPost, "/"+profile.ID+"/rollback/1", nil, nil, http.StatusOK)

	g.handler = NewConfigProfileHandler(g.mtp)
	var got models.AgentProfile
	g.call(http.MethodGet, "/"+profile.ID, nil, &got, http.StatusOK)
	if got.Name != "servers" || got.Description != "servers v1" || got.Config["log_level"] != "debug" {
		t.Errorf("rolled back profile = %q %q %v, want version 1's content", got.Name, got.Description, got.Config)
	}
	if got.Version != 4 {
		t.Errorf("rolled back profile is version %d, want a new version 4 so agents pick it up", got.Version)
	}
	var versions []models.AgentProfileVersion
	g.call(http.MethodGet, "/"+profile.ID+"/versions", nil, &versions, http.StatusOK)
	levels := map[string]any{}
	for _, v := range versions {
		levels[strconv.Itoa(v.Version)] = v.Config["log_level"]
	}
	if want := map[string]any{"1": "debug", "2": "error", "3": "info", "4": "debug"}; !reflect.DeepEqual(levels, want) {
		t.Errorf("version history = %v, want %v", levels, want)
	}
	var untouched models.AgentProfile
	g.call(http.MethodGet, "/"+other.ID, nil, &untouched, http.StatusOK)
	if untouched.Name != "other" || untouched.Version != 1 || untouched.Config["log_level"] != "warn" {
		t.Errorf("rollback changed another profile: %+v", untouched)
	}
}

// Agents run what they are assigned: moving one replaces its profile, and
// deleting or unassigning must not take settings away from the other agents.
func TestProfileAssignmentChangesLeaveOtherAgentsAlone(t *testing.T) {
	g := newGapProfiles(t)
	a, b := g.create("a", "debug"), g.create("b", "warn")
	for agent, profile := range map[string]string{"one": a.ID, "two": a.ID, "three": b.ID, "four": b.ID} {
		g.call(http.MethodPost, "/assignments", map[string]any{"agent_id": agent, "profile_id": profile}, nil, http.StatusOK)
	}
	g.call(http.MethodPost, "/assignments", map[string]any{"agent_id": "two", "profile_id": b.ID}, nil, http.StatusOK)
	if got, want := g.assignments(), map[string]string{"one": a.ID, "two": b.ID, "three": b.ID, "four": b.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after moving agent two: %v, want %v", got, want)
	}
	g.call(http.MethodDelete, "/assignments/four", nil, nil, http.StatusNoContent)
	g.call(http.MethodDelete, "/"+a.ID, nil, nil, http.StatusOK)
	if got, want := g.assignments(), map[string]string{"two": b.ID, "three": b.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after unassigning four and deleting profile a: %v, want %v", got, want)
	}
	var left []models.AgentProfile
	g.call(http.MethodGet, "/", nil, &left, http.StatusOK)
	if len(left) != 1 || left[0].ID != b.ID {
		t.Errorf("profiles left = %+v, want only b", left)
	}
}

// Agents must never be handed an option value they would refuse: an invalid
// profile is rejected on create and on update, and the saved one stays.
func TestInvalidProfileIsNotSaved(t *testing.T) {
	g := newGapProfiles(t)
	profile := g.create("servers", "debug")
	bad := map[string]any{"name": "broken", "config": map[string]any{"interval": 5}}
	g.call(http.MethodPost, "/", bad, nil, http.StatusBadRequest)
	g.call(http.MethodPut, "/"+profile.ID, bad, nil, http.StatusBadRequest)

	g.handler = NewConfigProfileHandler(g.mtp)
	var saved []models.AgentProfile
	g.call(http.MethodGet, "/", nil, &saved, http.StatusOK)
	if len(saved) != 1 || saved[0].Name != "servers" || saved[0].Version != 1 || saved[0].Config["log_level"] != "debug" {
		t.Errorf("profiles after rejected saves = %+v, want the original only", saved)
	}
}
