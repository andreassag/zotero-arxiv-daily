// Recommend new arxiv papers of your interest weekly according to your Zotero library.
// Copyright (C) 2026  Andreas Sagen

// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.

// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package zotero

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/exTerEX/zotero-arxiv-daily/go/internal/config"
	"github.com/exTerEX/zotero-arxiv-daily/go/internal/model"
)

const maxResponseBytes = 10 << 20 // 10 MB safety cap

// Client is a client for the Zotero Web API.
type Client struct {
	httpClient *http.Client
	userID     string
	apiKey     string
	baseURL    string
}

// Option is a functional option for configuring the Client.
type Option func(*Client)

// WithHTTPClient configures a custom http.Client.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) {
		if httpClient != nil {
			c.httpClient = httpClient
		}
	}
}

// WithBaseURL overrides the default Zotero API URL prefix.
func WithBaseURL(baseURL string) Option {
	return func(c *Client) {
		c.baseURL = strings.TrimRight(baseURL, "/")
	}
}

// NewClient creates a new Zotero Client.
func NewClient(userID, apiKey string, opts ...Option) *Client {
	c := &Client{
		httpClient: &http.Client{Timeout: 30 * time.Second},
		userID:     userID,
		apiKey:     apiKey,
		baseURL:    strings.TrimRight(config.ZoteroBaseURL(), "/"),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

type collectionData struct {
	Name             string      `json:"name"`
	ParentCollection interface{} `json:"parentCollection"` // string or bool (false)
}

type collectionResponse struct {
	Key  string         `json:"key"`
	Data collectionData `json:"data"`
}

type itemData struct {
	Title        string   `json:"title"`
	AbstractNote string   `json:"abstractNote"`
	DateAdded    string   `json:"dateAdded"`
	Collections  []string `json:"collections"`
}

type itemResponse struct {
	Key  string   `json:"key"`
	Data itemData `json:"data"`
}

// FetchCorpus retrieves conference papers, journal articles, and preprints from the user's Zotero library,
// resolves collection paths, and filters out items with empty abstracts.
func (c *Client) FetchCorpus(ctx context.Context) ([]model.CorpusPaper, error) {
	collections, err := c.fetchAllCollections(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch collections: %w", err)
	}

	colMap := make(map[string]collectionResponse, len(collections))
	for _, col := range collections {
		colMap[col.Key] = col
	}

	var getCollectionPath func(string, map[string]bool) string
	getCollectionPath = func(key string, visited map[string]bool) string {
		if visited[key] {
			return ""
		}
		col, ok := colMap[key]
		if !ok {
			return ""
		}
		visited[key] = true

		if parentKey, ok := col.Data.ParentCollection.(string); ok && parentKey != "" {
			if parentPath := getCollectionPath(parentKey, visited); parentPath != "" {
				return parentPath + "/" + col.Data.Name
			}
		}
		return col.Data.Name
	}

	items, err := c.fetchAllItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch items: %w", err)
	}

	corpus := make([]model.CorpusPaper, 0, len(items))
	for _, item := range items {
		if item.Data.AbstractNote == "" {
			continue
		}

		var paths []string
		for _, colKey := range item.Data.Collections {
			if path := getCollectionPath(colKey, make(map[string]bool)); path != "" {
				paths = append(paths, path)
			}
		}

		addedDate, err := time.Parse(time.RFC3339, item.Data.DateAdded)
		if err != nil {
			addedDate = time.Now().UTC()
		}

		corpus = append(corpus, model.CorpusPaper{
			Title:     item.Data.Title,
			Abstract:  item.Data.AbstractNote,
			AddedDate: addedDate,
			Paths:     paths,
		})
	}

	return corpus, nil
}

func (c *Client) newRequest(ctx context.Context, targetURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Zotero-API-Key", c.apiKey)
	req.Header.Set("Zotero-API-Version", "3")
	return req, nil
}

func (c *Client) fetchAllCollections(ctx context.Context) ([]collectionResponse, error) {
	var allCollections []collectionResponse
	start := 0
	const limit = 100

	for {
		apiURL := fmt.Sprintf("%s/users/%s/collections?start=%d&limit=%d", c.baseURL, c.userID, start, limit)
		req, err := c.newRequest(ctx, apiURL)
		if err != nil {
			return nil, err
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, err
		}

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
			resp.Body.Close()
			return nil, fmt.Errorf("HTTP status %d fetching collections: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}

		var page []collectionResponse
		err = json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}

		if len(page) == 0 {
			break
		}

		allCollections = append(allCollections, page...)
		if len(page) < limit {
			break
		}
		start += len(page)
	}

	return allCollections, nil
}

func (c *Client) fetchAllItems(ctx context.Context) ([]itemResponse, error) {
	var allItems []itemResponse
	start := 0
	const limit = 100
	const itemTypes = "conferencePaper || journalArticle || preprint"

	for {
		u, err := url.Parse(c.baseURL)
		if err != nil {
			return nil, fmt.Errorf("failed to parse base URL: %w", err)
		}
		u.Path = strings.TrimRight(u.Path, "/") + fmt.Sprintf("/users/%s/items", c.userID)
		q := u.Query()
		q.Set("itemType", itemTypes)
		q.Set("start", strconv.Itoa(start))
		q.Set("limit", strconv.Itoa(limit))
		u.RawQuery = q.Encode()

		req, err := c.newRequest(ctx, u.String())
		if err != nil {
			return nil, err
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, err
		}

		totalResults := -1
		if h := resp.Header.Get("Total-Results"); h != "" {
			if tr, err := strconv.Atoi(h); err == nil {
				totalResults = tr
			}
		}

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
			resp.Body.Close()
			return nil, fmt.Errorf("HTTP status %d fetching items: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}

		var page []itemResponse
		err = json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}

		if len(page) == 0 {
			break
		}

		allItems = append(allItems, page...)
		if totalResults != -1 && len(allItems) >= totalResults {
			break
		}
		if len(page) < limit {
			break
		}
		start += len(page)
	}

	return allItems, nil
}
