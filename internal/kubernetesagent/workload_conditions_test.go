package kubernetesagent

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func stuckTestDeployment(name, conditionReason string, status corev1.ConditionStatus) *appsv1.Deployment {
	replicas := int32(1)
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "app", Name: name},
		Spec:       appsv1.DeploymentSpec{Replicas: &replicas},
		// With one replica the old pod stays up, so every count reads 1.
		Status: appsv1.DeploymentStatus{
			Replicas: 2, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1, UnavailableReplicas: 1,
			Conditions: []appsv1.DeploymentCondition{
				{Type: appsv1.DeploymentAvailable, Status: corev1.ConditionTrue, Reason: "MinimumReplicasAvailable"},
				{Type: appsv1.DeploymentProgressing, Status: status, Reason: conditionReason, Message: conditionReason + " message"},
			},
		},
	}
}

func TestCollectDeploymentsReportsStuckRollout(t *testing.T) {
	a := &Agent{kubeClient: fake.NewSimpleClientset(
		stuckTestDeployment("fine", "NewReplicaSetAvailable", corev1.ConditionTrue),
		stuckTestDeployment("paused", "DeploymentPaused", corev1.ConditionUnknown),
		stuckTestDeployment("stuck", "ProgressDeadlineExceeded", corev1.ConditionFalse),
	)}

	deployments, err := a.collectDeployments(context.Background())
	if err != nil {
		t.Fatalf("collectDeployments: %v", err)
	}
	if len(deployments) != 1 || deployments[0].Name != "stuck" {
		t.Fatalf("expected only the stuck deployment, got %+v", deployments)
	}
	if deployments[0].Reason != "ProgressDeadlineExceeded" || deployments[0].Message != "ProgressDeadlineExceeded message" {
		t.Fatalf("stuck rollout is not explained: %+v", deployments[0])
	}
}

func TestCollectHorizontalPodAutoscalersReportsWhyScalingStopped(t *testing.T) {
	autoscaler := func(name, reason string, status corev1.ConditionStatus) *autoscalingv2.HorizontalPodAutoscaler {
		return &autoscalingv2.HorizontalPodAutoscaler{
			ObjectMeta: metav1.ObjectMeta{Namespace: "app", Name: name},
			Status: autoscalingv2.HorizontalPodAutoscalerStatus{Conditions: []autoscalingv2.HorizontalPodAutoscalerCondition{
				{Type: autoscalingv2.AbleToScale, Status: corev1.ConditionTrue, Reason: "SucceededGetScale"},
				{Type: autoscalingv2.ScalingActive, Status: status, Reason: reason, Message: "why"},
				{Type: autoscalingv2.ScalingLimited, Status: corev1.ConditionFalse, Reason: "DesiredWithinRange"},
			}},
		}
	}
	a := &Agent{kubeClient: fake.NewSimpleClientset(
		autoscaler("blind", "FailedGetResourceMetric", corev1.ConditionFalse),
		autoscaler("fine", "ValidMetricFound", corev1.ConditionTrue),
		autoscaler("parked", "ScalingDisabled", corev1.ConditionFalse),
	)}

	items, err := a.collectHorizontalPodAutoscalers(context.Background())
	if err != nil {
		t.Fatalf("collectHorizontalPodAutoscalers: %v", err)
	}
	reasons := map[string]string{}
	for _, item := range items {
		reasons[item.Name] = item.Reason + "/" + item.Message
	}
	if reasons["blind"] != "FailedGetResourceMetric/why" || reasons["fine"] != "/" || reasons["parked"] != "/" {
		t.Fatalf("reasons = %v", reasons)
	}
}

func TestCollectJobsReportsTheStateKubectlShows(t *testing.T) {
	job := func(name string, status batchv1.JobStatus) *batchv1.Job {
		return &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Namespace: "app", Name: name}, Status: status}
	}
	condition := func(conditionType batchv1.JobConditionType) []batchv1.JobCondition {
		return []batchv1.JobCondition{{Type: conditionType, Status: corev1.ConditionTrue}}
	}
	a := &Agent{kubeClient: fake.NewSimpleClientset(
		job("between-attempts", batchv1.JobStatus{Failed: 1}),
		job("done", batchv1.JobStatus{Succeeded: 1, Conditions: condition(batchv1.JobComplete)}),
		job("gave-up", batchv1.JobStatus{Failed: 7, Conditions: condition(batchv1.JobFailed)}),
		job("suspended", batchv1.JobStatus{Conditions: condition(batchv1.JobSuspended)}),
	)}

	jobs, err := a.collectJobs(context.Background())
	if err != nil {
		t.Fatalf("collectJobs: %v", err)
	}
	want := map[string]string{"between-attempts": "Running", "done": "Complete", "gave-up": "Failed", "suspended": "Suspended"}
	for _, item := range jobs {
		if item.Phase != want[item.Name] {
			t.Errorf("job %s phase = %q, want %q", item.Name, item.Phase, want[item.Name])
		}
		// spec.completions is unset: one successful pod completes the Job.
		if item.DesiredCompletions != 1 {
			t.Errorf("job %s wants %d completions, expected 1", item.Name, item.DesiredCompletions)
		}
	}
	if len(jobs) != len(want) {
		t.Fatalf("got %d jobs, want %d", len(jobs), len(want))
	}
}
