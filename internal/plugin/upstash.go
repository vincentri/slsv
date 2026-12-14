package plugin

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/pulumi/pulumi-go-provider/infer"
)

// UpstashRedis is an Upstash Redis database (global, TLS always on).
type UpstashRedis struct{}

type UpstashRedisArgs struct {
	Name   string `pulumi:"name"`
	Region string `pulumi:"region"` // AWS region of the app: the database's primary region
}

type UpstashRedisState struct {
	UpstashRedisArgs
	DatabaseID string `pulumi:"databaseId"`
	URL        string `pulumi:"url" provider:"secret"`
}

func (*UpstashRedis) Annotate(a infer.Annotator) { a.SetToken("index", "UpstashRedis") }

// upstashRegions are the AWS primary regions Upstash offers.
var upstashRegions = []string{"us-east-1", "us-east-2", "us-west-1", "us-west-2", "ca-central-1", "eu-central-1",
	"eu-west-1", "eu-west-2", "sa-east-1", "ap-south-1", "ap-northeast-1", "ap-southeast-1", "ap-southeast-2", "af-south-1"}

type upstashDB struct {
	ID       string `json:"database_id"`
	Name     string `json:"database_name"`
	Endpoint string `json:"endpoint"`
	Port     int    `json:"port"`
	Password string `json:"password"`
}

// upstash is the developer API, authenticated by UPSTASH_TOKEN ("<email>:<api key>").
// SLSV_UPSTASH_API overrides the base URL (tests).
func upstash() (api, error) {
	token := os.Getenv("UPSTASH_TOKEN")
	if !strings.Contains(token, ":") {
		return api{}, errors.New("UPSTASH_TOKEN must be <account email>:<api key>")
	}
	return api{base: cmp.Or(os.Getenv("SLSV_UPSTASH_API"), "https://api.upstash.com/v2"),
		auth: "Basic " + base64.StdEncoding.EncodeToString([]byte(token))}, nil
}

func (*UpstashRedis) Create(ctx context.Context, req infer.CreateRequest[UpstashRedisArgs]) (infer.CreateResponse[UpstashRedisState], error) {
	in := req.Inputs
	if !slices.Contains(upstashRegions, in.Region) {
		return infer.CreateResponse[UpstashRedisState]{}, fmt.Errorf("Upstash has no database region %s; it offers %s", in.Region, strings.Join(upstashRegions, ", "))
	}
	if req.DryRun {
		return infer.CreateResponse[UpstashRedisState]{Output: UpstashRedisState{UpstashRedisArgs: in}}, nil
	}
	c, err := upstash()
	if err != nil {
		return infer.CreateResponse[UpstashRedisState]{}, err
	}
	// Adopt a database of this name: a create that failed after Upstash made it leaves one.
	var all []upstashDB
	if err := c.do(ctx, "GET", "/redis/databases", nil, &all); err != nil {
		return infer.CreateResponse[UpstashRedisState]{}, err
	}
	i := slices.IndexFunc(all, func(db upstashDB) bool { return db.Name == in.Name })
	var db upstashDB
	if i >= 0 {
		if err := c.do(ctx, "GET", "/redis/database/"+all[i].ID, nil, &db); err != nil {
			return infer.CreateResponse[UpstashRedisState]{}, err
		}
	} else if err := c.do(ctx, "POST", "/redis/database", map[string]any{
		"database_name": in.Name, "platform": "aws", "primary_region": in.Region, "tls": true,
	}, &db); err != nil {
		return infer.CreateResponse[UpstashRedisState]{}, err
	}
	if db.Password == "" {
		return infer.CreateResponse[UpstashRedisState]{}, fmt.Errorf("Upstash returned no password for %s: use an API key that isn't read-only, with credential protection off", in.Name)
	}
	host := db.Endpoint
	if !strings.Contains(host, ".") {
		host += ".upstash.io"
	}
	u := url.URL{Scheme: "rediss", User: url.UserPassword("default", db.Password), Host: fmt.Sprintf("%s:%d", host, db.Port)}
	return infer.CreateResponse[UpstashRedisState]{ID: db.ID, Output: UpstashRedisState{UpstashRedisArgs: in, DatabaseID: db.ID, URL: u.String()}}, nil
}

func (*UpstashRedis) Delete(ctx context.Context, req infer.DeleteRequest[UpstashRedisState]) (infer.DeleteResponse, error) {
	c, err := upstash()
	if err != nil {
		return infer.DeleteResponse{}, err
	}
	if err := c.do(ctx, "DELETE", "/redis/database/"+req.ID, nil, nil); err != nil && !errors.Is(err, errNotFound) {
		return infer.DeleteResponse{}, err
	}
	return infer.DeleteResponse{}, nil
}
