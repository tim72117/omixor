package client

import (
	"strconv"

	"omixor-core/model"
)

// 動態牆(見 core/api/activity.go)

func (c *Client) activity(org string) string { return "/api/orgs/" + esc(org) + "/activity" }

func (c *Client) ListActivity(org string, q model.ActivityQuery) (*model.ActivityPage, error) {
	var x model.ActivityPage
	path := c.activity(org) + "?before=" + strconv.FormatInt(q.Before, 10) + "&limit=" + strconv.Itoa(q.Limit)
	return &x, c.Do("GET", path, nil, &x)
}

func (c *Client) PostActivity(org string, in model.ActivityInput) (*model.ActivityItem, error) {
	var x model.ActivityItem
	return &x, c.Do("POST", c.activity(org), in, &x)
}
