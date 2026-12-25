package installtests

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

// A rolling upgrade runs the old and the new Pulse on the same volume at once.
func TestHelmChartStopsOldPodBeforeStartingNewOne(t *testing.T) {
	raw, err := os.ReadFile(repoFile("deploy", "helm", "pulse", "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Strategy struct {
			Type string `yaml:"type"`
		} `yaml:"strategy"`
	}
	if err := yaml.Unmarshal(raw, &values); err != nil {
		t.Fatal(err)
	}
	if values.Strategy.Type != "Recreate" {
		t.Fatalf("default strategy.type = %q, want Recreate", values.Strategy.Type)
	}
}
