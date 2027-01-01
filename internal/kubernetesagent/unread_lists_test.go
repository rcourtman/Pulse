package kubernetesagent

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// A list that could not be read must not read as every object being deleted.
func TestCollectReportKeepsTheLastListWhenOneCannotBeRead(t *testing.T) {
	services := schema.GroupResource{Resource: "services"}
	clientset := fake.NewSimpleClientset(&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"}})
	var failure error
	clientset.PrependReactor("list", "services", func(k8stesting.Action) (bool, runtime.Object, error) {
		return failure != nil, nil, failure
	})
	a := &Agent{logger: zerolog.Nop(), clusterID: "cluster", kubeClient: clientset}

	for _, step := range []struct {
		name    string
		failure error
		want    int
	}{
		{"read", nil, 1},
		{"API server error", apierrors.NewBadRequest("storage is (re)initializing"), 1},
		{"still failing", apierrors.NewBadRequest("storage is (re)initializing"), 1},
		{"access withdrawn", apierrors.NewForbidden(services, "", nil), 0},
		{"failing after that", apierrors.NewBadRequest("storage is (re)initializing"), 0},
	} {
		failure = step.failure
		report, err := a.collectReport(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Services) != step.want {
			t.Errorf("%s: %d services, want %d", step.name, len(report.Services), step.want)
		}
	}

	failure = nil
	if err := clientset.CoreV1().Services("default").Delete(context.Background(), "web", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if report, err := a.collectReport(context.Background()); err != nil || len(report.Services) != 0 {
		t.Errorf("deleted service still reported: %+v, %v", report.Services, err)
	}
}
