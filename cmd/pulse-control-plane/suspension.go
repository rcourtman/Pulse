package main

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/cloudcp"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
	"github.com/spf13/cobra"
)

func newSuspensionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "suspension",
		Short: "List, set and lift suspensions of organizations inside hosted workspaces",
		Long: `List, set and lift suspensions of organizations inside hosted workspaces.

A suspended organization keeps its data, but its members and agents are refused.
This is separate from pausing a workspace in the portal. New requests follow a
change at once, without a restart.`,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			// Loading each organization logs at debug level, which would bury the list.
			zerolog.SetGlobalLevel(zerolog.InfoLevel)
			cmd.SilenceUsage = true
		},
	}
	cmd.AddCommand(newSuspensionListCmd(), newSuspensionSetCmd(), newSuspensionLiftCmd())
	return cmd
}

func newSuspensionListCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List organizations that are suspended or waiting to be deleted",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := cloudcp.LoadConfig()
			if err != nil {
				return fmt.Errorf("load control plane config: %w", err)
			}
			list, err := cloudcp.ListOrgSuspensions(cmd.Context(), cfg)
			if err != nil {
				return err
			}
			return printOrgSuspensions(cmd.OutOrStdout(), list, all)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Include active organizations")
	return cmd
}

func newSuspensionSetCmd() *cobra.Command {
	var tenantID, orgID, reason string
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Suspend an organization",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := cloudcp.LoadConfig()
			if err != nil {
				return fmt.Errorf("load control plane config: %w", err)
			}
			changed, err := cloudcp.SuspendOrg(cmd.Context(), cfg, tenantID, orgID, reason)
			if err != nil {
				return err
			}
			printOrgSuspension(cmd.OutOrStdout(), *changed)
			return nil
		},
	}
	addSuspensionTargetFlags(cmd, &tenantID, &orgID)
	cmd.Flags().StringVar(&reason, "reason", "", "Reason to record")
	return cmd
}

func newSuspensionLiftCmd() *cobra.Command {
	var tenantID, orgID string
	var cancelDeletion bool
	cmd := &cobra.Command{
		Use:   "lift",
		Short: "Lift an organization's suspension",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := cloudcp.LoadConfig()
			if err != nil {
				return fmt.Errorf("load control plane config: %w", err)
			}
			changed, err := cloudcp.LiftOrgSuspension(cmd.Context(), cfg, tenantID, orgID, cancelDeletion)
			if err != nil {
				return err
			}
			printOrgSuspension(cmd.OutOrStdout(), *changed)
			return nil
		},
	}
	addSuspensionTargetFlags(cmd, &tenantID, &orgID)
	cmd.Flags().BoolVar(&cancelDeletion, "cancel-deletion", false, "Also keep an organization that is waiting to be deleted")
	return cmd
}

func addSuspensionTargetFlags(cmd *cobra.Command, tenantID, orgID *string) {
	cmd.Flags().StringVar(tenantID, "tenant-id", "", "Hosted tenant ID of the workspace")
	cmd.Flags().StringVar(orgID, "org-id", "", "Organization ID inside the workspace (default: the workspace's own organization)")
	_ = cmd.MarkFlagRequired("tenant-id")
}

func printOrgSuspensions(out io.Writer, list *cloudcp.OrgSuspensionList, all bool) error {
	suspended, deleting := 0, 0
	for _, org := range list.Organizations {
		switch org.Status {
		case models.OrgStatusSuspended:
			suspended++
		case models.OrgStatusPendingDeletion:
			deleting++
		}
		if all || org.Status != models.OrgStatusActive {
			printOrgSuspension(out, org)
		}
	}
	for _, problem := range list.Problems {
		fmt.Fprintf(out, "problem=%q\n", problem)
	}
	fmt.Fprintf(out, "organizations=%d\nsuspended=%d\npending_deletion=%d\nproblems=%d\n", len(list.Organizations), suspended, deleting, len(list.Problems))
	if len(list.Problems) > 0 {
		return errors.New("some organizations could not be read, so this list may be incomplete")
	}
	return nil
}

// printOrgSuspension quotes what a workspace's own members can choose.
func printOrgSuspension(out io.Writer, org cloudcp.OrgSuspension) {
	fmt.Fprintf(out, "tenant_id=%s\norg_id=%s\ndisplay_name=%q\nstatus=%s\n", org.TenantID, org.OrgID, org.DisplayName, org.Status)
	if org.SuspendedAt != nil {
		fmt.Fprintf(out, "suspended_at=%s\n", org.SuspendedAt.UTC().Format(time.RFC3339))
	}
	if org.Reason != "" {
		fmt.Fprintf(out, "reason=%q\n", org.Reason)
	}
	fmt.Fprintln(out)
}
