package installtests

import (
	"bytes"
	"os"
	"os/exec"
	"slices"
	"strings"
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

// --reuse-values gives the templates the previous chart's defaults, including
// RollingUpdate and, in v5, no OpenShift, agent.rbac or agent.command keys.
func renderHelmUpgrade(t *testing.T, template, settings, refusal string) string {
	t.Helper()
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is required for chart rendering")
	}
	t.Setenv("KUBECONFIG", os.DevNull)
	cmd := exec.Command(helm, "template", "pulse", repoFile("deploy", "helm", "pulse"),
		"--is-upgrade", "--show-only", "templates/"+template+".yaml", "--set", settings)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if refusal != "" {
		if err == nil || !strings.Contains(stderr.String(), refusal) {
			t.Fatalf("wanted Helm to reject %q with %q, got %v, %s", settings, refusal, err, stderr.String())
		}
		return ""
	}
	if err != nil {
		t.Fatalf("render %q: %v: %s", settings, err, stderr.String())
	}
	return string(out)
}

const v5ChartDefaults = "openShift=null,agent.rbac=null,agent.command=null,agent.args=null," +
	"agent.image.repository=ghcr.io/rcourtman/pulse-docker-agent,strategy.type=RollingUpdate"

func TestHelmUpgradeProtectsPersistentServer(t *testing.T) {
	for _, tc := range []struct {
		name, settings, strategy string
	}{
		{"v5", v5ChartDefaults, "Recreate"},
		{"v6", "strategy.type=RollingUpdate", "Recreate"},
		{"existing claim", "persistence.existingClaim=retained,strategy.type=RollingUpdate", "Recreate"},
		{"ephemeral", "persistence.enabled=false,strategy.type=RollingUpdate", "RollingUpdate"},
		{"openshift", "openShift.enabled=true,strategy.type=RollingUpdate", "Recreate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderHelmUpgrade(t, "deployment", tc.settings, "")
			var server struct {
				Spec struct {
					Replicas int
					Strategy struct{ Type string }
				}
			}
			if err := yaml.Unmarshal([]byte(out), &server); err != nil {
				t.Fatal(err)
			}
			if server.Spec.Replicas != 1 || server.Spec.Strategy.Type != tc.strategy {
				t.Fatalf("unexpected server %+v", server.Spec)
			}
			if tc.name == "existing claim" && !strings.Contains(out, "claimName: retained") {
				t.Fatal("upgrade replaced the saved claim")
			}
		})
	}
	renderHelmUpgrade(t, "deployment", "replicaCount=2", "Set replicaCount to 1")
}

func TestHelmUpgradePreservesAgentWorkload(t *testing.T) {
	agent := []string{"/usr/local/bin/pulse-agent"}
	docker := []string{"--enable-docker", "--enable-host=false"}
	for _, tc := range []struct {
		name, settings, image string
		command, args         []string
	}{
		{"v5", v5ChartDefaults + ",agent.enabled=true", "rcourtman/pulse:", agent, docker},
		{"unified", "agent.enabled=true,agent.image.repository=ghcr.io/rcourtman/pulse-agent,agent.command=null", "rcourtman/pulse:", agent, docker},
		{"pinned", v5ChartDefaults + ",agent.enabled=true,agent.image.tag=v5.1.36", "ghcr.io/rcourtman/pulse-docker-agent:v5.1.36", nil, nil},
		{"custom", "agent.enabled=true,agent.image.repository=private/agent,agent.command={/bin/collect},agent.args={--own}", "private/agent:", []string{"/bin/collect"}, []string{"--own"}},
		{"openshift", "openShift.enabled=true,openShift.kubernetesAgent.enabled=true", "rcourtman/pulse:", agent, []string{"--enable-kubernetes", "--enable-host=false"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderHelmUpgrade(t, "agent", tc.settings, "")
			var workload struct {
				Spec struct {
					Template struct {
						Spec struct {
							Containers []struct {
								Image         string
								Command, Args []string
							}
						}
					}
				}
			}
			if err := yaml.Unmarshal([]byte(out), &workload); err != nil {
				t.Fatal(err)
			}
			containers := workload.Spec.Template.Spec.Containers
			if len(containers) != 1 {
				t.Fatal("expected one agent container")
			}
			c := containers[0]
			if !strings.HasPrefix(c.Image, tc.image) || !slices.Equal(c.Command, tc.command) || !slices.Equal(c.Args, tc.args) {
				t.Fatalf("unexpected agent %+v", c)
			}
		})
	}
}
