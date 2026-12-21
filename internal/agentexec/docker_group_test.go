package agentexec

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func TestDockerNetworkUpdateContract(t *testing.T) {
	req := validDockerUpdatePayload(t)
	req.ContainerID = strings.Repeat("a", 64)
	hash := req.ExpectedImageDigest
	clientID := strings.Repeat("c", 64)
	req.Network = &docker.NetworkChange{Group: docker.NetworkGroup{Members: []docker.NetworkMember{
		{ID: req.ContainerID, Name: "vpn", Image: "qmcgaw/gluetun:latest", ImageID: hash, Running: true, ConfigHash: hash, RestartPolicy: "unless-stopped", Target: hash},
		{ID: clientID, Name: "app", Image: "busybox:latest", ImageID: hash, ConfigHash: hash, RestartPolicy: "no", Target: hash},
	}}}
	group := &req.Network.Group
	group.Revision = group.Fingerprint()
	err := BindDockerContainerUpdatePayload(&req)
	if !featurerelease.DockerNetworkUpdate() {
		req.OperationVersion = DockerNetworkUpdateOperationVersion
		req.RequestDigest, _ = dockerContainerUpdateRequestDigest(req)
		if err == nil || ValidateDockerContainerUpdatePayload(&req) == nil || group.Clone() != nil {
			t.Fatal("release enabled VPN updates")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, policy := range []string{"", "unless-stopped", "always", "on-failure"} {
		group.Members[1].RestartPolicy = policy
		group.Revision = group.Fingerprint()
		if BindDockerContainerUpdatePayload(&req) == nil {
			t.Fatalf("unsafe or unreported client policy %q admitted", policy)
		}
	}
	group.Members[1].RestartPolicy = "unless-stopped"
	group.Members[1].StartupRuntime = docker.GluetunRuntime
	group.Revision = group.Fingerprint()
	if group.Valid(req.ContainerID) {
		t.Fatal("wrong provider for host runtime")
	}
	group.Members[0].Name = "gluetun"
	group.Revision = group.Fingerprint()
	if err := BindDockerContainerUpdatePayload(&req); err != nil {
		t.Fatal(err)
	}
	guarded := group.Clone()
	guarded.Members[1].StartupRuntime = "another-runtime"
	guarded.Revision = guarded.Fingerprint()
	if guarded.Valid(req.ContainerID) {
		t.Fatal("unrecognized client runtime")
	}
	partial := group.Clone()
	other := partial.Members[1]
	other.ID = strings.Repeat("f", 64)
	other.Name = "second"
	other.StartupRuntime = ""
	other.RestartPolicy = "no"
	partial.Members = append(partial.Members, other)
	partial.Revision = partial.Fingerprint()
	if partial.Valid(req.ContainerID) {
		t.Fatal("partly guarded group accepted")
	}
	group.Members[1].StartupRuntime = ""
	group.Members[0].Name = "vpn"
	group.Members[1].RestartPolicy = "no"
	group.Revision = group.Fingerprint()
	if err := BindDockerContainerUpdatePayload(&req); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(req)
	if _, err := DecodeDockerContainerUpdatePayload(raw); err != nil {
		t.Fatal(err)
	}
	req.Network.UpgradeClients = "app"
	if ValidateDockerContainerUpdatePayload(&req) == nil {
		t.Fatal("changed client selection accepted")
	}
	for _, bad := range []string{"app,app", "vpn", "new"} {
		req.Network.UpgradeClients = bad
		if BindDockerContainerUpdatePayload(&req) == nil {
			t.Fatal(bad)
		}
	}
	req.Network.UpgradeClients = ""
	req.Compose = &docker.ComposeImageChange{}
	if BindDockerContainerUpdatePayload(&req) == nil {
		t.Fatal("mixed owners")
	}
	req.Compose = nil
	res := validDockerUpdateResult(t, req)
	res.Network = req.Network
	res.NewContainerID = strings.Repeat("b", 64)
	res.After.ContainerID = res.NewContainerID
	res.OldImageDigest = hash
	res.NetworkResults = []DockerNetworkReadback{
		{OriginalID: req.ContainerID, ContainerID: res.NewContainerID, Running: true, ImageID: res.NewImageDigest, Health: "healthy"},
		{OriginalID: clientID, ContainerID: strings.Repeat("d", 64), ImageID: hash, ProviderID: res.NewContainerID},
	}
	if err := ValidateDockerContainerUpdateResultForRequest(req, res); err != nil {
		t.Fatal(err)
	}
	bad := func() {
		t.Helper()
		if ValidateDockerContainerUpdateResultForRequest(req, res) == nil {
			t.Fatal("invalid receipt accepted")
		}
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = DecodeDockerContainerUpdateResultPayload(encoded); err != nil {
		t.Fatal(err)
	}
	res.Network.UpgradeClients = "app"
	forged, _ := json.Marshal(res)
	if _, err = DecodeDockerContainerUpdateResultPayload(forged); err == nil {
		t.Fatal("replayed result with changed selection")
	}
	res.Network.UpgradeClients = ""
	r := &res.NetworkResults[1]
	r.Running = true
	bad()
	r.Running = false
	r.ImageID = res.NewImageDigest
	bad()
	r.ImageID = hash
	r.ProviderID = req.ContainerID
	bad()
	r.ProviderID = res.NewContainerID
	res.NetworkResults = res.NetworkResults[:1]
	bad()
}
