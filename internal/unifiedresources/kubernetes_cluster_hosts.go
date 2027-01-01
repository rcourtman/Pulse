package unifiedresources

import "github.com/rcourtman/pulse-go-rewrite/internal/models"

// HostAgentsOnKubernetesNodes returns the IDs of the host agents that run on a
// cluster's nodes, matched as the nodes' resources are.
func HostAgentsOnKubernetesNodes(cluster models.KubernetesCluster, hosts []models.Host) []string {
	var ids []string
	for _, host := range linkedHostsForKubernetesCluster(cluster, buildKubernetesNodeHostLookup(hosts, cluster.TokenID)) {
		if host.ID != "" {
			ids = append(ids, host.ID)
		}
	}
	return ids
}
