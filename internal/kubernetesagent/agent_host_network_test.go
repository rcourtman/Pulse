package kubernetesagent

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// The kubelet reads a pod's traffic from the network it runs in. For a pod on
// the host network that is the whole node's. Payload from a 1.31 kubelet, whose
// node counted 11397 and 309 bytes.
func TestHostNetworkPodsDoNotClaimTheNodesTraffic(t *testing.T) {
	summary, err := parsePodSummaryMetricsPayload([]byte(`{"pods":[
		{"podRef":{"name":"proxy","namespace":"kube-system"},
		 "network":{"name":"eth0","rxBytes":11355,"txBytes":309},
		 "ephemeral-storage":{"usedBytes":4608000,"capacityBytes":270553174016}},
		{"podRef":{"name":"web","namespace":"apps"},
		 "network":{"name":"eth0","rxBytes":32922,"txBytes":18005}}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	usage, err := parsePodMetricsPayload([]byte(`{"items":[]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	mergePodSummaryUsage(usage, summary)

	a := &Agent{cfg: Config{IncludeAllPods: true}, kubeClient: fake.NewSimpleClientset(
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "kube-system", Name: "proxy"}, Spec: corev1.PodSpec{HostNetwork: true}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "web"}},
	)}
	pods, err := a.collectPods(context.Background())
	if err != nil || len(pods) != 2 {
		t.Fatalf("collectPods = %+v, %v", pods, err)
	}
	applyPodUsage(pods, usage)

	web, proxy := pods[0].Usage, pods[1].Usage
	if web.NetworkRxBytes != 32922 || web.NetworkTxBytes != 18005 {
		t.Errorf("web traffic = %+v, want its own", web)
	}
	if proxy.NetworkRxBytes != 0 || proxy.NetworkTxBytes != 0 {
		t.Errorf("proxy traffic = %+v, want none reported", proxy)
	}
	if proxy.EphemeralStorageUsedBytes != 4608000 {
		t.Errorf("proxy storage = %+v, want it kept", proxy)
	}
}
