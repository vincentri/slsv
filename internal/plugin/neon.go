package plugin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/pulumi/pulumi-go-provider/infer"
)

// NeonDatabase is a Postgres database on its own Neon branch. One Neon project per app holds
// a branch per stage and database, so stages never share data. The project itself is left in
// place on delete: other stages live in it.
type NeonDatabase struct{}

type NeonDatabaseArgs struct {
	Project  string `pulumi:"project"`  // project name, slsv-<app>
	Branch   string `pulumi:"branch"`   // <stage>-<database>
	Database string `pulumi:"database"` // SQL database name
	Region   string `pulumi:"region"`   // AWS region of the app
}

type NeonDatabaseState struct {
	NeonDatabaseArgs
	ProjectID string `pulumi:"projectId"`
	BranchID  string `pulumi:"branchId"`
	URL       string `pulumi:"url" provider:"secret"`
}

func (*NeonDatabase) Annotate(a infer.Annotator) { a.SetToken("index", "NeonDatabase") }

// neonRole owns every database slsv creates in its projects.
const neonRole = "slsv"

// neonRegions are the AWS regions Neon offers new projects in.
var neonRegions = []string{"us-east-1", "us-east-2", "us-west-2", "eu-central-1", "eu-west-2", "sa-east-1", "ap-southeast-1", "ap-southeast-2"}

// neon is the v2 API, authenticated by NEON_API_KEY (an organization key, so the
// organization is implied). SLSV_NEON_API overrides the base URL (tests).
func neon() (api, error) {
	key := os.Getenv("NEON_API_KEY")
	if key == "" {
		return api{}, errors.New("NEON_API_KEY is not set")
	}
	return api{base: cmp.Or(os.Getenv("SLSV_NEON_API"), "https://console.neon.tech/api/v2"), auth: "Bearer " + key}, nil
}

type neonOps struct {
	Operations []struct {
		ID string `json:"id"`
	} `json:"operations"`
}

// neonWait blocks until every operation finished: Neon refuses connections (and some calls) while
// a branch's compute is still starting.
func neonWait(ctx context.Context, c api, project string, ops neonOps) error {
	deadline := time.Now().Add(5 * time.Minute)
	for _, op := range ops.Operations {
		for {
			var got struct {
				Operation struct {
					Status, Error string
				} `json:"operation"`
			}
			if err := c.do(ctx, "GET", "/projects/"+project+"/operations/"+op.ID, nil, &got); err != nil {
				return err
			}
			switch got.Operation.Status {
			case "finished", "skipped":
			case "failed", "error", "cancelled":
				return fmt.Errorf("neon operation %s %s: %s", op.ID, got.Operation.Status, got.Operation.Error)
			default:
				if time.Now().After(deadline) {
					return fmt.Errorf("neon operation %s still %s after 5 minutes", op.ID, got.Operation.Status)
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(2 * time.Second):
				}
				continue
			}
			break
		}
	}
	return nil
}

func (*NeonDatabase) Create(ctx context.Context, req infer.CreateRequest[NeonDatabaseArgs]) (infer.CreateResponse[NeonDatabaseState], error) {
	in := req.Inputs
	fail := func(err error) (infer.CreateResponse[NeonDatabaseState], error) {
		return infer.CreateResponse[NeonDatabaseState]{}, err
	}
	if !slices.Contains(neonRegions, in.Region) {
		return fail(fmt.Errorf("Neon has no region %s; it offers %s", in.Region, strings.Join(neonRegions, ", ")))
	}
	if req.DryRun {
		return infer.CreateResponse[NeonDatabaseState]{Output: NeonDatabaseState{NeonDatabaseArgs: in}}, nil
	}
	c, err := neon()
	if err != nil {
		return fail(err)
	}
	project, err := neonProject(ctx, c, in)
	if err != nil {
		return fail(err)
	}
	branch, err := neonBranch(ctx, c, project, in.Branch)
	if err != nil {
		return fail(err)
	}
	dbPath := "/projects/" + project + "/branches/" + branch + "/databases"
	switch err := c.do(ctx, "GET", dbPath+"/"+url.PathEscape(in.Database), nil, nil); {
	case errors.Is(err, errNotFound):
		var db neonOps
		if err := c.do(ctx, "POST", dbPath, map[string]any{"database": map[string]string{"name": in.Database, "owner_name": neonRole}}, &db); err != nil {
			return fail(err)
		}
		if err := neonWait(ctx, c, project, db); err != nil {
			return fail(err)
		}
	case err != nil:
		return fail(err)
	} // else adopted: a branch that already holds the database
	var uri struct {
		URI string `json:"uri"`
	}
	q := url.Values{"branch_id": {branch}, "database_name": {in.Database}, "role_name": {neonRole}, "pooled": {"true"}}
	if err := c.do(ctx, "GET", "/projects/"+project+"/connection_uri?"+q.Encode(), nil, &uri); err != nil {
		return fail(err)
	}
	return infer.CreateResponse[NeonDatabaseState]{ID: branch, Output: NeonDatabaseState{NeonDatabaseArgs: in, ProjectID: project, BranchID: branch, URL: uri.URI}}, nil
}

// neonProject finds the app's project by name or creates it.
func neonProject(ctx context.Context, c api, in NeonDatabaseArgs) (string, error) {
	var list struct {
		Projects []struct{ ID, Name string } `json:"projects"`
	}
	if err := c.do(ctx, "GET", "/projects?limit=400&search="+url.QueryEscape(in.Project), nil, &list); err != nil {
		return "", err
	}
	for _, p := range list.Projects {
		if p.Name == in.Project {
			return p.ID, nil
		}
	}
	var created struct {
		neonOps
		Project struct{ ID string } `json:"project"`
	}
	if err := c.do(ctx, "POST", "/projects", map[string]any{"project": map[string]any{
		"name": in.Project, "region_id": "aws-" + in.Region, "branch": map[string]string{"role_name": neonRole},
	}}, &created); err != nil {
		return "", err
	}
	return created.Project.ID, neonWait(ctx, c, created.Project.ID, created.neonOps)
}

// neonBranch finds the branch by name or creates it with a read-write compute.
func neonBranch(ctx context.Context, c api, project, name string) (string, error) {
	var list struct {
		Branches []struct{ ID, Name string } `json:"branches"`
	}
	if err := c.do(ctx, "GET", "/projects/"+project+"/branches?search="+url.QueryEscape(name), nil, &list); err != nil {
		return "", err
	}
	for _, b := range list.Branches {
		if b.Name == name {
			return b.ID, nil
		}
	}
	var created struct {
		neonOps
		Branch struct{ ID string } `json:"branch"`
	}
	if err := c.do(ctx, "POST", "/projects/"+project+"/branches", map[string]any{
		"branch": map[string]string{"name": name}, "endpoints": []map[string]string{{"type": "read_write"}},
	}, &created); err != nil {
		return "", err
	}
	return created.Branch.ID, neonWait(ctx, c, project, created.neonOps)
}

// Delete removes the database's branch, and with it the data.
func (*NeonDatabase) Delete(ctx context.Context, req infer.DeleteRequest[NeonDatabaseState]) (infer.DeleteResponse, error) {
	c, err := neon()
	if err != nil {
		return infer.DeleteResponse{}, err
	}
	err = c.do(ctx, "DELETE", "/projects/"+req.State.ProjectID+"/branches/"+req.State.BranchID, nil, nil)
	if err != nil && !errors.Is(err, errNotFound) {
		return infer.DeleteResponse{}, err
	}
	return infer.DeleteResponse{}, nil
}
