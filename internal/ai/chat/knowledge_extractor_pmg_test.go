package chat

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// An answer covering several gateways must not be remembered as no mail at all.
func TestPMGFactsCoverEveryGateway(t *testing.T) {
	facts := extractPMGFacts(map[string]interface{}{"type": "queues"}, `{"instances":[
		{"instance":"mx1","queues":[{"node":"a","total":0,"deferred":0}]},
		{"instance":"mx2","queues":[{"node":"b","total":9,"deferred":5}]}]}`)
	require.Len(t, facts, 1)
	require.Equal(t, "pmg_queues:queried", facts[0].Key)
	require.Equal(t, "mx1: 1 nodes, 0 queued, 0 deferred; mx2: 1 nodes, 9 queued, 5 deferred", facts[0].Value)
}
