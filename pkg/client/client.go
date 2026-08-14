// Package client is the typed HTTP client for the minernetes API
// server. Components (minelet, scheduler, controllers, the minectl CLI)
// never touch the store directly — hub-and-spoke means everything goes
// through the API server over HTTP, and this package is how.
package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/pedrosantosbr/minernetes/pkg/api"
)

// Client talks to a minernetes API server.
type Client struct {
	baseURL string
	httpc   *http.Client
}

// New creates a client for the API server at baseURL
// (e.g. "http://localhost:8080").
func New(baseURL string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpc:   &http.Client{Timeout: 10 * time.Second},
	}
}

// do performs one JSON request/response round trip. in (if non-nil) is
// marshaled as the request body; out (if non-nil) receives the decoded
// response. Error responses ({"error": "..."}) become Go errors.
func (c *Client) do(method, path string, in, out any) error {
	var body *bytes.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		body = bytes.NewReader(data)
	} else {
		body = bytes.NewReader(nil)
	}

	req, err := http.NewRequest(method, c.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpc.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		var apiErr struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&apiErr)
		if apiErr.Error == "" {
			apiErr.Error = http.StatusText(resp.StatusCode)
		}
		return fmt.Errorf("%s %s: %s (status %d)", method, path, apiErr.Error, resp.StatusCode)
	}

	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// ListPods returns all pods in the cluster.
func (c *Client) ListPods() ([]*api.Pod, error) {
	var out struct {
		Pods []*api.Pod `json:"pods"`
	}
	if err := c.do(http.MethodGet, "/pods", nil, &out); err != nil {
		return nil, err
	}
	return out.Pods, nil
}

// GetPod fetches one pod.
func (c *Client) GetPod(namespace, name string) (*api.Pod, error) {
	var pod api.Pod
	if err := c.do(http.MethodGet, "/pods/"+namespace+"/"+name, nil, &pod); err != nil {
		return nil, err
	}
	return &pod, nil
}

// CreatePod creates a pod and returns the server's version of it
// (with UID, CreatedAt and initial Status filled in).
func (c *Client) CreatePod(pod *api.Pod) (*api.Pod, error) {
	var created api.Pod
	if err := c.do(http.MethodPost, "/pods", pod, &created); err != nil {
		return nil, err
	}
	return &created, nil
}

// DeletePod deletes a pod.
func (c *Client) DeletePod(namespace, name string) error {
	return c.do(http.MethodDelete, "/pods/"+namespace+"/"+name, nil, nil)
}

// UpdatePodStatus replaces a pod's status (the kubelet's reporting channel).
func (c *Client) UpdatePodStatus(namespace, name string, status api.PodStatus) error {
	return c.do(http.MethodPut, "/pods/"+namespace+"/"+name+"/status", status, nil)
}

// RegisterNode upserts a node by name.
func (c *Client) RegisterNode(node *api.Node) (*api.Node, error) {
	var registered api.Node
	if err := c.do(http.MethodPost, "/nodes", node, &registered); err != nil {
		return nil, err
	}
	return &registered, nil
}

// GetNode fetches one node.
func (c *Client) GetNode(name string) (*api.Node, error) {
	var node api.Node
	if err := c.do(http.MethodGet, "/nodes/"+name, nil, &node); err != nil {
		return nil, err
	}
	return &node, nil
}
