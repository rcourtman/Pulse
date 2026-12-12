package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"
)

// GetNodeTimeZone reads the node's civil clock setting. Task logs print local
// wall times without an offset. Never substitute the monitor's local zone.
func (c *Client) GetNodeTimeZone(ctx context.Context, node string) (*time.Location, error) {
	if node == "" || node == "." || node == ".." {
		return nil, errors.New("missing node name")
	}
	resp, err := c.get(ctx, "/nodes/"+url.PathEscape(node)+"/time")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := readResponseBodyLimited(resp.Body)
	if err != nil {
		return nil, err
	}
	var result struct {
		Data struct {
			Zone string `json:"timezone"`
		} `json:"data"`
	}
	if err = json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	if result.Data.Zone == "" || result.Data.Zone == "Local" {
		return nil, errors.New("node did not supply a time zone")
	}
	return time.LoadLocation(result.Data.Zone)
}

func (cc *ClusterClient) GetNodeTimeZone(ctx context.Context, node string) (*time.Location, error) {
	var location *time.Location
	err := cc.executeWithFailover(ctx, func(c *Client) error {
		var err error
		location, err = c.GetNodeTimeZone(ctx, node)
		return err
	})
	return location, err
}
