package main

import (
	"bytes"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/require"
)

func TestSuspensionListOutput(t *testing.T) {
	since := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	list := &cloudcp.OrgSuspensionList{Organizations: []cloudcp.OrgSuspension{
		{TenantID: "t-1", OrgID: "t-1", DisplayName: "Active", Status: models.OrgStatusActive},
		{TenantID: "t-1", OrgID: "held", DisplayName: "Held\nstatus=active", Status: models.OrgStatusSuspended, SuspendedAt: &since, Reason: "unpaid"},
		{TenantID: "t-2", OrgID: "going", DisplayName: "Going", Status: models.OrgStatusPendingDeletion, SuspendedAt: &since},
	}}
	var out bytes.Buffer
	require.NoError(t, printOrgSuspensions(&out, list, false))
	require.NotContains(t, out.String(), `"Active"`)
	require.Contains(t, out.String(), `display_name="Held\nstatus=active"`)
	require.Contains(t, out.String(), "suspended_at=2026-12-01T09:00:00Z\nreason=\"unpaid\"\n")
	require.Contains(t, out.String(), "status=pending_deletion")
	require.Contains(t, out.String(), "organizations=3\nsuspended=1\npending_deletion=1\nproblems=0\n")

	out.Reset()
	list.Problems = []string{"tenant t-3: unreadable"}
	require.Error(t, printOrgSuspensions(&out, list, true), "an incomplete list must not look like success")
	require.Contains(t, out.String(), `"Active"`)
	require.Contains(t, out.String(), "t-3")
}
