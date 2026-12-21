package installtests

import (
	"runtime"
	"testing"
	"time"
)

// Each publication and caller-admission control uses private temporary
// directories and a modelled systemctl stub with no host-manager or process
// table reads, so controls run in parallel under Go's -parallel limit while
// keeping each control's 45-second bound.
func TestRootInstallSystemdUnitPublication(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Unix installer and confined filesystem controls")
	}
	script := repoFile("scripts", "tests", "test_server_unit_publication.py")
	env := "PULSE_INSTALLER_UNDER_TEST=" + repoFile("install.sh")
	t.Run("ServerUnitPublication", func(t *testing.T) {
		t.Parallel()
		runParallelPythonFixtureControls(t, script, "ServerUnitPublication", []string{
			"test_complete_publication_preserves_rendering_and_service_selection",
			"test_failures_never_publish_partial_units_or_reload",
			"test_new_units_are_complete_before_becoming_visible",
			"test_redirects_masks_and_nonregular_destinations_are_not_replaced",
			"test_redirect_appearing_during_render_is_not_overwritten",
		}, 45*time.Second, env)
	})
	t.Run("ServerUnitCallerAdmission", func(t *testing.T) {
		t.Parallel()
		runParallelPythonFixtureControls(t, script, "ServerUnitCallerAdmission", []string{
			"test_reinstall_and_source_rewrite_refusals_preserve_running_install",
			"test_masks_and_nonregular_destinations_refuse_all_rewriting_main_paths",
			"test_ensure_only_updates_keep_sound_linked_units_and_restore_activity",
			"test_explicit_names_do_not_admit_or_rewrite_the_decoy_backend",
		}, 45*time.Second, env)
	})
}
