package creds

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// Cloudflare writes DNS records for custom domains. The token needs Zone:Read and DNS:Edit
// on the domain's zone.
var Cloudflare = Provider{
	Name:     "cloudflare",
	EnvVar:   "CLOUDFLARE_API_TOKEN",
	TokenURL: "https://dash.cloudflare.com/profile/api-tokens (template \"Edit zone DNS\")",
	Validate: func(ctx context.Context, token string) error {
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.cloudflare.com/client/v4/user/tokens/verify", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		var body struct {
			Success bool `json:"success"`
			Result  struct {
				Status string `json:"status"`
			} `json:"result"`
		}
		if json.NewDecoder(resp.Body).Decode(&body); !body.Success || body.Result.Status != "active" {
			return fmt.Errorf("cloudflare rejected the token (HTTP %d)", resp.StatusCode)
		}
		return nil
	},
}
