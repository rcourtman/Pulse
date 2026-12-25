package kubernetesagent

import (
	"context"
	"fmt"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestCollectEventsKeepsTheNewestAcrossPages(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	// The API returns events by namespace and name. The only recent one is
	// last by name and on the second page.
	first := make([]corev1.Event, 0, maxEventItems)
	for i := 0; i < maxEventItems; i++ {
		first = append(first, corev1.Event{
			ObjectMeta:    metav1.ObjectMeta{Namespace: "apps", Name: fmt.Sprintf("old-%03d", i)},
			LastTimestamp: metav1.NewTime(start.Add(time.Duration(i) * time.Second)),
		})
	}
	recent := corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{Namespace: "web", Name: "backoff"},
		Type:           corev1.EventTypeWarning,
		FirstTimestamp: metav1.NewTime(start.Add(-time.Hour)),
		LastTimestamp:  metav1.NewTime(start.Add(time.Hour)),
	}

	clientset := fake.NewSimpleClientset()
	calls := 0
	clientset.PrependReactor("list", "events", func(k8stesting.Action) (bool, runtime.Object, error) {
		calls++
		if calls == 1 {
			return true, &corev1.EventList{ListMeta: metav1.ListMeta{Continue: "next"}, Items: first}, nil
		}
		return true, &corev1.EventList{Items: []corev1.Event{recent}}, nil
	})

	events, err := (&Agent{kubeClient: clientset}).collectEvents(context.Background())
	if err != nil {
		t.Fatalf("collectEvents: %v", err)
	}
	if len(events) != maxEventItems {
		t.Fatalf("got %d events, want %d", len(events), maxEventItems)
	}
	if events[0].Name != "backoff" {
		t.Fatalf("first event = %q, want the most recent one", events[0].Name)
	}
	for _, event := range events {
		if event.Name == "old-000" {
			t.Fatal("the oldest event was kept over a newer one")
		}
	}
}

func TestCollectEventsKeepsEarlierPagesWhenALaterOneFails(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	calls := 0
	clientset.PrependReactor("list", "events", func(k8stesting.Action) (bool, runtime.Object, error) {
		calls++
		if calls == 1 {
			return true, &corev1.EventList{
				ListMeta: metav1.ListMeta{Continue: "next"},
				Items:    []corev1.Event{{ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "read"}}},
			}, nil
		}
		return true, nil, apierrors.NewResourceExpired("the continue token has expired")
	})
	events, err := (&Agent{kubeClient: clientset}).collectEvents(context.Background())
	if err != nil || len(events) != 1 {
		t.Fatalf("collectEvents = %+v, %v, want the event from the first page", events, err)
	}
}

func TestCollectEventsReadsRepeatsFromTheSeries(t *testing.T) {
	observed := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clientset := fake.NewSimpleClientset(&corev1.Event{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apps", Name: "unschedulable"},
		EventTime:  metav1.NewMicroTime(observed.Add(-time.Hour)),
		Series:     &corev1.EventSeries{Count: 9, LastObservedTime: metav1.NewMicroTime(observed)},
	})

	events, err := (&Agent{kubeClient: clientset}).collectEvents(context.Background())
	if err != nil || len(events) != 1 {
		t.Fatalf("collectEvents = %+v, %v", events, err)
	}
	if events[0].Count != 9 || events[0].LastSeen == nil || !events[0].LastSeen.Equal(observed) {
		t.Fatalf("event = %+v, want 9 occurrences last seen %s", events[0], observed)
	}
}
