package engine

import (
	"cmp"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudfront"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/s3"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/vincentri/slsv/internal/config"
)

// AWSSites are the sites served from S3 on cloud stages (ADR 0005: static only). The local
// stage runs each site's dev server instead; vercel sites belong to SLSV-9.
func AWSSites(app config.App, stage string) []string {
	if stage == "local" {
		return nil
	}
	var out []string
	for _, name := range sortedKeys(app.Sites) {
		if cmp.Or(app.Sites[name].Provider, app.Provider) == "aws" {
			out = append(out, name)
		}
	}
	return out
}

// sites creates where each static site is served. The files themselves are uploaded after
// the deploy (see publishSites): the build needs the deployed API URL.
func (d *deployer) sites() error {
	for _, name := range AWSSites(d.app, d.stage) {
		site := d.app.Sites[name]
		id := "site-" + name
		bucket, err := s3.NewBucket(d.ctx, id, &s3.BucketArgs{Bucket: pulumi.String(d.name(id)), ForceDestroy: pulumi.Bool(true)}, d.opts...)
		if err != nil {
			return err
		}
		d.ctx.Export(id+".bucket", bucket.Bucket)
		aws := site.AWS
		if aws == nil {
			aws = &config.SiteAWS{}
		}
		if !aws.CloudFront && site.Domain == "" {
			if err := d.websiteBucket(id, bucket); err != nil {
				return err
			}
			continue
		}
		if err := d.cdn(id, site, *aws, bucket); err != nil {
			return err
		}
	}
	return nil
}

// websiteBucket serves bucket over plain HTTP from S3 website hosting, readable by anyone.
func (d *deployer) websiteBucket(id string, bucket *s3.Bucket) error {
	block, err := s3.NewBucketPublicAccessBlock(d.ctx, id, &s3.BucketPublicAccessBlockArgs{Bucket: bucket.ID()}, d.opts...)
	if err != nil {
		return err
	}
	web, err := s3.NewBucketWebsiteConfiguration(d.ctx, id, &s3.BucketWebsiteConfigurationArgs{
		Bucket:        bucket.ID(),
		IndexDocument: &s3.BucketWebsiteConfigurationIndexDocumentArgs{Suffix: pulumi.String("index.html")},
		ErrorDocument: &s3.BucketWebsiteConfigurationErrorDocumentArgs{Key: pulumi.String("index.html")}, // SPA routes
	}, d.opts...)
	if err != nil {
		return err
	}
	if _, err := s3.NewBucketPolicy(d.ctx, id, &s3.BucketPolicyArgs{
		Bucket: bucket.ID(),
		Policy: pulumi.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"%s/*"}]}`, bucket.Arn),
	}, append(d.opts, pulumi.DependsOn([]pulumi.Resource{block}))...); err != nil {
		return err
	}
	d.ctx.Export(id+".url", pulumi.Sprintf("http://%s", web.WebsiteEndpoint))
	return nil
}

// cdn serves a private bucket over HTTPS through CloudFront, at site.domain when set.
func (d *deployer) cdn(id string, site config.Site, aws config.SiteAWS, bucket *s3.Bucket) error {
	oac, err := cloudfront.NewOriginAccessControl(d.ctx, id, &cloudfront.OriginAccessControlArgs{
		Name: pulumi.String(d.name(id)), OriginAccessControlOriginType: pulumi.String("s3"),
		SigningBehavior: pulumi.String("always"), SigningProtocol: pulumi.String("sigv4"),
	}, d.opts...)
	if err != nil {
		return err
	}
	viewer := &cloudfront.DistributionViewerCertificateArgs{CloudfrontDefaultCertificate: pulumi.Bool(true)}
	var aliases pulumi.StringArray
	if site.Domain != "" {
		certArn := pulumi.String(aws.CertARN).ToStringOutput()
		if aws.CertARN == "" {
			east, err := d.usEast1()
			if err != nil {
				return err
			}
			if certArn, err = d.certificate(id+"-domain", site.Domain, east...); err != nil {
				return err
			}
		}
		viewer = &cloudfront.DistributionViewerCertificateArgs{AcmCertificateArn: certArn,
			SslSupportMethod: pulumi.String("sni-only"), MinimumProtocolVersion: pulumi.String("TLSv1.2_2021")}
		aliases = pulumi.StringArray{pulumi.String(site.Domain)}
	}
	ttl := pulumi.Int(valueOr(aws.CacheTTL, 86400))
	spa := func(code int) cloudfront.DistributionCustomErrorResponseArgs {
		return cloudfront.DistributionCustomErrorResponseArgs{ErrorCode: pulumi.Int(code), ResponseCode: pulumi.Int(200), ResponsePagePath: pulumi.String("/index.html")}
	}
	dist, err := cloudfront.NewDistribution(d.ctx, id, &cloudfront.DistributionArgs{
		Enabled: pulumi.Bool(true), Aliases: aliases, DefaultRootObject: pulumi.String("index.html"),
		PriceClass: pulumi.String("PriceClass_100"), Comment: pulumi.String(d.name(id)),
		Origins: cloudfront.DistributionOriginArray{cloudfront.DistributionOriginArgs{
			OriginId: pulumi.String("s3"), DomainName: bucket.BucketRegionalDomainName, OriginAccessControlId: oac.ID(),
		}},
		DefaultCacheBehavior: &cloudfront.DistributionDefaultCacheBehaviorArgs{
			TargetOriginId: pulumi.String("s3"), ViewerProtocolPolicy: pulumi.String("redirect-to-https"), Compress: pulumi.Bool(true),
			AllowedMethods: pulumi.ToStringArray([]string{"GET", "HEAD"}), CachedMethods: pulumi.ToStringArray([]string{"GET", "HEAD"}),
			ForwardedValues: &cloudfront.DistributionDefaultCacheBehaviorForwardedValuesArgs{
				QueryString: pulumi.Bool(false), Cookies: &cloudfront.DistributionDefaultCacheBehaviorForwardedValuesCookiesArgs{Forward: pulumi.String("none")},
			},
			MinTtl: pulumi.Int(0), DefaultTtl: ttl, MaxTtl: ttl,
		},
		// A private bucket answers 403 for missing keys: both mean "client-side route".
		CustomErrorResponses: cloudfront.DistributionCustomErrorResponseArray{spa(403), spa(404)},
		Restrictions:         &cloudfront.DistributionRestrictionsArgs{GeoRestriction: &cloudfront.DistributionRestrictionsGeoRestrictionArgs{RestrictionType: pulumi.String("none")}},
		ViewerCertificate:    viewer,
	}, d.opts...)
	if err != nil {
		return err
	}
	if _, err := s3.NewBucketPolicy(d.ctx, id, &s3.BucketPolicyArgs{
		Bucket: bucket.ID(),
		Policy: pulumi.Sprintf(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"cloudfront.amazonaws.com"},"Action":"s3:GetObject","Resource":"%s/*","Condition":{"StringEquals":{"AWS:SourceArn":"%s"}}}]}`, bucket.Arn, dist.Arn),
	}, d.opts...); err != nil {
		return err
	}
	d.ctx.Export(id+".distribution", dist.ID())
	if site.Domain == "" {
		d.ctx.Export(id+".url", pulumi.Sprintf("https://%s", dist.DomainName))
		return nil
	}
	d.ctx.Export(id+".url", pulumi.String("https://"+site.Domain))
	return d.cname(id+"-domain", site.Domain, dist.DomainName, "site")
}
