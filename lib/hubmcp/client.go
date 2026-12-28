package hubmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/coder/agentapi/lib/instanceapi"
)

// maxAnswer is the longest answer read from the hub.
const maxAnswer = 4 << 20

// Client asks the hub a machine joined.
type Client struct {
	// HubURL is the hub's webhook URL, as agentapi hub join wrote it.
	HubURL string
	// Machine and Key are the machine's name and its own key on the hub.
	Machine, Key string
	HTTP         *http.Client
}

// Ask sends query and returns the hub's answer, JSON; the error of a
// refused one is the hub's reason.
func (c *Client) Ask(ctx context.Context, query instanceapi.AgentQuery) (json.RawMessage, error) {
	query.Machine = c.Machine
	body, err := json.Marshal(query)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(strings.TrimSuffix(c.HubURL, "/"), "/hooks")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+instanceapi.AgentQueryPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	instanceapi.SignRequest(req, c.Key, body)
	req.Header.Set(instanceapi.HeaderEvent, instanceapi.AgentQueryEvent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the hub didn't answer: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, fmt.Errorf("read the hub's answer: %w", err)
	}
	if resp.StatusCode == http.StatusOK && json.Valid(data) {
		return data, nil
	}
	var refusal struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(data, &refusal)
	switch {
	case refusal.Error != "":
		return nil, errors.New(refusal.Error)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		return nil, errors.New("the hub is too old to look tasks up: update it")
	default:
		return nil, fmt.Errorf("the hub answered %s", resp.Status)
	}
}
