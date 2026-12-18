package client

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/Askrike/ent/internal/api"
)

const templatesPath = "/api/v1/templates"

func templatePath(id string) string {
	return templatesPath + "/" + url.PathEscape(id)
}

func (c *Client) ListTemplates(ctx context.Context) ([]api.Template, error) {
	var out []api.Template
	return out, c.Do(ctx, http.MethodGet, templatesPath, nil, &out)
}

func (c *Client) GetTemplate(ctx context.Context, id string) (api.Template, error) {
	var out api.Template
	return out, c.Do(ctx, http.MethodGet, templatePath(id), nil, &out)
}

func (c *Client) SaveTemplate(ctx context.Context, req api.SaveTemplateRequest) (api.Template, error) {
	var out api.Template
	return out, c.Do(ctx, http.MethodPost, templatesPath, req, &out)
}

func (c *Client) DeleteTemplate(ctx context.Context, id string) error {
	return c.Do(ctx, http.MethodDelete, templatePath(id), nil, nil)
}

func (c *Client) WaitForTemplate(ctx context.Context, tpl api.Template, interval time.Duration) (api.Template, error) {
	for tpl.State == api.TemplateSaving {
		select {
		case <-ctx.Done():
			return tpl, ctx.Err()
		case <-time.After(interval):
		}
		next, err := c.GetTemplate(ctx, tpl.ID)
		if err != nil {
			return tpl, err
		}
		tpl = next
	}
	return tpl, nil
}

func (c *Client) ListSizes(ctx context.Context) ([]api.Size, error) {
	var out []api.Size
	return out, c.Do(ctx, http.MethodGet, "/api/v1/sizes", nil, &out)
}
