package installtests

import (
	"runtime"
	"testing"
	"time"
)

func TestNativeAgentRemovalSystemdRecipeRuntime(t *testing.T) {
	// The controls use private directories and a closed service-manager model,
	// not live machine inventory. Start the unchanged deadline after admission.
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("Linux-only native systemd lab; Windows lifecycle remains independently required")
	}
	runParallelPythonFixtureControls(
		t,
		repoFile("scripts", "tests", "test_agent_removal_systemd.py"),
		"NativeRemovalControls",
		[]string{
			"test_definition_selection_preserves_each_actual_function_and_refuses_drift",
			"test_admission_excludes_worker_self_hosted_nonroot_existing_hosts_and_unbound_source",
			"test_recipe_owns_exact_clean_source_mandatory_linux_execution_and_bounded_retention",
			"test_all_nine_phase_verdicts_and_owned_cleanup_with_closed_manager_model",
			"test_lab_rejects_removal_that_discards_final_batch_readback",
			"test_preexisting_unit_is_never_stopped_or_removed",
			"test_failed_cleanup_stays_failed_and_keeps_ownership_for_reconciliation",
		},
		90*time.Second,
	)
}
