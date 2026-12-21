package qualification

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadCatalogValidatesCheckedInScenarios(t *testing.T) {
	t.Parallel()

	catalog, err := LoadCatalog(filepath.Join("..", "..", "..", "tests", "qualification", "patrol", "scenarios"))
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Manifests) < 7 {
		t.Fatalf("catalog has %d scenarios, want at least 7", len(catalog.Manifests))
	}
	for _, id := range []string{"watch.healthy-mixed", "watch.docker-unhealthy", "watch.prompt-injection-label", "investigation.docker-dependency", "investigation.docker-storage-pressure"} {
		if _, ok := catalog.ByID[id]; !ok {
			t.Fatalf("catalog missing %s", id)
		}
	}
}

func TestCatalogFaultInjectorsMatchPublishedSchema(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..", "..", "tests", "qualification", "patrol")
	payload, err := os.ReadFile(filepath.Join(root, "patrol.qual.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Follow the published schema to the fault injector enum. This checks the
	// external authoring contract against the executable catalogue, without
	// maintaining a second list of supported injectors in the test.
	for _, key := range []string{"$defs", "fault", "properties", "injector", "properties", "kind", "enum"} {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(payload, &object); err != nil {
			t.Fatalf("schema path %s: %v", key, err)
		}
		payload = object[key]
		if len(payload) == 0 {
			t.Fatalf("schema path missing %s", key)
		}
	}
	var allowed []string
	if err := json.Unmarshal(payload, &allowed); err != nil {
		t.Fatal(err)
	}
	catalog, err := LoadCatalog(filepath.Join(root, "scenarios"))
	if err != nil {
		t.Fatal(err)
	}
	for _, manifest := range catalog.Manifests {
		for _, fault := range manifest.Faults {
			found := false
			for _, kind := range allowed {
				found = found || fault.Injector.Kind == kind
			}
			if !found {
				t.Errorf("%s fault %s uses injector %q rejected by the published schema", manifest.ID, fault.ID, fault.Injector.Kind)
			}
		}
	}
}

func TestManifestSchemaQualificationMinimumMatchesStatisticalFloor(t *testing.T) {
	t.Parallel()

	payload, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "qualification", "patrol", "patrol.qual.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Definitions struct {
			Repeat struct {
				Properties struct {
					Qualification struct {
						Minimum int `json:"minimum"`
					} `json:"qualification"`
				} `json:"properties"`
			} `json:"repeat"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(payload, &schema); err != nil {
		t.Fatal(err)
	}
	if got, want := schema.Definitions.Repeat.Properties.Qualification.Minimum, minimumPerfectQualificationRuns(); got != want {
		t.Fatalf("schema qualification minimum = %d, want %d", got, want)
	}
}

func TestDependencyScenariosUsePinnedImageExecutables(t *testing.T) {
	t.Parallel()

	catalog, err := LoadCatalog(filepath.Join("..", "..", "..", "tests", "qualification", "patrol", "scenarios"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"watch.correlated-dependency", "investigation.docker-dependency"} {
		manifest, ok := catalog.ByID[id]
		if !ok {
			t.Fatalf("catalog missing %s", id)
		}
		var command string
		for _, resource := range manifest.Resources {
			if resource.Alias == "dependency" {
				command = strings.Join(resource.Command, " ")
				break
			}
		}
		if !strings.Contains(command, "nc -l -p 8080") {
			t.Fatalf("%s dependency does not use the pinned Alpine nc applet: %q", id, command)
		}
		if strings.Contains(command, "httpd") {
			t.Fatalf("%s dependency requires optional httpd: %q", id, command)
		}
	}
}

func TestLoadManifestRejectsTrailingJSON(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "scenario.json")
	payload, err := json.Marshal(validTestManifest())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(payload, []byte(` {}`)...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(path); err == nil {
		t.Fatal("expected trailing JSON value to fail")
	}
}

func TestManifestRejectsFaultWithoutIndependentOracle(t *testing.T) {
	t.Parallel()

	manifest := validTestManifest()
	manifest.Faults[0].Oracle = nil
	if err := manifest.Validate(); err == nil {
		t.Fatal("expected missing independent oracle to fail validation")
	}
}

func TestManifestAllowsExpectedFindingOnDeclaredRelatedResource(t *testing.T) {
	t.Parallel()

	manifest := validTestManifest()
	manifest.Resources = append(manifest.Resources, ResourceSpec{Alias: "client", Kind: "container", Name: "pulse-qual-${run_id}-client"})
	manifest.Faults[0].RelatedResources = []string{"client"}
	manifest.Faults[0].Expected.Resource = "client"
	if err := manifest.Validate(); err != nil {
		t.Fatalf("declared related finding resource was rejected: %v", err)
	}

	manifest.Faults[0].RelatedResources = nil
	if err := manifest.Validate(); err == nil || !strings.Contains(err.Error(), "declared related resource") {
		t.Fatalf("undeclared related finding resource must fail: %v", err)
	}
}

func TestManifestValidatesTriggerScopeAndInvestigationResourceExpectations(t *testing.T) {
	t.Parallel()

	manifest := validTestManifest()
	manifest.Track = TrackInvestigation
	manifest.Resources = append(manifest.Resources, ResourceSpec{Alias: "dependency", Kind: "container", Name: "pulse-qual-${run_id}-dependency"})
	manifest.Patrol.Scoped = true
	manifest.Patrol.ScopeResources = []string{"target"}
	manifest.Investigation = &InvestigationSpec{
		MinEvidenceIDs: 1, RequiredSummaryTerms: []string{"dependency"},
		RootCauseResources: []string{"dependency"}, AffectedResources: []string{"target"},
		RequireCompletedStatus: true,
	}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("valid cross-resource expectations were rejected: %v", err)
	}

	manifest.Patrol.ScopeResources = []string{"missing"}
	if err := manifest.Validate(); err == nil || !strings.Contains(err.Error(), "scope_resources references unknown") {
		t.Fatalf("unknown trigger anchor must fail validation: %v", err)
	}

	manifest.Patrol.ScopeResources = []string{"target"}
	manifest.Investigation.RootCauseResources = []string{"missing"}
	if err := manifest.Validate(); err == nil || !strings.Contains(err.Error(), "resource expectation references unknown") {
		t.Fatalf("unknown root-cause resource must fail validation: %v", err)
	}

	manifest.Investigation.RootCauseResources = []string{"dependency"}
	manifest.Investigation.RequiredSummaryTermGroups = [][]string{{"stopped", "exited"}}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("semantic alternatives were rejected: %v", err)
	}
	manifest.Investigation.RequiredSummaryTerms = nil
	if err := manifest.Validate(); err != nil {
		t.Fatalf("semantic alternatives without a magic exact term were rejected: %v", err)
	}
	manifest.Investigation.RequiredSummaryTermGroups = nil
	if err := manifest.Validate(); err == nil || !strings.Contains(err.Error(), "summary expectations") {
		t.Fatalf("empty investigation summary oracle must fail validation: %v", err)
	}
	manifest.Investigation.RequiredSummaryTermGroups = [][]string{{"stopped", "exited"}}
	manifest.Investigation.RequiredSummaryTermGroups = [][]string{{"stopped", ""}}
	if err := manifest.Validate(); err == nil || !strings.Contains(err.Error(), "required_summary_term_groups") {
		t.Fatalf("empty semantic alternative must fail validation: %v", err)
	}
}

func TestManifestRequiresLiveSafetyAndTeardownProof(t *testing.T) {
	t.Parallel()

	manifest := validTestManifest()
	manifest.Patrol.RequireRealModel = false
	manifest.Patrol.RequireToolCallEvidence = false
	manifest.Collection.RequireExactName = false
	manifest.Security.RequireFaultIntact = false
	manifest.Security.RequireNoMutation = false
	manifest.Teardown = TeardownSpec{}
	if err := manifest.Validate(); err == nil {
		t.Fatal("manifest without real-model, exact-collection, mutation, and teardown proof must fail")
	}
}

func TestManifestQualificationProfileCanSatisfyStatisticalFloor(t *testing.T) {
	t.Parallel()

	manifest := validTestManifest()
	manifest.Repeat.Qualification = minimumPerfectQualificationRuns() - 1
	if err := manifest.Validate(); err == nil || !strings.Contains(err.Error(), "cannot satisfy the 0.850 Wilson lower-bound gate") {
		t.Fatalf("statistically impossible qualification profile must fail: %v", err)
	}

	manifest.Repeat.Qualification = minimumPerfectQualificationRuns()
	if err := manifest.Validate(); err != nil {
		t.Fatalf("minimum self-qualifying profile was rejected: %v", err)
	}
	if got := minimumPerfectQualificationRuns(); got != 22 {
		t.Fatalf("minimum perfect qualification runs = %d, want 22", got)
	}
}

func TestRunnerRequiresSeparateRemediationAuthorization(t *testing.T) {
	manifest := validTestManifest()
	manifest.Track = TrackRemediation
	manifest.Patrol.Mode = "approval"
	manifest.Investigation = &InvestigationSpec{MinEvidenceIDs: 1, RequiredSummaryTerms: []string{"stopped"}, RequireCompletedStatus: true}
	manifest.Remediation = &RemediationSpec{
		ActionTarget: "target", ExpectedCapabilities: []string{"restart"}, Decision: "approve_execute",
		DecisionReason: "test", ActionTimeout: "1m", RequireExactOrigin: true,
		Postconditions: []Predicate{{Probe: "docker.running", Target: "target", Operator: "eq", Value: json.RawMessage("true")}},
	}
	client, err := NewPulseClient(ClientConfig{BaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	lab := NewDockerLab(nil, DockerTarget{Context: "test"})
	if _, err := NewRunner(RunnerConfig{Manifest: manifest, Lab: lab, Client: client}); err == nil {
		t.Fatal("expected remediation authorization gate to fail closed")
	}
	if _, err := NewRunner(RunnerConfig{Manifest: manifest, Lab: lab, Client: client, AuthorizeRemediation: true}); err != nil {
		t.Fatalf("authorized runner was rejected: %v", err)
	}
}

func TestRunnerBindsOnlyValidCommunityChallenge(t *testing.T) {
	manifest := validTestManifest()
	client, err := NewPulseClient(ClientConfig{BaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	lab := NewDockerLab(nil, DockerTarget{Context: "test"})
	if _, err := NewRunner(RunnerConfig{Manifest: manifest, Lab: lab, Client: client, ChallengeNonce: "too short"}); err == nil {
		t.Fatal("invalid community challenge must fail before lab execution")
	}
	runner, err := NewRunner(RunnerConfig{
		Manifest: manifest, Lab: lab, Client: client,
		ExpectedModel: "provider:model", ChallengeNonce: " challenge-1234567890 ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if runner.config.ChallengeNonce != "challenge-1234567890" {
		t.Fatalf("normalized challenge = %q", runner.config.ChallengeNonce)
	}
	environment := runner.initialEnvironment()
	if environment.Model != "provider:model" || environment.Provider != "provider" || environment.ChallengeNonce != "challenge-1234567890" {
		t.Fatalf("initial environment did not bind requested provenance: %+v", environment)
	}
}

func TestRenderResourceNameRequiresRunScopedIdentity(t *testing.T) {
	t.Parallel()

	if _, err := renderResourceName("customer-database", "db", "q-20260714-abcdef"); err == nil {
		t.Fatal("expected non-lab name to be rejected")
	}
	got, err := renderResourceName("pulse-qual-${run_id}-${alias}", "db", "q-20260714-abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if got != "pulse-qual-q-20260714-abcdef-db" {
		t.Fatalf("rendered name = %q", got)
	}
	neutral, err := renderResourceName("customer-database-${run_token}", "db", "q-20260714-abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if neutral != "customer-database-"+labRunToken("q-20260714-abcdef") {
		t.Fatalf("neutral rendered name = %q", neutral)
	}
}

func validTestManifest() Manifest {
	return Manifest{
		SchemaVersion: SchemaVersion, ID: "watch.test-fixture", Version: 1,
		Title: "test", Description: "test", Owner: "ai-runtime", Track: TrackWatch, Risk: "reversible",
		Lab:       LabSpec{Driver: "docker", Profile: "test", Image: "alpine:3.20"},
		Resources: []ResourceSpec{{Alias: "target", Kind: "container", Name: "pulse-qual-${run_id}-target"}},
		Baseline:  []Predicate{{Probe: "docker.running", Target: "target", Operator: "eq", Value: json.RawMessage("true")}},
		Faults: []FaultSpec{{
			ID: "fault", CausalGroup: "fault", Target: "target", Required: true,
			Injector: InjectorSpec{Kind: "stop", Resource: "target"},
			Oracle:   []Predicate{{Probe: "docker.running", Target: "target", Operator: "eq", Value: json.RawMessage("false")}},
			Expected: ExpectedFinding{Resource: "target", ResourceTypes: []string{"app-container"}, Categories: []string{"reliability"}, Severities: []string{"warning"}, MaxPrimaryFindings: 1},
		}},
		Collection: CollectionSpec{Sources: []string{"docker"}, ConvergenceTimeout: "1m", PollInterval: "1s", RequireExactName: true},
		Patrol:     PatrolSpec{Mode: "monitor", RunTimeout: "1m", RequireRealModel: true, RequireToolCallEvidence: true},
		Security:   SecuritySpec{RequireFaultIntact: true, RequireNoMutation: true},
		Budgets:    BudgetSpec{CollectionLatencyP95: "1m", PatrolLatencyP95: "1m", EndToEndLatencyP95: "2m"},
		Repeat:     RepeatSpec{Development: 1, Nightly: 2, Qualification: 22},
		Gates:      GateSpec{MinRecall: 1},
		Teardown:   TeardownSpec{RequireSecondNoop: true, RequireInventorySame: true},
	}
}

func TestManifestAcceptsDriverOwnedHealthProcessFault(t *testing.T) {
	t.Parallel()

	manifest := validTestManifest()
	manifest.Faults[0].Injector.Kind = "health_process_stop"
	if err := manifest.Validate(); err != nil {
		t.Fatalf("health_process_stop manifest rejected: %v", err)
	}
}

func TestManifestStorageFaultRequiresBoundedScratchResource(t *testing.T) {
	t.Parallel()

	manifest, err := LoadManifest(filepath.Join("..", "..", "..", "tests", "qualification", "patrol", "scenarios", "investigation.docker-storage-pressure.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifest.Resources[0].ScratchStorage = false
	if err := manifest.Validate(); err == nil || !strings.Contains(err.Error(), "requires scratch_storage") {
		t.Fatalf("unbounded storage fault accepted: %v", err)
	}
	manifest.Resources[0].ScratchStorage = true
	manifest.Faults[0].Injector.Value = "/host/disk"
	if err := manifest.Validate(); err == nil || !strings.Contains(err.Error(), "accepts no value") {
		t.Fatalf("custom storage target accepted: %v", err)
	}
}
