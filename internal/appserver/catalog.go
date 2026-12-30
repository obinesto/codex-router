package appserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"

	"codex-router/internal/routing"
)

type catalogRequest struct {
	id    string
	reply chan json.RawMessage
}

func (a *adapter) validateProviderRoute(ctx context.Context, child io.Writer, version, provider string, selection route) error {
	catalog, err := a.readCatalog(ctx, child, version, provider, selection.Model)
	if err != nil {
		return err
	}
	if catalog.Supports(selection) {
		return nil
	}
	if len(catalog.Models) != 0 && catalog.Models[len(catalog.Models)-1].ID == selection.Model {
		return errors.New("Codex does not advertise effort for the configured model")
	}
	return errors.New("Codex does not advertise model for this route")
}

func (a *adapter) readCatalog(ctx context.Context, child io.Writer, version, provider, target string) (routing.Catalog, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	catalog := routing.Catalog{Provider: provider, DiscoveredAt: time.Now().UTC()}
	var cursor string
	for range 10 {
		params := map[string]any{"limit": 100}
		if provider != "" {
			params["modelProvider"] = provider
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		result, err := a.catalogPage(ctx, child, version, params)
		if err != nil {
			return routing.Catalog{}, err
		}
		var page struct {
			Data []struct {
				Model           string                `json:"model"`
				Hidden          bool                  `json:"hidden"`
				InputModalities []string              `json:"inputModalities"`
				ServiceTiers    []struct{ ID string } `json:"serviceTiers"`
				Efforts         []struct {
					Effort string `json:"reasoningEffort"`
				} `json:"supportedReasoningEfforts"`
			} `json:"data"`
			Cursor string `json:"nextCursor"`
		}
		if json.Unmarshal(result, &page) != nil || page.Data == nil {
			return routing.Catalog{}, errors.New("Codex did not return a usable model list for this route")
		}
		for _, model := range page.Data {
			if model.Hidden || !routing.Token(model.Model) {
				continue
			}
			entry := routing.Model{ID: model.Model, Provider: provider, Available: true, Entitlement: "unknown", Source: routing.Discovered}
			entry.InputModalities = model.InputModalities
			for _, tier := range model.ServiceTiers {
				if routing.Token(tier.ID) {
					entry.ServiceTiers = append(entry.ServiceTiers, tier.ID)
				}
			}
			for _, effort := range model.Efforts {
				if routing.Token(effort.Effort) {
					entry.Efforts = append(entry.Efforts, effort.Effort)
				}
			}
			catalog.Models = append(catalog.Models, entry)
			if target != "" && model.Model == target {
				return catalog, nil
			}
		}
		if page.Cursor == "" {
			return catalog, nil
		}
		if page.Cursor == cursor {
			break
		}
		cursor = page.Cursor
	}
	return routing.Catalog{}, errors.New("could not validate route within Codex model list pagination limit")
}

func (a *adapter) catalogPage(ctx context.Context, child io.Writer, version string, params map[string]any) (json.RawMessage, error) {
	if ctx.Err() != nil {
		return nil, errors.New("timed out validating route with Codex model/list")
	}
	a.sequence++
	request := &catalogRequest{a.privatePrefix + strconv.FormatUint(a.sequence, 10), make(chan json.RawMessage, 1)}
	a.mu.Lock()
	a.pending = request
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.pending = nil
		a.mu.Unlock()
	}()
	message := map[string]any{"id": request.id, "method": "model/list", "params": params}
	if version != "" {
		message["jsonrpc"] = version
	}
	if err := writeJSONLine(child, message); err != nil {
		return nil, errors.New("could not request model list from Codex")
	}
	select {
	case reply := <-request.reply:
		return reply, nil
	case <-ctx.Done():
		return nil, errors.New("timed out validating route with Codex model/list")
	}
}
