package kubernetesagent

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestCollectServicesReportsLoadBalancerAddress(t *testing.T) {
	a := &Agent{kubeClient: fake.NewSimpleClientset(
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Namespace: "app", Name: "balanced"},
			Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer, ExternalIPs: []string{"198.51.100.4"}},
			Status: corev1.ServiceStatus{LoadBalancer: corev1.LoadBalancerStatus{Ingress: []corev1.LoadBalancerIngress{
				{IP: "203.0.113.7"}, {Hostname: "lb.example.com"},
			}}},
		},
		&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Namespace: "app", Name: "outside"},
			Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName, ExternalName: "db.example.com"},
		},
	)}

	services, err := a.collectServices(context.Background())
	if err != nil {
		t.Fatalf("collectServices: %v", err)
	}
	if len(services) != 2 {
		t.Fatalf("got %d services, want 2", len(services))
	}
	if got := services[0].ExternalIPs; len(got) != 3 || got[0] != "203.0.113.7" || got[1] != "lb.example.com" || got[2] != "198.51.100.4" {
		t.Errorf("load balancer addresses = %v", got)
	}
	if got := services[1].ExternalIPs; len(got) != 1 || got[0] != "db.example.com" {
		t.Errorf("external name = %v", got)
	}
}
