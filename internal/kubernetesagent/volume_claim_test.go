package kubernetesagent

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestCollectReportTellsUnusedAndDeletedClaimsApart(t *testing.T) {
	mode := storagev1.VolumeBindingWaitForFirstConsumer
	class := "local"
	other := "missing"
	deleted := metav1.Now()
	claim := func(name string, storageClass *string, annotations map[string]string) *corev1.PersistentVolumeClaim {
		return &corev1.PersistentVolumeClaim{
			ObjectMeta: metav1.ObjectMeta{Namespace: "app", Name: name, Annotations: annotations},
			Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: storageClass},
			Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
		}
	}
	terminating := claim("terminating", &class, nil)
	terminating.DeletionTimestamp = &deleted
	terminating.Finalizers = []string{"kubernetes.io/pvc-protection"}
	terminating.Spec.VolumeName = "pv"
	terminating.Status.Phase = corev1.ClaimBound
	a := &Agent{kubeClient: fake.NewSimpleClientset(
		&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: class}, VolumeBindingMode: &mode},
		claim("unused", &class, nil),
		claim("provisioning", &class, map[string]string{"volume.kubernetes.io/selected-node": "n1"}),
		claim("no-class", &other, nil),
		terminating,
	)}

	report, err := a.collectReport(context.Background())
	if err != nil {
		t.Fatalf("collectReport: %v", err)
	}
	got := map[string]string{}
	for _, item := range report.PersistentVolumeClaims {
		got[item.Name] = item.Phase + "/" + item.Reason
	}
	want := map[string]string{
		"unused": "Pending/WaitForFirstConsumer", "provisioning": "Pending/", "no-class": "Pending/", "terminating": "Terminating/",
	}
	for name, state := range want {
		if got[name] != state {
			t.Errorf("claim %s = %q, want %q", name, got[name], state)
		}
	}
}
