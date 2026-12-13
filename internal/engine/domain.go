package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/acm"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/apigatewayv2"
	"github.com/pulumi/pulumi-cloudflare/sdk/v6/go/cloudflare"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/vincentri/slsv/internal/config"
)

// domain serves the HTTP API at api.domain (under api.basePath): a regional API Gateway
// domain with an ACM certificate (DNS-validated through Cloudflare, unless api.aws.certArn
// brings one), and a Cloudflare CNAME to it.
func (d *deployer) domain(api *apigatewayv2.Api, s config.API) error {
	// No token in the provider's args: it reads CLOUDFLARE_API_TOKEN from the environment slsv
	// runs Pulumi with, so the token never lands in state and every run (destroy included)
	// uses the current one.
	cf, err := cloudflare.NewProvider(d.ctx, "cloudflare", &cloudflare.ProviderArgs{})
	if err != nil {
		return err
	}
	onCF := pulumi.Provider(cf)
	certArn := pulumi.String(s.AWS.CertARN).ToStringOutput()
	if s.AWS.CertARN == "" {
		cert, err := acm.NewCertificate(d.ctx, "api-domain", &acm.CertificateArgs{
			DomainName: pulumi.String(s.Domain), ValidationMethod: pulumi.String("DNS"),
		}, d.opts...)
		if err != nil {
			return err
		}
		v := cert.DomainValidationOptions.Index(pulumi.Int(0))
		rec, err := cloudflare.NewDnsRecord(d.ctx, "api-domain-validation", &cloudflare.DnsRecordArgs{
			ZoneId: pulumi.String(d.in.ZoneID), Ttl: pulumi.Float64(60),
			Name:    v.ResourceRecordName().Elem().ApplyT(func(n string) string { return strings.TrimSuffix(n, ".") }).(pulumi.StringOutput),
			Type:    v.ResourceRecordType().Elem(),
			Content: v.ResourceRecordValue().Elem().ApplyT(func(n string) string { return strings.TrimSuffix(n, ".") }).(pulumi.StringOutput),
			Comment: pulumi.String("slsv: certificate validation for " + s.Domain),
		}, onCF)
		if err != nil {
			return err
		}
		valid, err := acm.NewCertificateValidation(d.ctx, "api-domain", &acm.CertificateValidationArgs{
			CertificateArn: cert.Arn, ValidationRecordFqdns: pulumi.StringArray{rec.Name},
		}, d.opts...)
		if err != nil {
			return err
		}
		certArn = valid.CertificateArn
	}
	dn, err := apigatewayv2.NewDomainName(d.ctx, "api-domain", &apigatewayv2.DomainNameArgs{
		DomainName: pulumi.String(s.Domain),
		DomainNameConfiguration: &apigatewayv2.DomainNameDomainNameConfigurationArgs{
			CertificateArn: certArn, EndpointType: pulumi.String("REGIONAL"), SecurityPolicy: pulumi.String("TLS_1_2"),
		},
	}, d.opts...)
	if err != nil {
		return err
	}
	mapping := &apigatewayv2.ApiMappingArgs{ApiId: api.ID(), DomainName: dn.ID(), Stage: pulumi.String("$default")}
	if key := strings.Trim(s.BasePath, "/"); key != "" {
		mapping.ApiMappingKey = pulumi.String(key)
	}
	if _, err := apigatewayv2.NewApiMapping(d.ctx, "api-domain", mapping, d.opts...); err != nil {
		return err
	}
	_, err = cloudflare.NewDnsRecord(d.ctx, "api-domain", &cloudflare.DnsRecordArgs{
		ZoneId: pulumi.String(d.in.ZoneID), Name: pulumi.String(s.Domain), Type: pulumi.String("CNAME"), Ttl: pulumi.Float64(1),
		Content: dn.DomainNameConfiguration.TargetDomainName().Elem(), Proxied: pulumi.Bool(false),
		Comment: pulumi.String("slsv: " + d.app.Name + " " + d.stage + " API"),
	}, onCF)
	return err
}

var cloudflareAPI = "https://api.cloudflare.com/client/v4"

// cloudflareZone finds the id of the Cloudflare zone that holds domain: the longest
// suffix of domain that is a zone the token can see.
func cloudflareZone(ctx context.Context, token, domain string) (string, error) {
	labels := strings.Split(domain, ".")
	for i := 0; i < len(labels)-1; i++ {
		name := strings.Join(labels[i:], ".")
		req, _ := http.NewRequestWithContext(ctx, "GET", cloudflareAPI+"/zones?name="+url.QueryEscape(name), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		var body struct {
			Success bool `json:"success"`
			Result  []struct {
				ID string `json:"id"`
			} `json:"result"`
		}
		err = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if err != nil || !body.Success {
			return "", fmt.Errorf("cloudflare zones lookup for %s: HTTP %d", name, resp.StatusCode)
		}
		if len(body.Result) > 0 {
			return body.Result[0].ID, nil
		}
	}
	return "", fmt.Errorf("no Cloudflare zone for %s that this token can see: add the domain to Cloudflare, or give the token access to its zone", domain)
}
