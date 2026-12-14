package plugin

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/auto"
	"github.com/pulumi/pulumi/sdk/v3/go/common/tokens"
	"github.com/pulumi/pulumi/sdk/v3/go/common/workspace"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/vincentri/slsv/internal/plugin/fakeapi"
)

func TestMain(m *testing.M) {
	if Serving() {
		if err := Serve("0.0.1"); err != nil {
			panic(err)
		}
		return
	}
	os.Exit(m.Run())
}

type created struct {
	pulumi.CustomResourceState
	URL pulumi.StringOutput `pulumi:"url"`
}

// The engine runs this test binary as the slsv plugin and drives both resources end to end.
func TestNeonAndUpstashThroughTheEngine(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the Pulumi engine")
	}
	f := &fakeapi.Server{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	proj := workspace.Project{Name: tokens.PackageName("plugintest"), Runtime: workspace.NewProjectRuntimeInfo("go", nil)}
	s, err := auto.UpsertStackInlineSource(ctx, "test", "plugintest", func(ctx *pulumi.Context) error {
		var db, cache created
		if err := ctx.RegisterResource("slsv:index:NeonDatabase", "orders", pulumi.Map{
			"project": pulumi.String("slsv-shop"), "branch": pulumi.String("prod-orders"),
			"database": pulumi.String("orders"), "region": pulumi.String("us-east-1"),
		}, &db, pulumi.AdditionalSecretOutputs([]string{"url"})); err != nil {
			return err
		}
		if err := ctx.RegisterResource("slsv:index:UpstashRedis", "cache", pulumi.Map{
			"name": pulumi.String("shop-prod-cache"), "region": pulumi.String("us-east-1"),
		}, &cache, pulumi.AdditionalSecretOutputs([]string{"url"})); err != nil {
			return err
		}
		ctx.Export("db", db.URL)
		ctx.Export("cache", cache.URL)
		return nil
	}, auto.Project(proj), auto.EnvVars(map[string]string{
		"PULUMI_BACKEND_URL": "file://" + t.TempDir(), "PULUMI_CONFIG_PASSPHRASE": "x",
		"PATH":         dir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"NEON_API_KEY": "nkey", "SLSV_NEON_API": srv.URL + "/neon",
		"UPSTASH_TOKEN": "me@example.com:ukey", "SLSV_UPSTASH_API": srv.URL + "/upstash",
	}))
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Up(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Outputs["db"]; got.Value != "postgresql://slsv:pw@ep-x-pooler.neon.tech/orders" || !got.Secret {
		t.Errorf("db url %+v (must be a secret)", got)
	}
	if got := res.Outputs["cache"]; got.Value != "rediss://default:pw@fun-cat-1234.upstash.io:6379" || !got.Secret {
		t.Errorf("cache url %+v", got)
	}
	if _, err := s.Destroy(ctx); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(f.Calls(), "\n")
	for _, want := range []string{"POST /neon/projects", "POST /neon/projects/p1/branches", "DELETE /neon/projects/p1/branches/br-1", "POST /upstash/redis/database", "DELETE /upstash/redis/database/db1"} {
		if !strings.Contains(all, want+"\n") && !strings.HasSuffix(all, want) {
			t.Errorf("missing call %s in:\n%s", want, all)
		}
	}
}
