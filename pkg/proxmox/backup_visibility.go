package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// CanListBackups reports whether this login may see the backups on a storage.
// Proxmox answers a content listing with HTTP 200 and leaves out the volumes
// the login has no rights to, so an empty listing alone does not show that a
// storage holds no backups. Backups need Datastore.Allocate on the storage, or
// Datastore.AllocateSpace there together with VM.Backup on the guest.
//
// A server without the permissions endpoint gives no reason to doubt its
// listing, so that answer is true.
func (c *Client) CanListBackups(ctx context.Context, storage string) (bool, error) {
	granted, err := c.effectivePrivileges(ctx, "/storage/"+storage)
	if err != nil {
		if status, known := APIErrorStatus(err); known && (status == http.StatusBadRequest ||
			status == http.StatusNotFound || status == http.StatusNotImplemented) {
			return true, nil
		}
		return false, err
	}
	if _, ok := granted["Datastore.Allocate"]; ok {
		return true, nil
	}
	if _, ok := granted["Datastore.AllocateSpace"]; !ok {
		return false, nil
	}
	guests, err := c.effectivePrivileges(ctx, "/vms")
	if err != nil {
		return false, err
	}
	// Without propagation the privilege stops at /vms and covers no guest.
	return guests["VM.Backup"], nil
}

// effectivePrivileges returns the privileges this login holds on one path. A
// listed privilege is held; its value says whether it also reaches child paths.
func (c *Client) effectivePrivileges(ctx context.Context, path string) (map[string]bool, error) {
	resp, err := c.get(ctx, "/access/permissions?path="+url.QueryEscape(path))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := readResponseBodyLimited(resp.Body)
	if err != nil {
		return nil, err
	}
	var result struct {
		Data map[string]map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil || result.Data == nil {
		return nil, errors.New("invalid Proxmox permissions response")
	}
	granted := make(map[string]bool, len(result.Data[path]))
	for privilege, propagates := range result.Data[path] {
		granted[privilege] = strings.Trim(string(propagates), `"`) == "1"
	}
	return granted, nil
}

// CanListBackups answers for the cluster member that handles the request;
// permissions are cluster-wide.
func (cc *ClusterClient) CanListBackups(ctx context.Context, storage string) (bool, error) {
	var allowed bool
	err := cc.executeWithFailover(ctx, func(client *Client) error {
		result, err := client.CanListBackups(ctx, storage)
		if err != nil {
			return err
		}
		allowed = result
		return nil
	})
	return allowed, err
}
