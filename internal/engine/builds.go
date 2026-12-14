package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/vincentri/slsv/internal/config"
)

// Every cloud deploy keeps its function zips in the stage's state bucket, under
// builds/<stage>/<id>/<function>.zip, so `slsv rollback` can redeploy one without rebuilding.
// ponytail: function code only (SLSV-20); workers and sites stay as deployed.
const keepBuilds = 10

func buildStore(ctx context.Context, app config.App) (*s3.Client, string, error) {
	c, err := cloudState(ctx, app)
	if err != nil {
		return nil, "", err
	}
	cfg, err := AWSConfig(ctx, app)
	if err != nil {
		return nil, "", err
	}
	return s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = os.Getenv("AWS_ENDPOINT_URL") != "" }), c.bucket, nil
}

func buildsPrefix(stage string) string { return "builds/" + stage + "/" }

// saveBuild stores a deploy's function zips and drops all but the newest keepBuilds builds.
func saveBuild(ctx context.Context, app config.App, stage string, artifacts map[string]string) error {
	c, bucket, err := buildStore(ctx, app)
	if err != nil {
		return err
	}
	id := time.Now().UTC().Format("20060102-150405.000") // sorts by time
	for name, p := range artifacts {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		_, err = c.PutObject(ctx, &s3.PutObjectInput{Bucket: &bucket, Key: aws.String(buildsPrefix(stage) + id + "/" + name + ".zip"), Body: f})
		f.Close()
		if err != nil {
			return err
		}
	}
	ids, err := listBuilds(ctx, c, bucket, stage)
	if err != nil {
		return err
	}
	for _, old := range ids[min(len(ids), keepBuilds):] {
		if err := deleteBuild(ctx, c, bucket, stage, old); err != nil {
			return err
		}
	}
	return nil
}

func deleteBuild(ctx context.Context, c *s3.Client, bucket, stage, id string) error {
	keys, err := buildKeys(ctx, c, bucket, stage, id)
	if err != nil {
		return err
	}
	var objs []types.ObjectIdentifier
	for _, k := range keys {
		objs = append(objs, types.ObjectIdentifier{Key: aws.String(k)})
	}
	_, err = c.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: &bucket, Delete: &types.Delete{Objects: objs}})
	return err
}

// deleteBuilds removes every kept build of a stage (its destroy).
func deleteBuilds(ctx context.Context, app config.App, stage string) error {
	c, bucket, err := buildStore(ctx, app)
	if err != nil {
		return err
	}
	ids, err := listBuilds(ctx, c, bucket, stage)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := deleteBuild(ctx, c, bucket, stage, id); err != nil {
			return err
		}
	}
	return nil
}

// Builds lists a stage's kept builds, newest first.
func Builds(ctx context.Context, app config.App, stage string) ([]string, error) {
	c, bucket, err := buildStore(ctx, app)
	if err != nil {
		return nil, err
	}
	return listBuilds(ctx, c, bucket, stage)
}

func listBuilds(ctx context.Context, c *s3.Client, bucket, stage string) ([]string, error) {
	var ids []string
	p := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: &bucket, Prefix: aws.String(buildsPrefix(stage)), Delimiter: aws.String("/")})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, cp := range page.CommonPrefixes {
			ids = append(ids, strings.TrimSuffix(strings.TrimPrefix(aws.ToString(cp.Prefix), buildsPrefix(stage)), "/"))
		}
	}
	slices.Sort(ids)
	slices.Reverse(ids)
	return ids, nil
}

func buildKeys(ctx context.Context, c *s3.Client, bucket, stage, id string) ([]string, error) {
	var keys []string
	p := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: &bucket, Prefix: aws.String(buildsPrefix(stage) + id + "/")})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, o := range page.Contents {
			keys = append(keys, aws.ToString(o.Key))
		}
	}
	return keys, nil
}

// Rollback redeploys the function code of build `to` (default: the one before the latest)
// with the current slsv.yml. Data, infrastructure config, workers and sites are untouched.
func Rollback(ctx context.Context, app config.App, dir, stage, to string, w io.Writer) (Outputs, error) {
	c, bucket, err := buildStore(ctx, app)
	if err != nil {
		return Outputs{}, err
	}
	ids, err := listBuilds(ctx, c, bucket, stage)
	if err != nil {
		return Outputs{}, err
	}
	switch {
	case to == "" && len(ids) < 2:
		return Outputs{}, fmt.Errorf("stage %s has no earlier build to roll back to", stage)
	case to == "":
		to = ids[1]
	case !slices.Contains(ids, to):
		return Outputs{}, fmt.Errorf("no build %q on stage %s; kept builds, newest first: %s", to, stage, strings.Join(ids, ", "))
	}
	keys, err := buildKeys(ctx, c, bucket, stage, to)
	if err != nil {
		return Outputs{}, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Outputs{}, err
	}
	out := filepath.Join(abs, ".slsv", "rollback", to)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return Outputs{}, err
	}
	artifacts := map[string]string{}
	for _, k := range keys {
		name := strings.TrimSuffix(filepath.Base(k), ".zip")
		obj, err := c.GetObject(ctx, &s3.GetObjectInput{Bucket: &bucket, Key: aws.String(k)})
		if err != nil {
			return Outputs{}, err
		}
		b, err := io.ReadAll(obj.Body)
		obj.Body.Close()
		if err != nil {
			return Outputs{}, err
		}
		artifacts[name] = filepath.Join(out, name+".zip")
		if err := os.WriteFile(artifacts[name], b, 0o644); err != nil {
			return Outputs{}, err
		}
	}
	for name := range app.Functions {
		if _, ok := artifacts[name]; !ok {
			return Outputs{}, fmt.Errorf("function %s isn't in build %s (it was added later): deploy instead", name, to)
		}
	}
	fmt.Fprintf(w, "rolling back function code to build %s (data, infrastructure, workers and sites stay as they are)\n", to)
	o, _, err := deployCode(ctx, app, dir, stage, false, artifacts, w)
	return o, err
}
