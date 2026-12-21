package api

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Exercise the production Go classifiers, not a second copy of their patterns.
// The shell classifier is exercised in scripts/repo-boundary-regression.py,
// where the boundary workflow supplies its declared ripgrep dependency.
// An exact shared-pipeline exemption must not admit neighbouring implementation
// files or let the exempt helper import private licensing code.
func TestReportingSubjectBoundaryExemptionIsExact(t *testing.T) {
	t.Parallel()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join("..", "..")
	type boundaryVariant struct {
		name, file, content, goMarker string
	}
	variants := []boundaryVariant{
		{name: "shared subject pipeline"},
		{
			name: "OIDC callback admission stays in tracked implementation", file: "oidc_callback_admission.go", content: "package api\n",
			goMarker: "untracked paid-domain file oidc_callback_admission.go",
		},
		{
			name: "OIDC callback admission has no prefix exemption", file: "oidc_callback_admission.go.extra.go", content: "package api\n",
			goMarker: "untracked paid-domain file oidc_callback_admission.go.extra.go",
		},
		{
			name: "SSO configuration adapter exemption is exact", file: "sso_config_preservation_extra.go", content: "package api\n",
			goMarker: "untracked paid-domain file sso_config_preservation_extra.go",
		},
		{
			name: "SSO configuration adapter private root import denied", file: "sso_config_preservation.go",
			content:  "package api\nimport _ \"github.com/rcourtman/pulse-go-rewrite/internal/license\"\n",
			goMarker: "direct internal/license import",
		},
		{
			name: "SSO configuration adapter private implementation import denied", file: "sso_config_preservation.go",
			content:  "package api\nimport _ \"github.com/rcourtman/pulse-go-rewrite/internal/license/entitlements\"\n",
			goMarker: "direct internal/license import",
		},
		{
			name: "SSO configuration adapter licensing bridge required", file: "sso_config_preservation.go",
			content:  "package api\nimport _ \"github.com/rcourtman/pulse-go-rewrite/pkg/licensing\"\n",
			goMarker: "sso_config_preservation.go",
		},
		{
			name: "activity observer exemption is exact", file: "reporting_activity_extra.go", content: "package api\n",
			goMarker: "untracked paid-domain file reporting_activity_extra.go",
		},
		{
			name: "activity observer private import denied", file: "reporting_activity.go",
			content:  "package api\nimport _ \"github.com/rcourtman/pulse-go-rewrite/internal/license\"\n",
			goMarker: "direct internal/license import",
		},
		{
			name: "activity observer licensing bridge required", file: "reporting_activity.go",
			content:  "package api\nimport _ \"github.com/rcourtman/pulse-go-rewrite/pkg/licensing\"\n",
			goMarker: "reporting_activity.go",
		},
		{
			name: "backup adapter exemption is exact", file: "reporting_backup_health_extra.go", content: "package api\n",
			goMarker: "untracked paid-domain file reporting_backup_health_extra.go",
		},
		{
			name: "backup adapter private import denied", file: "reporting_backup_health.go",
			content:  "package api\nimport _ \"github.com/rcourtman/pulse-go-rewrite/internal/license\"\n",
			goMarker: "direct internal/license import",
		},
		{
			name: "new reporting implementation", file: "reporting_subject_alerts_extra.go", content: "package api\n",
			goMarker: "untracked paid-domain file reporting_subject_alerts_extra.go",
		},
		{
			name: "exact path not prefix", file: "reporting_subject_alerts.go.extra.go", content: "package api\n",
			goMarker: "untracked paid-domain file reporting_subject_alerts.go.extra.go",
		},
		{
			name: "private root import still denied", file: "reporting_subject_alerts.go",
			content:  "package api\nimport _ \"github.com/rcourtman/pulse-go-rewrite/internal/license\"\n",
			goMarker: "direct internal/license import",
		},
		{
			name: "licensing bridge still required", file: "reporting_subject_alerts.go",
			content:  "package api\nimport _ \"github.com/rcourtman/pulse-go-rewrite/pkg/licensing\"\n",
			goMarker: "reporting_subject_alerts.go",
		},
	}
	for _, adapter := range []string{"sso_load_state", "sso_management_admission"} {
		for _, variant := range []struct {
			name, suffix, content, marker string
		}{
			{"exact path", "_extra.go", "package api\n", "untracked paid-domain file " + adapter + "_extra.go"},
			{"not path prefix", ".go.extra.go", "package api\n", "untracked paid-domain file " + adapter + ".go.extra.go"},
			{"private root import denied", ".go", "package api\nimport _ \"github.com/rcourtman/pulse-go-rewrite/internal/license\"\n", "direct internal/license import"},
			{"private implementation import denied", ".go", "package api\nimport _ \"github.com/rcourtman/pulse-go-rewrite/internal/license/entitlements\"\n", "direct internal/license import"},
			{"licensing bridge required", ".go", "package api\nimport _ \"github.com/rcourtman/pulse-go-rewrite/pkg/licensing\"\n", adapter + ".go"},
		} {
			variants = append(variants, boundaryVariant{
				name: adapter + "/" + variant.name, file: adapter + variant.suffix,
				content: variant.content, goMarker: variant.marker,
			})
		}
	}
	sourceFiles := make(map[string][]byte)
	for _, dir := range []string{"internal/api"} {
		err := filepath.WalkDir(filepath.Join(repo, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(repo, path)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sourceFiles[rel] = data
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range variants {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for rel, data := range sourceFiles {
				writeReportingBoundaryFile(t, filepath.Join(root, rel), data)
			}
			apiDir := filepath.Join(root, "internal/api")
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(apiDir, tc.file), []byte(tc.content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// The running test binary scans fixture bytes; injected files are
			// never compiled or executed. The anchored selector prevents recursion.
			runReportingBoundaryCommand(t, apiDir, tc.goMarker, binary,
				"-test.run=^(TestPaidDomainBoundaryAudit|TestNoInternalLicenseImportFromAPIProd|TestPkgLicensingImportBoundary)$", "-test.v")
		})
	}
}

func writeReportingBoundaryFile(t *testing.T, target string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func runReportingBoundaryCommand(t *testing.T, dir, rejection, command string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if rejection == "" {
		if err != nil {
			t.Fatalf("shared pipeline rejected by %s: %v\n%s", command, err, output)
		}
		return
	}
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 1 || !strings.Contains(string(output), rejection) {
		t.Fatalf("%s rejection = %v / %s, want exit 1 containing %q", command, err, output, rejection)
	}
}
