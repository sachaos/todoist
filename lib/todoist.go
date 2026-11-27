package todoist

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/ioutil"
	"log"
	"net/http"
	"net/url"
	"path"
	"strings"
)

type Config struct {
	AccessToken    string
	DebugMode      bool
	Color          bool
	DateFormat     string
	DateTimeFormat string
}

type Client struct {
	http.Client
	config *Config
	Store  *Store
}

func NewClient(config *Config) *Client {
	return &Client{
		Client: *http.DefaultClient,
		config: config,
	}
}

func (c *Client) Log(format string, v ...interface{}) {
	if c.config.DebugMode {
		log.Printf(format, v...)
	}
}

func (c *Client) doApi(ctx context.Context, method string, uri string, params url.Values, res interface{}) error {
	c.Log("=== doAPi: called ===")
	u, err := url.Parse(Server)
	if err != nil {
		return err
	}
	u.Path = path.Join(u.Path, uri)

	c.Log("config - color:%t debug:%t shortdatetimeformat:%s shortdateformat:%s", c.config.Color, c.config.DebugMode, c.config.DateTimeFormat, c.config.DateFormat)

	var body io.Reader
	if method == http.MethodGet {
		u.RawQuery = params.Encode()
	} else {
		body = strings.NewReader(params.Encode())
	}

	req, err := http.NewRequest(method, u.String(), body)
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+c.config.AccessToken)
	req = req.WithContext(ctx)

	c.Log("request.URL: %s", req.URL)
	marshaled, err := json.Marshal(params)

	if err != nil {
		return err
	}
	c.Log("params: %s", marshaled)

	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	c.Log("resp status code: %s", resp.Status)

	respBody, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	respBodyJson, err := json.Marshal(string(respBody))
	if err != nil {
		return err
	}

	c.Log("resp body: %s", respBodyJson)

	if resp.StatusCode != http.StatusOK {
		err := ParseAPIError("bad request", resp)
		c.Log("%s", err.Error())
		return err
	} else if res == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(&res)
}

func (c *Client) doRestApi(ctx context.Context, method string, uri string, body interface{}, res interface{}) error {
	c.Log("doRestApi: called")
	u, err := url.Parse(Server)
	if err != nil {
		return err
	}
	u.Path = path.Join(u.Path, uri)

	c.Log("config: %#v", c.config)

	var bodyReader io.Reader
	if body != nil {
		jsonData, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = strings.NewReader(string(jsonData))
	}

	req, err := http.NewRequest(method, u.String(), bodyReader)
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.config.AccessToken)
	req = req.WithContext(ctx)

	c.Log("request: %#v", req)
	c.Log("request.URL: %#v", req.URL)

	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	c.Log("response: %#v", resp)

	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		err := ParseAPIError("bad request", resp)
		c.Log("%s", err.Error())
		return err
	} else if res == nil {
		return nil
	}
	return json.Unmarshal(respBody, &res)

}

type ExecResult struct {
	SyncToken     string                 `json:"sync_token"`
	SyncStatus    map[string]interface{} `json:"sync_status"`
	TempIdMapping interface{}            `json:"temp_id_mapping"`
}

func (c *Client) ExecCommands(ctx context.Context, commands Commands) error {
	var r ExecResult
	params := commands.UrlValues()
	if c.Store != nil && c.Store.SyncToken != "" {
		params.Set("sync_token", c.Store.SyncToken)
	} else {
		params.Set("sync_token", "*")
	}

	if err := c.doApi(ctx, http.MethodPost, "sync", params, &r); err != nil {
		return err
	}

	for _, command := range commands {
		status, ok := r.SyncStatus[command.UUID]
		if !ok {
			continue
		}

		if status != "ok" {
			return fmt.Errorf("command %s failed: %v", command.Type, status)
		}
	}

	return nil
}

func (c *Client) QuickCommand(ctx context.Context, text string) error {
	var item Item

	body := map[string]interface{}{
		"text": text,
	}

	return c.doRestApi(ctx, http.MethodPost, "tasks/quick", body, &item)
}

func (c *Client) Sync(ctx context.Context) error {
	params := url.Values{"sync_token": {"*"}, "resource_types": {"[\"all\"]"}}

	// Decode into a fresh store: decoding into the cache-populated store
	// merges each incoming item into whatever item previously occupied the
	// same slice index, and null fields (e.g. section_id) keep stale values.
	store := Store{}
	err := c.doApi(ctx, http.MethodPost, "sync", params, &store)
	if err != nil {
		return err
	}
	if c.Store == nil {
		c.Store = &store
	} else {
		*c.Store = store
	}
	c.Store.SchemaVersion = CurrentSchemaVersion
	c.Store.ConstructItemTree()
	return nil
}

func (c *Client) CompleteItemIDByPrefix(prefix string) (id string, err error) {
	var matchid string = ""
	for _, cmpid := range c.Store.Items {
		if strings.HasPrefix(cmpid.GetID(), prefix) {
			if matchid != "" {
				// Ambiguous prefix, return converted input instead
				return prefix, nil
			} else {
				matchid = cmpid.GetID()
			}
		}
	}
	if matchid != "" {
		return matchid, nil
	} else {
		return prefix, nil
	}
}
