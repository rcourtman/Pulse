package kubernetesagent

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/version"
	discoveryfake "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestReportFollowsAClusterUpgrade(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	discovery := clientset.Discovery().(*discoveryfake.FakeDiscovery)
	a := &Agent{kubeClient: clientset, clusterVersion: "v1.30.8"}

	discovery.FakedServerVersion = &version.Info{GitVersion: "v1.31.4"}
	report, err := a.collectReport(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Cluster.Version != "v1.31.4" {
		t.Fatalf("cluster version = %q, want the upgraded v1.31.4", report.Cluster.Version)
	}
}
