package proxmox

import (
	"context"
	"net/url"
	"strings"
)

// PackageListRefreshFailed reports whether the node's last finished package
// list refresh ended in an error. Proxmox refreshes the lists once a day as an
// "aptupdate" task. When that fails, for example because the enterprise
// repository is set up without a subscription, /apt/update still answers from
// the old lists. No visible task, or one without a clear result, is not a
// failure.
func (c *Client) PackageListRefreshFailed(ctx context.Context, node string) (bool, error) {
	resp, err := c.get(ctx, "/nodes/"+url.PathEscape(node)+"/tasks?typefilter=aptupdate&limit=1")
	if err != nil {
		return false, err
	}
	tasks, err := readBackupTaskInventory(resp, node)
	if err != nil || len(tasks) == 0 {
		return false, err
	}
	task := tasks[0]
	if task.Type != "aptupdate" || task.EndTime == 0 {
		return false, nil
	}
	switch status := strings.TrimSpace(task.Status); {
	case status == "", status == "OK", status == "unexpected status", strings.HasPrefix(status, "WARNINGS: "):
		return false, nil
	}
	return true, nil
}

// PackageListRefreshFailed reads the node's last refresh through any reachable
// cluster member.
func (cc *ClusterClient) PackageListRefreshFailed(ctx context.Context, node string) (bool, error) {
	var failed bool
	err := cc.executeWithFailover(ctx, func(client *Client) error {
		var err error
		failed, err = client.PackageListRefreshFailed(ctx, node)
		return err
	})
	return failed, err
}
