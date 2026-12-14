package creds

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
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

// Neon hosts postgres databases on cloud stages. An organization API key implies the
// organization, so slsv never asks for one.
var Neon = Provider{
	Name:     "neon",
	EnvVar:   "NEON_API_KEY",
	TokenURL: "https://console.neon.tech (Organization settings, API keys: create an organization API key)",
	Validate: func(ctx context.Context, token string) error {
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://console.neon.tech/api/v2/projects?limit=1", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		return rejected(req, "neon")
	},
}

// Upstash hosts caches on cloud stages. Its developer API authenticates with the account
// email and an API key, kept together as one token.
var Upstash = Provider{
	Name:     "upstash",
	EnvVar:   "UPSTASH_TOKEN",
	TokenURL: "https://console.upstash.com/account/api (create an API key, then enter <account email>:<api key>)",
	Validate: func(ctx context.Context, token string) error {
		email, key, ok := strings.Cut(token, ":")
		if !ok {
			return fmt.Errorf("enter it as <account email>:<api key>")
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.upstash.com/v2/redis/databases", nil)
		req.SetBasicAuth(email, key)
		return rejected(req, "upstash")
	},
}

// rejected sends req and fails only when the provider says the credentials are wrong.
func rejected(req *http.Request, provider string) error {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return fmt.Errorf("%s rejected the token (HTTP %d)", provider, resp.StatusCode)
	}
	return nil
}
