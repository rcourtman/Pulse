package dockeragent

import (
	"context"
	"testing"

	"github.com/moby/moby/api/types/volume"
)

// Docker leaves a volume with mount options, such as an NFS share, out of its
// storage scan. Reporting 0 containers showed a share in use as "Unused".
func TestUnmeasuredVolumeIsNotReportedUnused(t *testing.T) {
	agent := &Agent{docker: &fakeDockerClient{
		volumeListFn: func(context.Context, dockerVolumeListOptions) ([]volume.Volume, error) {
			return []volume.Volume{{Name: "nfs"}, {Name: "plain"}, {Name: "plugin"}}, nil
		},
	}}
	got, err := agent.collectVolumes(t.Context(), []volume.Volume{
		{Name: "plain", UsageData: &volume.UsageData{Size: 5, RefCount: 0}},
		{Name: "plugin", UsageData: &volume.UsageData{Size: -1, RefCount: 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ size, refs int64 }{{0, -1}, {5, 0}, {0, 2}}
	for i, w := range want {
		if got[i].SizeBytes != w.size || got[i].RefCount != w.refs {
			t.Errorf("%s = %d bytes, %d containers, want %d and %d", got[i].Name, got[i].SizeBytes, got[i].RefCount, w.size, w.refs)
		}
	}
}
