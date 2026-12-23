package unifiedresources

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestDockerReportCadenceFollowsAllResourcesAndCapabilities(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()

	builders := []struct {
		name  string
		build func(models.DockerHost) (Resource, ResourceIdentity)
	}{
		{"host", resourceFromDockerHost},
		{"container", func(host models.DockerHost) (Resource, ResourceIdentity) {
			return resourceFromDockerContainer(models.DockerContainer{
				ID:    "ctr-cadence",
				Name:  "web",
				Image: "nginx:latest",
				State: "running",
			}, host)
		}},
		{"service", func(host models.DockerHost) (Resource, ResourceIdentity) {
			return resourceFromDockerService(models.DockerService{
				ID:           "svc-cadence",
				Name:         "api",
				Image:        "app:v1",
				Mode:         "replicated",
				DesiredTasks: 1,
				RunningTasks: 1,
			}, host)
		}},
		{"image", func(host models.DockerHost) (Resource, ResourceIdentity) {
			return resourceFromDockerImage(models.DockerImage{
				ID:       "sha256:abcdef123456",
				RepoTags: []string{"nginx:latest"},
			}, host)
		}},
		{"volume", func(host models.DockerHost) (Resource, ResourceIdentity) {
			return resourceFromDockerVolume(models.DockerVolume{
				Name:   "data",
				Driver: "local",
			}, host)
		}},
		{"network", func(host models.DockerHost) (Resource, ResourceIdentity) {
			return resourceFromDockerNetwork(models.DockerNetwork{
				ID:     "net-cadence",
				Name:   "app-net",
				Driver: "bridge",
			}, host)
		}},
		{"task", func(host models.DockerHost) (Resource, ResourceIdentity) {
			return resourceFromDockerTask(models.DockerTask{
				ID:           "task-cadence",
				ServiceID:    "svc-cadence",
				ServiceName:  "api",
				Slot:         1,
				DesiredState: "running",
				CurrentState: "running",
			}, host)
		}},
		{"swarm-node", func(host models.DockerHost) (Resource, ResourceIdentity) {
			return resourceFromDockerSwarmNode(models.DockerNode{
				ID:           "node-cadence",
				Hostname:     "swarm-1",
				Role:         "manager",
				Availability: "active",
				State:        "ready",
			}, host)
		}},
		{"secret", func(host models.DockerHost) (Resource, ResourceIdentity) {
			return resourceFromDockerSecret(models.DockerSecret{
				ID:   "sec-cadence",
				Name: "db-pass",
			}, host)
		}},
		{"config", func(host models.DockerHost) (Resource, ResourceIdentity) {
			return resourceFromDockerConfig(models.DockerConfig{
				ID:   "cfg-cadence",
				Name: "app-cfg",
			}, host)
		}},
	}

	for _, tc := range []struct {
		name     string
		interval int
		want     time.Duration
	}{
		{"slow-180s", 180, 6 * time.Minute},
		{"long-600s", 600, 20 * time.Minute},
		{"fast-default-floor", 30, 2 * time.Minute},
		{"missing", 0, 2 * time.Minute},
		{"invalid", -180, 2 * time.Minute},
	} {
		for _, builder := range builders {
			t.Run(tc.name+"/"+builder.name, func(t *testing.T) {
				host := models.DockerHost{
					ID:              "docker-cadence",
					AgentID:         "agent-docker-cadence",
					Hostname:        "docker-cadence",
					Runtime:         "docker",
					Status:          "online",
					LastSeen:        now,
					IntervalSeconds: tc.interval,
				}
				resource, identity := builder.build(host)
				wantInterval := int64(max(tc.interval, 0))
				if got := resource.SourceStatus[SourceDocker].ExpectedUpdateIntervalSeconds; got != wantInterval {
					t.Fatalf("expectedUpdateIntervalSeconds = %d, want %d", got, wantInterval)
				}

				rr := NewRegistry(nil)
				id := rr.ingest(SourceDocker, "docker-source-"+builder.name, resource, identity)
				rr.MarkStale(now.Add(tc.want), nil)
				fresh, ok := rr.Get(id)
				if !ok || fresh.SourceStatus[SourceDocker].Status != "online" || fresh.Status != resource.Status {
					t.Fatalf("on-schedule observation changed: %+v", fresh)
				}

				encoded, err := json.Marshal(rr.List())
				if err != nil {
					t.Fatal(err)
				}
				var decoded []Resource
				if err := json.Unmarshal(encoded, &decoded); err != nil {
					t.Fatal(err)
				}
				rebuilt := NewRegistry(nil)
				rebuilt.IngestResources(decoded)
				rebuilt.MarkStale(now.Add(tc.want+time.Second), nil)
				late, ok := rebuilt.Get(id)
				if !ok || late.SourceStatus[SourceDocker].Status != "stale" || late.SourceStatus[SourceDocker].ExpectedUpdateIntervalSeconds != wantInterval {
					t.Fatalf("missed report did not go stale with preserved cadence: %+v", late)
				}
				if health := EvaluateResourceHealth(*late, nil, now.Add(tc.want+time.Second)); health.Verdict != HealthStale {
					t.Fatalf("late health = %+v, want telemetry_stale", health)
				}

				resource.LastSeen = now.Add(tc.want + 2*time.Second)
				rebuilt.IngestRecords(SourceDocker, []IngestRecord{{
					SourceID: "docker-source-" + builder.name,
					Resource: resource,
					Identity: identity,
				}})
				recovered, ok := rebuilt.Get(id)
				if !ok || recovered.SourceStatus[SourceDocker].Status != "online" || recovered.Status != resource.Status {
					t.Fatalf("fresh report did not recover resource: %+v", recovered)
				}
			})
		}
	}

	// Container lifecycle capabilities follow the Docker host's report cadence.
	slowHost := models.DockerHost{
		ID:              "docker-slow-cap",
		AgentID:         "agent-docker-slow-cap",
		Hostname:        "docker-slow-cap",
		Runtime:         "docker",
		Status:          "online",
		LastSeen:        now,
		IntervalSeconds: 180,
	}
	fastHost := slowHost
	fastHost.ID = "docker-fast-cap"
	fastHost.IntervalSeconds = 30
	ct := models.DockerContainer{ID: "ctr-cap", Name: "api", State: "running"}

	if caps := dockerContainerLifecycleCapabilities(ct, slowHost, "docker", now.Add(3*time.Minute)); len(caps) == 0 {
		t.Fatal("slow Docker host container lost lifecycle capabilities at 180s inside 360s cadence window")
	}
	if caps := dockerContainerLifecycleCapabilities(ct, slowHost, "docker", now.Add(6*time.Minute+time.Second)); len(caps) != 0 {
		t.Fatalf("slow Docker host container kept lifecycle capabilities past 360s: %+v", caps)
	}
	if caps := dockerContainerLifecycleCapabilities(ct, fastHost, "docker", now.Add(2*time.Minute+time.Second)); len(caps) != 0 {
		t.Fatalf("fast Docker host container kept lifecycle capabilities past 120s floor: %+v", caps)
	}

	// Per-reporter isolation and cadence shortening.
	age := now.Add(-150 * time.Second)
	slowSnapHost := models.DockerHost{
		ID:              "docker-slow",
		AgentID:         "agent-slow",
		Hostname:        "docker-slow",
		Runtime:         "docker",
		Status:          "online",
		LastSeen:        age,
		IntervalSeconds: 180,
		Containers: []models.DockerContainer{{
			ID: "ctr-slow", Name: "slow-app", State: "running",
		}},
	}
	fastSnapHost := models.DockerHost{
		ID:              "docker-fast",
		AgentID:         "agent-fast",
		Hostname:        "docker-fast",
		Runtime:         "docker",
		Status:          "online",
		LastSeen:        age,
		IntervalSeconds: 30,
		Containers: []models.DockerContainer{{
			ID: "ctr-fast", Name: "fast-app", State: "running",
		}},
	}
	rr := NewRegistry(nil)
	snap := models.StateSnapshot{DockerHosts: []models.DockerHost{slowSnapHost, fastSnapHost}}
	rr.IngestSnapshot(snap)
	rr.MarkStale(now, nil)

	byName := make(map[string]Resource)
	for _, r := range rr.List() {
		byName[r.Name] = r
	}
	for _, name := range []string{"docker-slow", "slow-app"} {
		if byName[name].SourceStatus[SourceDocker].Status != "online" {
			t.Fatalf("%s falsely marked stale at 150s with 180s interval: %+v", name, byName[name])
		}
	}
	for _, name := range []string{"docker-fast", "fast-app"} {
		if byName[name].SourceStatus[SourceDocker].Status != "stale" {
			t.Fatalf("%s inherited slow host cadence: %+v", name, byName[name])
		}
	}

	// Shortening slow host's interval from 180s to 30s immediately expires its 150s observation.
	slowSnapHost.IntervalSeconds = 30
	snap.DockerHosts[0] = slowSnapHost
	rr.IngestSnapshot(snap)
	rr.MarkStale(now, nil)
	for _, r := range rr.List() {
		if r.Name == "docker-slow" || r.Name == "slow-app" {
			if r.SourceStatus[SourceDocker].ExpectedUpdateIntervalSeconds != 30 || r.SourceStatus[SourceDocker].Status != "stale" {
				t.Fatalf("shortened cadence retained old grace on %s: %+v", r.Name, r)
			}
		}
	}
}

func TestKubernetesReportCadenceFollowsAllResourceBuilders(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	age := now.Add(-150 * time.Second)
	created := now.Add(-2 * time.Hour)

	makeCluster := func(id, name string, interval int) models.KubernetesCluster {
		return models.KubernetesCluster{
			ID:              id,
			AgentID:         "agent-" + id,
			Name:            name,
			Status:          "online",
			LastSeen:        age,
			IntervalSeconds: interval,
			Nodes: []models.KubernetesNode{{
				UID: id + "-node", Name: name + "-node", Ready: true,
			}},
			Pods: []models.KubernetesPod{{
				UID: id + "-pod", Name: name + "-pod", Namespace: "default", Phase: "Running", CreatedAt: created,
			}},
			Deployments: []models.KubernetesDeployment{{
				UID: id + "-dep", Name: name + "-dep", Namespace: "default", DesiredReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1, CreatedAt: created,
			}},
			ReplicaSets: []models.KubernetesReplicaSet{{
				UID: id + "-rs", Name: name + "-rs", Namespace: "default", DesiredReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1,
			}},
			Namespaces: []models.KubernetesNamespace{{
				UID: id + "-ns", Name: "default", Phase: "Active", CreatedAt: created,
			}},
			Services: []models.KubernetesService{{
				UID: id + "-svc", Name: name + "-svc", Namespace: "default", ServiceType: "ClusterIP", CreatedAt: created,
			}},
			StatefulSets: []models.KubernetesStatefulSet{{
				UID: id + "-sts", Name: name + "-sts", Namespace: "default", DesiredReplicas: 1, ReadyReplicas: 1,
			}},
			DaemonSets: []models.KubernetesDaemonSet{{
				UID: id + "-ds", Name: name + "-ds", Namespace: "default", DesiredNumberScheduled: 1, NumberReady: 1,
			}},
			Jobs: []models.KubernetesJob{{
				UID: id + "-job", Name: name + "-job", Namespace: "default", Active: 1,
			}},
			CronJobs: []models.KubernetesCronJob{{
				UID: id + "-cj", Name: name + "-cj", Namespace: "default", Schedule: "*/5 * * * *",
			}},
			Ingresses: []models.KubernetesIngress{{
				UID: id + "-ing", Name: name + "-ing", Namespace: "default",
			}},
			EndpointSlices: []models.KubernetesEndpointSlice{{
				UID: id + "-eps", Name: name + "-eps", Namespace: "default",
			}},
			NetworkPolicies: []models.KubernetesNetworkPolicy{{
				UID: id + "-np", Name: name + "-np", Namespace: "default",
			}},
			PersistentVolumes: []models.KubernetesPersistentVolume{{
				UID: id + "-pv", Name: name + "-pv", Phase: "Bound", CreatedAt: created,
			}},
			PersistentVolumeClaims: []models.KubernetesPersistentVolumeClaim{{
				UID: id + "-pvc", Name: name + "-pvc", Namespace: "default", Phase: "Bound", CreatedAt: created,
			}},
			StorageClasses: []models.KubernetesStorageClass{{
				UID: id + "-sc", Name: name + "-sc", Provisioner: "kubernetes.io/no-provisioner", CreatedAt: created,
			}},
			ConfigMaps: []models.KubernetesConfigMap{{
				UID: id + "-cm", Name: name + "-cm", Namespace: "default", CreatedAt: created,
			}},
			Secrets: []models.KubernetesSecret{{
				UID: id + "-sec", Name: name + "-sec", Namespace: "default", CreatedAt: created,
			}},
			ServiceAccounts: []models.KubernetesServiceAccount{{
				UID: id + "-sa", Name: name + "-sa", Namespace: "default", CreatedAt: created,
			}},
			Roles: []models.KubernetesRole{{
				UID: id + "-role", Name: name + "-role", Namespace: "default", CreatedAt: created,
			}},
			ClusterRoles: []models.KubernetesClusterRole{{
				UID: id + "-cr", Name: name + "-cr", CreatedAt: created,
			}},
			RoleBindings: []models.KubernetesRoleBinding{{
				UID: id + "-rb", Name: name + "-rb", Namespace: "default", CreatedAt: created,
			}},
			ClusterRoleBindings: []models.KubernetesClusterRoleBinding{{
				UID: id + "-crb", Name: name + "-crb", CreatedAt: created,
			}},
			ResourceQuotas: []models.KubernetesResourceQuota{{
				UID: id + "-rq", Name: name + "-rq", Namespace: "default", CreatedAt: created,
			}},
			LimitRanges: []models.KubernetesLimitRange{{
				UID: id + "-lr", Name: name + "-lr", Namespace: "default", CreatedAt: created,
			}},
			PodDisruptionBudgets: []models.KubernetesPodDisruptionBudget{{
				UID: id + "-pdb", Name: name + "-pdb", Namespace: "default", DesiredHealthy: 1, CurrentHealthy: 1,
			}},
			HorizontalPodAutoscalers: []models.KubernetesHorizontalPodAutoscaler{{
				UID: id + "-hpa", Name: name + "-hpa", Namespace: "default", MinReplicas: 1, MaxReplicas: 3, CurrentReplicas: 1, DesiredReplicas: 1,
			}},
			Events: []models.KubernetesEvent{{
				UID: id + "-ev", Name: name + "-ev", Namespace: "default", EventType: "Normal", Reason: "Scheduled",
			}},
		}
	}

	slow := makeCluster("k8s-slow", "slow-cluster", 180)
	fast := makeCluster("k8s-fast", "fast-cluster", 30)

	rr := NewRegistry(nil)
	snap := models.StateSnapshot{KubernetesClusters: []models.KubernetesCluster{slow, fast}}
	rr.IngestSnapshot(snap)
	rr.MarkStale(now, nil)

	slowCount, fastCount := 0, 0
	for _, r := range rr.List() {
		if r.Kubernetes == nil {
			continue
		}
		switch r.Kubernetes.ClusterID {
		case "k8s-slow":
			slowCount++
			if got := r.SourceStatus[SourceK8s].ExpectedUpdateIntervalSeconds; got != 180 {
				t.Fatalf("slow k8s resource %s (%s) cadence = %d, want 180", r.Type, r.Name, got)
			}
			if r.SourceStatus[SourceK8s].Status != "online" {
				t.Fatalf("slow k8s resource %s (%s) marked stale at 150s: %+v", r.Type, r.Name, r.SourceStatus[SourceK8s])
			}
		case "k8s-fast":
			fastCount++
			if got := r.SourceStatus[SourceK8s].ExpectedUpdateIntervalSeconds; got != 30 {
				t.Fatalf("fast k8s resource %s (%s) cadence = %d, want 30", r.Type, r.Name, got)
			}
			if r.SourceStatus[SourceK8s].Status != "stale" {
				t.Fatalf("fast k8s resource %s (%s) inherited slow cadence: %+v", r.Type, r.Name, r.SourceStatus[SourceK8s])
			}
		}
	}
	if slowCount != 29 || fastCount != 29 {
		t.Fatalf("expected all 29 k8s resource types per cluster, got slow=%d fast=%d", slowCount, fastCount)
	}

	// JSON round-trip preserves cadence and marks stale strictly past 360s.
	encoded, err := json.Marshal(rr.List())
	if err != nil {
		t.Fatal(err)
	}
	var decoded []Resource
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	rebuilt := NewRegistry(nil)
	rebuilt.IngestResources(decoded)
	rebuilt.MarkStale(age.Add(6*time.Minute), nil)
	for _, r := range rebuilt.List() {
		if r.Kubernetes != nil && r.Kubernetes.ClusterID == "k8s-slow" && r.SourceStatus[SourceK8s].Status != "online" {
			t.Fatalf("slow k8s resource %s (%s) stale at exact 360s boundary", r.Type, r.Name)
		}
	}
	rebuilt.MarkStale(age.Add(6*time.Minute+time.Second), nil)
	for _, r := range rebuilt.List() {
		if r.Kubernetes != nil && r.Kubernetes.ClusterID == "k8s-slow" && r.SourceStatus[SourceK8s].Status != "stale" {
			t.Fatalf("slow k8s resource %s (%s) not stale past 360s", r.Type, r.Name)
		}
	}

	// Shortening slow cluster cadence from 180s to 30s expires age-150s sightings immediately.
	slow.IntervalSeconds = 30
	snap.KubernetesClusters[0] = slow
	rr.IngestSnapshot(snap)
	rr.MarkStale(now, nil)
	for _, r := range rr.List() {
		if r.Kubernetes != nil && r.Kubernetes.ClusterID == "k8s-slow" {
			if r.SourceStatus[SourceK8s].ExpectedUpdateIntervalSeconds != 30 || r.SourceStatus[SourceK8s].Status != "stale" {
				t.Fatalf("shortened k8s cadence retained old grace on %s (%s): %+v", r.Type, r.Name, r.SourceStatus[SourceK8s])
			}
		}
	}
}

func TestHostBackedVMCadenceFollowsHostReportInterval(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	age := now.Add(-90 * time.Second)

	slowHost := models.Host{
		ID:              "host-vm-slow",
		Hostname:        "kvm-slow",
		MachineID:       "machine-vm-slow",
		Status:          "online",
		LastSeen:        age,
		IntervalSeconds: 120,
		Libvirt: &models.HostLibvirtInventory{
			CollectedAt: age,
			Domains: []models.HostLibvirtDomain{{
				ID:    "dom-slow",
				Name:  "slow-kvm-vm",
				State: "running",
				VCPUs: 2,
			}},
		},
		XCPNG: &models.HostXCPNGInventory{
			CollectedAt:   age,
			PoolUUID:      "pool-slow",
			LocalHostUUID: "xcp-host-slow",
			VMs: []models.HostXCPNGVM{{
				UUID:             "xcp-vm-slow",
				Name:             "slow-xcp-vm",
				PowerState:       "running",
				ResidentHostUUID: "xcp-host-slow",
			}},
		},
	}
	fastHost := models.Host{
		ID:              "host-vm-fast",
		Hostname:        "kvm-fast",
		MachineID:       "machine-vm-fast",
		Status:          "online",
		LastSeen:        age,
		IntervalSeconds: 30,
		Libvirt: &models.HostLibvirtInventory{
			CollectedAt: age,
			Domains: []models.HostLibvirtDomain{{
				ID:    "dom-fast",
				Name:  "fast-kvm-vm",
				State: "running",
				VCPUs: 2,
			}},
		},
		XCPNG: &models.HostXCPNGInventory{
			CollectedAt:   age,
			PoolUUID:      "pool-fast",
			LocalHostUUID: "xcp-host-fast",
			VMs: []models.HostXCPNGVM{{
				UUID:             "xcp-vm-fast",
				Name:             "fast-xcp-vm",
				PowerState:       "running",
				ResidentHostUUID: "xcp-host-fast",
			}},
		},
	}

	rr := NewRegistry(nil)
	snap := models.StateSnapshot{Hosts: []models.Host{slowHost, fastHost}}
	rr.IngestSnapshot(snap)
	rr.MarkStale(now, nil)

	byName := make(map[string]Resource)
	for _, r := range rr.List() {
		byName[r.Name] = r
	}
	for _, name := range []string{"kvm-slow", "slow-kvm-vm", "slow-xcp-vm"} {
		r := byName[name]
		if r.SourceStatus[SourceAgent].ExpectedUpdateIntervalSeconds != 120 || r.SourceStatus[SourceAgent].Status != "online" {
			t.Fatalf("%s did not stay fresh with 120s host cadence: %+v", name, r.SourceStatus[SourceAgent])
		}
		if health := EvaluateResourceHealth(r, nil, now); health.Verdict != HealthOK {
			t.Fatalf("%s health = %+v, want ok", name, health)
		}
	}
	for _, name := range []string{"kvm-fast", "fast-kvm-vm", "fast-xcp-vm"} {
		r := byName[name]
		if r.SourceStatus[SourceAgent].Status != "stale" {
			t.Fatalf("%s inherited slow host cadence: %+v", name, r.SourceStatus[SourceAgent])
		}
	}

	// Past 2*120s = 240s, slow VMs become stale.
	rr.MarkStale(age.Add(4*time.Minute+time.Second), nil)
	for _, r := range rr.List() {
		if r.Name == "slow-kvm-vm" || r.Name == "slow-xcp-vm" {
			if r.SourceStatus[SourceAgent].Status != "stale" {
				t.Fatalf("%s did not go stale past 240s: %+v", r.Name, r.SourceStatus[SourceAgent])
			}
		}
	}

	// Shortening slow host cadence to 30s immediately drops the 240s grace.
	slowHost.IntervalSeconds = 30
	snap.Hosts[0] = slowHost
	rr.IngestSnapshot(snap)
	rr.MarkStale(now, nil)
	for _, r := range rr.List() {
		if r.Name == "slow-kvm-vm" || r.Name == "slow-xcp-vm" {
			if r.SourceStatus[SourceAgent].ExpectedUpdateIntervalSeconds != 30 || r.SourceStatus[SourceAgent].Status != "stale" {
				t.Fatalf("shortened host cadence retained old grace on %s: %+v", r.Name, r.SourceStatus[SourceAgent])
			}
		}
	}
}

func TestProjectedAvailabilityCheckCadenceRecomputesOnAddUpdateAndRemoval(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()

	rr := NewRegistry(nil)
	rr.IngestSnapshot(models.StateSnapshot{
		Hosts: []models.Host{{
			ID:              "host-avail",
			Hostname:        "app-01",
			Status:          "online",
			LastSeen:        now,
			IntervalSeconds: 30,
		}},
	})
	hostID := rr.sourceResourceID(SourceAgent, "host-avail")
	if hostID == "" {
		t.Fatal("host resource missing")
	}

	makeCheck := func(targetID, linkedResourceID string, intervalSecs int, lastSeen time.Time) IngestRecord {
		lc := lastSeen
		return IngestRecord{
			SourceID: targetID,
			Resource: Resource{
				Type:     ResourceTypeNetworkEndpoint,
				Name:     targetID,
				Status:   StatusOnline,
				LastSeen: lastSeen,
				SourceStatus: map[DataSource]SourceStatus{
					SourceAvailability: {ExpectedUpdateIntervalSeconds: int64(intervalSecs)},
				},
				Availability: &AvailabilityData{
					TargetID:            targetID,
					LinkedResourceID:    linkedResourceID,
					Name:                targetID,
					Protocol:            "http",
					Enabled:             true,
					Available:           true,
					LastChecked:         &lc,
					PollIntervalSeconds: intervalSecs,
				},
			},
		}
	}

	slowSeen := now.Add(-200 * time.Second)
	fastSeen := now.Add(-150 * time.Second)

	// Project slow (300s) check alone: target's SourceAvailability stays fresh at 200s.
	rr.IngestRecords(SourceAvailability, []IngestRecord{makeCheck("check-slow", hostID, 300, slowSeen)})
	rr.MarkStale(now, nil)
	host, ok := rr.Get(hostID)
	if !ok {
		t.Fatal("host missing after slow check projection")
	}
	if st := host.SourceStatus[SourceAvailability]; st.ExpectedUpdateIntervalSeconds != 300 || st.Status != "online" {
		t.Fatalf("projected slow check status = %+v, want expected=300 online", st)
	}

	// Project slow (300s) + fast (60s): target retains newest LastSeen and longest cadence.
	rr.IngestRecords(SourceAvailability, []IngestRecord{
		makeCheck("check-slow", hostID, 300, slowSeen),
		makeCheck("check-fast", hostID, 60, fastSeen),
	})
	rr.MarkStale(now, nil)
	host, _ = rr.Get(hostID)
	if st := host.SourceStatus[SourceAvailability]; st.ExpectedUpdateIntervalSeconds != 300 || !st.LastSeen.Equal(fastSeen) || st.Status != "online" {
		t.Fatalf("combined projected checks status = %+v, want expected=300 lastSeen=%s online", st, fastSeen)
	}

	// Unlinking the slow check drops its 300s cadence immediately; the remaining fast check (60s, age 150s) goes stale.
	rr.IngestRecords(SourceAvailability, []IngestRecord{
		makeCheck("check-slow", "", 300, slowSeen),
		makeCheck("check-fast", hostID, 60, fastSeen),
	})
	rr.MarkStale(now, nil)
	host, _ = rr.Get(hostID)
	if st := host.SourceStatus[SourceAvailability]; st.ExpectedUpdateIntervalSeconds != 60 || st.Status != "stale" {
		t.Fatalf("after slow check unlink status = %+v, want expected=60 stale", st)
	}

	// Shortening a linked check from 300s to 60s replaces its cadence immediately.
	rr.IngestRecords(SourceAvailability, []IngestRecord{
		makeCheck("check-slow", hostID, 300, slowSeen),
	})
	rr.MarkStale(now, nil)
	host, _ = rr.Get(hostID)
	if st := host.SourceStatus[SourceAvailability]; st.ExpectedUpdateIntervalSeconds != 300 || st.Status != "online" {
		t.Fatalf("re-linked slow check status = %+v, want expected=300 online", st)
	}
	rr.IngestRecords(SourceAvailability, []IngestRecord{
		makeCheck("check-slow", hostID, 60, slowSeen),
	})
	rr.MarkStale(now, nil)
	host, _ = rr.Get(hostID)
	if st := host.SourceStatus[SourceAvailability]; st.ExpectedUpdateIntervalSeconds != 60 || st.Status != "stale" {
		t.Fatalf("shortened linked check retained old cadence: %+v", st)
	}
}
