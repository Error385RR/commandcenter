package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"commandcenter/internal/api"
	"commandcenter/internal/command"
	"commandcenter/internal/coordinator"
	"commandcenter/internal/device"
	"commandcenter/internal/local"
)

type ownerClient struct {
	http *http.Client
	base string
}

func newOwnerClient(socket string) *ownerClient {
	return &ownerClient{http: local.Client(socket), base: "http://commandcenter/v1"}
}

func (c *ownerClient) get(ctx context.Context, route string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+route, nil)
	if err != nil {
		return err
	}
	return c.do(req, out)
}

func (c *ownerClient) post(ctx context.Context, route string, input, out any) error {
	data, err := json.Marshal(input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+route, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, out)
}

func (c *ownerClient) do(req *http.Request, out any) error {
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var reply api.Reply
		_ = json.NewDecoder(res.Body).Decode(&reply)
		if reply.Error != "" {
			return errors.New(reply.Error)
		}
		return fmt.Errorf("Owner API returned %s", res.Status)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("decode Owner API response: %w", err)
	}
	return nil
}

func (c *ownerClient) devices(ctx context.Context) ([]device.Device, error) {
	var reply api.Reply
	if err := c.post(ctx, "/commands", api.Submit{Text: "device list"}, &reply); err != nil {
		return nil, err
	}
	if reply.Error != "" {
		return nil, errors.New(reply.Error)
	}
	data, err := json.Marshal(reply.Devices)
	if err != nil {
		return nil, err
	}
	var devices []device.Device
	if err := json.Unmarshal(data, &devices); err != nil {
		return nil, err
	}
	return devices, nil
}

func (c *ownerClient) peers(ctx context.Context) ([]coordinator.Peer, error) {
	var peers []coordinator.Peer
	return peers, c.get(ctx, "/admin/peers", &peers)
}

func (c *ownerClient) capabilities(ctx context.Context, id string) ([]coordinator.Declared, error) {
	var caps []coordinator.Declared
	route := "/admin/capabilities?device=" + url.QueryEscape(id)
	return caps, c.get(ctx, route, &caps)
}

func (c *ownerClient) history(ctx context.Context) ([]command.Command, error) {
	var history []command.Command
	return history, c.get(ctx, "/admin/history", &history)
}

func (c *ownerClient) submit(ctx context.Context, text string) (api.Reply, error) {
	var reply api.Reply
	err := c.post(ctx, "/commands", api.Submit{Text: text}, &reply)
	if err == nil && reply.Error != "" {
		err = errors.New(reply.Error)
	}
	return reply, err
}

func (c *ownerClient) command(ctx context.Context, id string) (api.Reply, error) {
	var reply api.Reply
	err := c.get(ctx, "/commands/"+url.PathEscape(id), &reply)
	if err == nil && reply.Error != "" {
		err = errors.New(reply.Error)
	}
	return reply, err
}

func (c *ownerClient) toggleGrant(ctx context.Context, id, capabilityName string, granted bool) error {
	path := "/admin/ungrant"
	if granted {
		path = "/admin/grant"
	}
	return c.post(ctx, path, api.Action{DeviceID: id, Value: capabilityName}, nil)
}

func (c *ownerClient) approve(ctx context.Context, id, keyPrefix string) error {
	return c.post(ctx, "/admin/approve", api.Action{DeviceID: id, Value: keyPrefix}, nil)
}

func (c *ownerClient) reject(ctx context.Context, id string) error {
	return c.post(ctx, "/admin/reject", api.Action{DeviceID: id}, nil)
}

func (c *ownerClient) allowRequests(ctx context.Context, duration string) error {
	return c.post(ctx, "/admin/allow-requests", api.Action{Value: duration}, nil)
}
