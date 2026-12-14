package unifiedresources

import (
	"reflect"
	"testing"
)

func TestResourceCapabilitiesEqualParity(t *testing.T) {
	t.Parallel()
	capA := ResourceCapability{
		Name:                 "restart",
		Type:                 CapabilityTypeCommon,
		Description:          "Restart workload",
		MinimumApprovalLevel: ApprovalAdmin,
		AutoAuthorization:    AutoAuthorizeLowRisk,
		SupportsRollback:     true,
		Platform:             "proxmox",
		InternalHandler:      "pve.restart",
		Params: []CapabilityParam{{
			Name:         "force",
			Type:         "boolean",
			Required:     false,
			Enum:         []string{"true", "false"},
			Pattern:      "^(true|false)$",
			DefaultValue: false,
			IsSensitive:  false,
			Description:  "Force stop",
		}},
	}
	cloneCap := func() []ResourceCapability {
		p := capA.Params[0]
		p.Enum = append([]string(nil), capA.Params[0].Enum...)
		c := capA
		c.Params = []CapabilityParam{p}
		return []ResourceCapability{c}
	}

	pairs := []struct {
		name string
		a, b []ResourceCapability
	}{
		{"nil_nil", nil, nil},
		{"nil_empty", nil, []ResourceCapability{}},
		{"empty_empty", []ResourceCapability{}, []ResourceCapability{}},
		{"equal_full", []ResourceCapability{capA}, cloneCap()},
		{"diff_name", []ResourceCapability{capA}, func() []ResourceCapability { s := cloneCap(); s[0].Name = "stop"; return s }()},
		{"diff_internal_handler", []ResourceCapability{capA}, func() []ResourceCapability { s := cloneCap(); s[0].InternalHandler = "other"; return s }()},
		{"diff_rollback", []ResourceCapability{capA}, func() []ResourceCapability { s := cloneCap(); s[0].SupportsRollback = false; return s }()},
		{"diff_param_enum", []ResourceCapability{capA}, func() []ResourceCapability { s := cloneCap(); s[0].Params[0].Enum = []string{"true"}; return s }()},
		{"diff_default_value", []ResourceCapability{capA}, func() []ResourceCapability { s := cloneCap(); s[0].Params[0].DefaultValue = true; return s }()},
		{"nil_vs_empty_params", func() []ResourceCapability { s := cloneCap(); s[0].Params = nil; return s }(), func() []ResourceCapability { s := cloneCap(); s[0].Params = []CapabilityParam{}; return s }()},
	}

	for _, tc := range pairs {
		want := reflect.DeepEqual(tc.a, tc.b)
		got := resourceCapabilitiesEqual(tc.a, tc.b)
		if got != want {
			t.Fatalf("%s: resourceCapabilitiesEqual=%v, reflect.DeepEqual=%v", tc.name, got, want)
		}
	}
}

func TestProxmoxLifecycleChangedAndIncidentFastPath(t *testing.T) {
	t.Parallel()
	a := Resource{Proxmox: &ProxmoxData{ClusterName: "c1", LinkedAgentID: "a1", Lock: "", PendingUpdates: 0}}
	b := Resource{Proxmox: &ProxmoxData{ClusterName: "c1", LinkedAgentID: "a1", Lock: "", PendingUpdates: 0, NodeName: "different-ignored"}}
	if proxmoxLifecycleChanged(&a, &b) {
		t.Fatal("non-lifecycle Proxmox field triggered lifecycle change")
	}
	b.Proxmox.Lock = "backup"
	if !proxmoxLifecycleChanged(&a, &b) {
		t.Fatal("Lock change ignored")
	}
	if !proxmoxLifecycleChanged(&Resource{}, &a) {
		t.Fatal("nil vs non-nil Proxmox ignored")
	}

	i1 := Resource{Incidents: []ResourceIncident{{Provider: "pve", NativeID: "1", Code: "c1", Severity: "warning", Summary: " msg "}}}
	i2 := Resource{Incidents: []ResourceIncident{{Provider: " pve ", NativeID: "1", Code: "c1", Severity: "warning", Summary: "msg"}}}
	if resourceIncidentChanged(&i1, &i2) {
		t.Fatal("trimmed single incident should compare equal")
	}
	i2.Incidents[0].Severity = "critical"
	if !resourceIncidentChanged(&i1, &i2) {
		t.Fatal("severity change ignored")
	}
	if !resourceIncidentChanged(&Resource{}, &i1) {
		t.Fatal("0 vs 1 incident ignored")
	}

	m1 := Resource{Incidents: []ResourceIncident{{Provider: "p1", NativeID: "1"}, {Provider: "p2", NativeID: "2"}}}
	m2 := Resource{Incidents: []ResourceIncident{{Provider: "p2", NativeID: "2"}, {Provider: "p1", NativeID: "1"}}}
	if resourceIncidentChanged(&m1, &m2) {
		t.Fatal("reordered incidents should compare equal")
	}
}

func TestSortResourcesAndPtrsParity(t *testing.T) {
	t.Parallel()
	rows := []Resource{
		{ID: "id-3", Type: ResourceTypeVM, Name: " beta "},
		{ID: "id-1", Type: ResourceTypeAppContainer, Name: "alpha"},
		{ID: "id-2", Type: ResourceTypeVM, Name: "Alpha"},
		{ID: "id-0", Type: ResourceTypeVM, Name: "Alpha"},
	}
	ptrs := make([]*Resource, len(rows))
	copied := append([]Resource(nil), rows...)
	for i := range rows {
		ptrs[i] = &rows[i]
	}
	sortResourcesByName(copied)
	sortResourcePtrsByName(ptrs)
	for i := range copied {
		if ptrs[i].ID != copied[i].ID {
			t.Fatalf("order mismatch at %d: ptr=%s value=%s", i, ptrs[i].ID, copied[i].ID)
		}
	}
}
