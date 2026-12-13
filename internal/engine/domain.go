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
// domain with an ACM certificate (unless api.aws.certArn brings one) and a Cloudflare CNAME.
func (d *deployer) domain(api *apigatewayv2.Api, s config.API) error {
	certArn := pulumi.String(s.AWS.CertARN).ToStringOutput()
	if s.AWS.CertARN == "" {
		var err error
		if certArn, err = d.certificate("api-domain", s.Domain, d.opts...); err != nil {
			return err
		}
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
	return d.cname("api-domain", s.Domain, dn.DomainNameConfiguration.TargetDomainName().Elem(), "API")
}

// cloudflare is the provider for DNS records, created on first use. It has no token in its
// args: it reads CLOUDFLARE_API_TOKEN from the environment slsv runs Pulumi with, so the
// token never lands in state and every run (destroy included) uses the current one.
func (d *deployer) cloudflare() (pulumi.ResourceOption, error) {
	if d.cf == nil {
		p, err := cloudflare.NewProvider(d.ctx, "cloudflare", &cloudflare.ProviderArgs{})
		if err != nil {
			return nil, err
		}
		d.cf = pulumi.Provider(p)
	}
	return d.cf, nil
}

// certificate issues an ACM certificate for domain, DNS-validated through Cloudflare, and
// returns its ARN once valid. opts pick the region (CloudFront needs us-east-1).
func (d *deployer) certificate(id, domain string, opts ...pulumi.ResourceOption) (pulumi.StringOutput, error) {
	cf, err := d.cloudflare()
	if err != nil {
		return pulumi.StringOutput{}, err
	}
	cert, err := acm.NewCertificate(d.ctx, id, &acm.CertificateArgs{
		DomainName: pulumi.String(domain), ValidationMethod: pulumi.String("DNS"),
	}, opts...)
	if err != nil {
		return pulumi.StringOutput{}, err
	}
	trim := func(n string) string { return strings.TrimSuffix(n, ".") }
	v := cert.DomainValidationOptions.Index(pulumi.Int(0))
	rec, err := cloudflare.NewDnsRecord(d.ctx, id+"-validation", &cloudflare.DnsRecordArgs{
		ZoneId: pulumi.String(d.in.Zones[domain]), Ttl: pulumi.Float64(60),
		Name:    v.ResourceRecordName().Elem().ApplyT(trim).(pulumi.StringOutput),
		Type:    v.ResourceRecordType().Elem(),
		Content: v.ResourceRecordValue().Elem().ApplyT(trim).(pulumi.StringOutput),
		Comment: pulumi.String("slsv: certificate validation for " + domain),
	}, cf)
	if err != nil {
		return pulumi.StringOutput{}, err
	}
	valid, err := acm.NewCertificateValidation(d.ctx, id, &acm.CertificateValidationArgs{
		CertificateArn: cert.Arn, ValidationRecordFqdns: pulumi.StringArray{rec.Name},
	}, opts...)
	if err != nil {
		return pulumi.StringOutput{}, err
	}
	return valid.CertificateArn, nil
}

// cname points domain at target in its Cloudflare zone.
func (d *deployer) cname(id, domain string, target pulumi.StringOutput, what string) error {
	cf, err := d.cloudflare()
	if err != nil {
		return err
	}
	_, err = cloudflare.NewDnsRecord(d.ctx, id, &cloudflare.DnsRecordArgs{
		ZoneId: pulumi.String(d.in.Zones[domain]), Name: pulumi.String(domain), Type: pulumi.String("CNAME"),
		Ttl: pulumi.Float64(1), Content: target, Proxied: pulumi.Bool(false),
		Comment: pulumi.String("slsv: " + d.app.Name + " " + d.stage + " " + what),
	}, cf)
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
