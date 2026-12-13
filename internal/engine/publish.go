package engine

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/pulumi/pulumi/sdk/v3/go/auto"
	"github.com/vincentri/slsv/internal/config"
)

// publishSites builds each static site with the deployed API URL in its env, uploads the
// changed files of its output, deletes the ones the build no longer makes, and invalidates
// its CDN when anything changed.
func publishSites(ctx context.Context, app config.App, dir, stage string, out Outputs, raw auto.OutputMap, w io.Writer) error {
	names := AWSSites(app, stage)
	if len(names) == 0 {
		return nil
	}
	cfg, err := AWSConfig(ctx, app)
	if err != nil {
		return err
	}
	bucketClient := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = os.Getenv("AWS_ENDPOINT_URL") != "" })
	for _, name := range names {
		site := app.Sites[name]
		root := filepath.Join(dir, site.Path)
		fmt.Fprintf(w, "\nsite %s: %s\n", name, site.Build)
		cmd := exec.CommandContext(ctx, "sh", "-c", site.Build)
		cmd.Dir, cmd.Stdout, cmd.Stderr = root, w, w
		cmd.Env = append(os.Environ(), SiteEnv(site, out.APIURL)...)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("sites.%s.build: %w", name, err)
		}
		bucket, _ := raw["site-"+name+".bucket"].Value.(string)
		if err := syncDir(ctx, bucketClient, bucket, filepath.Join(root, site.Output), w); err != nil {
			return fmt.Errorf("sites.%s: %w", name, err)
		}
		// Invalidate on every deploy, not only when files changed: an earlier deploy may have
		// synced and then failed to invalidate.
		dist, _ := raw["site-"+name+".distribution"].Value.(string)
		if dist == "" || (site.AWS != nil && site.AWS.Invalidate != nil && !*site.AWS.Invalidate) {
			continue
		}
		if _, err := cloudfront.NewFromConfig(cfg).CreateInvalidation(ctx, &cloudfront.CreateInvalidationInput{
			DistributionId: &dist,
			InvalidationBatch: &cftypes.InvalidationBatch{CallerReference: aws.String(fmt.Sprint(time.Now().UnixNano())),
				Paths: &cftypes.Paths{Quantity: aws.Int32(1), Items: []string{"/*"}}},
		}); err != nil {
			return fmt.Errorf("sites.%s: invalidating the CDN: %w", name, err)
		}
	}
	return nil
}

// SiteEnv is what a site's build and dev server get: its own env plus the API URL under the
// names each bundler exposes to browser code.
func SiteEnv(site config.Site, apiURL string) []string {
	var env []string
	for k, v := range site.Env {
		env = append(env, k+"="+v)
	}
	for _, k := range []string{"SLSV_API_URL", "VITE_SLSV_API_URL", "NEXT_PUBLIC_SLSV_API_URL"} {
		env = append(env, k+"="+apiURL)
	}
	return env
}

// syncDir makes bucket hold exactly the files under root, uploading only those whose MD5
// differs from the stored ETag.
func syncDir(ctx context.Context, c *s3.Client, bucket, root string, w io.Writer) error {
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return fmt.Errorf("output %s isn't a folder the build made", root)
	}
	stored := map[string]string{} // key -> ETag
	pages := s3.NewListObjectsV2Paginator(c, &s3.ListObjectsV2Input{Bucket: &bucket})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, o := range page.Contents {
			stored[aws.ToString(o.Key)] = strings.Trim(aws.ToString(o.ETag), `"`)
		}
	}
	uploaded := 0
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		key := filepath.ToSlash(rel)
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := md5.Sum(body)
		etag, had := stored[key]
		delete(stored, key)
		if had && etag == hex.EncodeToString(sum[:]) {
			return nil
		}
		typ := mime.TypeByExtension(filepath.Ext(p))
		if typ == "" {
			typ = "application/octet-stream"
		}
		cache := "public, max-age=86400"
		if strings.HasSuffix(key, ".html") {
			cache = "no-cache" // pages must pick up new asset names right away
		}
		uploaded++
		_, err = c.PutObject(ctx, &s3.PutObjectInput{Bucket: &bucket, Key: &key, Body: bytes.NewReader(body),
			ContentType: &typ, CacheControl: &cache})
		return err
	})
	if err != nil {
		return err
	}
	var stale []s3types.ObjectIdentifier
	for key := range stored {
		stale = append(stale, s3types.ObjectIdentifier{Key: aws.String(key)})
	}
	for len(stale) > 0 {
		batch := stale[:min(len(stale), 1000)]
		stale = stale[len(batch):]
		if _, err := c.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: &bucket, Delete: &s3types.Delete{Objects: batch}}); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "  %d uploaded, %d deleted\n", uploaded, len(stored))
	return nil
}
